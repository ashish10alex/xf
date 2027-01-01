package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// The setup list (ADR 0057): the steps that set a computer up for a Dataform
// project, which the page shows over the panes while one is left to do. The
// page asks with GET /api/setup as the project opens and, while something is
// left, as its window comes back into focus; the server looks again by
// itself once a command in the terminal tab ends. Every page is told with a
// "setup" event. A step's command runs only when its button asks for it, by
// the step's name (POST /api/term/fix).

// Setup is how the computer is set up for a project.
type Setup struct {
	// Steps are the steps in the order to do them, and Unfinished says to
	// show them (check.Steps).
	Steps      []check.Step `json:"steps"`
	Unfinished bool         `json:"unfinished"`
	// Alerts are the sign-in problems the banner shows when the list
	// doesn't.
	Alerts []gcpauth.Alert `json:"alerts"`
}

const (
	// setupTimeout bounds one look: it asks Google and gcloud.
	setupTimeout = 30 * time.Second
	// setupFresh is how old a look may be for a page that asks: two tabs, or
	// a window switched to and fro, share one.
	setupFresh = 2 * time.Second
	// stepTick is how often a step's command is looked at, and the graces
	// how long it may take to start, in a shell at its prompt and in one
	// just started, which reads its profile first.
	stepTick       = 200 * time.Millisecond
	stepGrace      = 2 * time.Second
	stepGraceFresh = 10 * time.Second
)

// setupView is GET /api/setup's answer and the "setup" event.
type setupView struct {
	Setup
	// Checking says the steps are being looked at again, and Running is the
	// step whose command runs in the terminal tab, "" for none.
	Checking bool   `json:"checking,omitempty"`
	Running  string `json:"running,omitempty"`
	// Seq orders the views, as an answer can arrive after a later event.
	Seq int `json:"seq"`
}

// setupList is a project's steps as last looked at.
type setupList struct {
	// look is Project.Setup, nil for a project with no list.
	look func(ctx context.Context) Setup

	mu   sync.Mutex
	last Setup
	// began is when the last look began, zero before the first, and busy is
	// closed when the one going ends.
	began   time.Time
	busy    chan struct{}
	running string
	seq     int
}

func (l *setupList) viewLocked() setupView {
	l.seq++
	v := setupView{Setup: l.last, Checking: l.busy != nil, Running: l.running, Seq: l.seq}
	v.Steps, v.Alerts = nonNil(v.Steps), nonNil(v.Alerts)
	return v
}

// step is the step with id as last looked at, false for none.
func (l *setupList) step(id string) (check.Step, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.last.Steps {
		if s.ID == id {
			return s, true
		}
	}
	return check.Step{}, false
}

// command is step id's command, "" when it isn't known or has none.
func (l *setupList) command(id string) string {
	s, _ := l.step(id)
	return s.Command
}

// lookSetup looks at the steps, unless a look that began at since or later
// has, and answers with them. Looks don't overlap.
func (p *projectState) lookSetup(since time.Time) setupView {
	l := &p.setup
	l.mu.Lock()
	for l.busy != nil || l.began.IsZero() || l.began.Before(since) {
		if busy := l.busy; busy != nil {
			l.mu.Unlock()
			<-busy
			l.mu.Lock()
			continue
		}
		busy := make(chan struct{})
		first := l.began.IsZero()
		l.busy, l.began = busy, time.Now()
		v := l.viewLocked()
		l.mu.Unlock()
		if !first { // nothing to show as being checked yet
			p.hub.send("setup", v)
		}
		ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
		found := l.look(ctx)
		cancel()
		l.mu.Lock()
		l.last, l.busy = found, nil
		v = l.viewLocked()
		l.mu.Unlock()
		close(busy)
		p.hub.send("setup", v)
		// What was missing may be there now: compile, and dry run, again.
		p.recompileOnceFound()
		p.checkCreds()
		return v
	}
	defer l.mu.Unlock()
	return l.viewLocked()
}

// setupSteps is GET /api/setup.
func (p *projectState) setupSteps(w http.ResponseWriter, _ *http.Request) {
	if p.setup.look == nil {
		writeJSON(w, setupView{Setup: Setup{Steps: []check.Step{}, Alerts: []gcpauth.Alert{}}})
		return
	}
	writeJSON(w, p.lookSetup(time.Now().Add(-setupFresh)))
}

// setupAfterCommand looks again once a command in the terminal tab ends,
// while a step is left: it may have been the step's, typed or pasted.
func (p *projectState) setupAfterCommand() {
	l := &p.setup
	if l.look == nil {
		return
	}
	l.mu.Lock()
	wanted := l.last.Unfinished && l.running == "" // else watchStep looks
	l.mu.Unlock()
	if wanted {
		p.lookSetup(time.Now())
	}
}

// stepCommand is the command of step id, which a page asked to run: an
// error when there is no such step, or nothing for it to run now.
func (p *projectState) stepCommand(id string) (string, error) {
	if p.setup.look == nil {
		return "", fmt.Errorf("no step %q", id)
	}
	if id == gcpauth.StepCLILogin {
		return gcpauth.CLILoginCommand, nil
	}
	p.lookSetup(time.Time{})
	s, ok := p.setup.step(id)
	switch {
	case !ok:
		return "", fmt.Errorf("no step %q", id)
	case s.State == check.StepDone:
		return "", fmt.Errorf("%s is done already", s.Name)
	case s.State == check.StepWaiting:
		return "", fmt.Errorf("%s comes after %s", s.Name, s.After)
	case s.Command == "":
		return "", fmt.Errorf("%s has no command to run here", s.Name)
	}
	return s.Command, nil
}

// runStep types step id's command in the terminal tab's shell term and
// looks at the steps again once it ends, whether or not it worked. One step
// runs at a time, so a second press starts nothing. It answers with the
// shell it used: a new one when term is older than a tool an earlier step
// installed.
func (p *projectState) runStep(id, command string, term int) (int, error) {
	l := &p.setup
	l.mu.Lock()
	if l.running != "" {
		l.mu.Unlock()
		return 0, errStepRunning
	}
	l.running = id
	l.mu.Unlock()
	t := p.terminalByID(term)
	if t == nil {
		t = p.terminal() // the shell the page showed was closed
	}
	if t.stale() {
		p.mu.Lock()
		t = p.addTerminalLocked()
		p.mu.Unlock()
		p.sendTerms()
	}
	t.mu.Lock()
	grace := stepGrace
	if !t.running {
		grace = stepGraceFresh
	}
	t.mu.Unlock()
	if err := t.run(command); err != nil {
		p.setRunningStep("")
		return 0, err
	}
	p.setRunningStep(id)
	go func() {
		waitCommand(t.command, grace)
		p.setRunningStep("")
		p.lookSetup(time.Now())
	}()
	return t.id, nil
}

var errStepRunning = errors.New("a setup step is still running in the terminal")

// setRunningStep notes that step id's command runs, "" for none, and tells
// the pages.
func (p *projectState) setRunningStep(id string) {
	l := &p.setup
	l.mu.Lock()
	l.running = id
	v := l.viewLocked()
	l.mu.Unlock()
	p.hub.send("setup", v)
}

// waitCommand waits until the command just typed has ended: until command
// names one and then none, twice in a row, or none within grace, for one too
// quick to see.
func waitCommand(command func() string, grace time.Duration) {
	start, seen, idle := time.Now(), false, 0
	for {
		time.Sleep(stepTick)
		if command() != "" {
			seen, idle = true, 0
			continue
		}
		idle++
		if seen && idle >= 2 || !seen && time.Since(start) >= grace {
			return
		}
	}
}

// answerStep answers a request to run a step, with the shell it runs in.
func answerStep(w http.ResponseWriter, term int, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, struct {
		OK   bool `json:"ok"`
		Term int  `json:"term"`
	}{true, term})
}
