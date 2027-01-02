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
	// setupFresh is how long ago a look may have ended for a page that asks:
	// two tabs, or a window switched to and fro, share one.
	setupFresh = 2 * time.Second
	// promptLimit is how long a shell may take to read its profile before a
	// step's command is typed.
	promptLimit = time.Minute
	// stepTick is how often a step's shell is looked at, and the graces how
	// long its command may take to be seen: at a prompt, and in a shell whose
	// prompt can't be told from its startup (terminal.atPrompt).
	stepTick       = 200 * time.Millisecond
	stepGrace      = 2 * time.Second
	stepGraceBlind = 10 * time.Second
)

// setupView is GET /api/setup's answer and the "setup" event.
type setupView struct {
	Setup
	// Checking says the steps are being looked at again. Running is the step
	// whose command runs in a terminal tab, "" for none, and RunningIn the
	// project whose tab that is, "" for this one.
	Checking  bool   `json:"checking,omitempty"`
	Running   string `json:"running,omitempty"`
	RunningIn string `json:"runningIn,omitempty"`
	// Seq orders the views, as an answer can arrive after a later event.
	Seq int `json:"seq"`
}

// setupList is a project's steps as last looked at.
type setupList struct {
	// look is Project.Setup, nil for a project with no list, and run the
	// server's step that runs.
	look func(ctx context.Context) Setup
	run  *setupRun

	mu   sync.Mutex
	last Setup
	// begun and done count the looks, so that one that began after a command
	// ended can be told from one that hadn't seen what it did. at is when the
	// last ended, and busy is closed when the one going does.
	begun, done int
	at          time.Time
	busy        chan struct{}
	seq         int
	// noGit says git was missing as the project opened, or when last looked
	// for: what follows the checkout then starts once it is there.
	noGit bool
}

// setupRun is the setup step whose command runs. It is the server's, not a
// project's: two open projects would install the same tool at once.
type setupRun struct {
	// projects are those open now.
	projects func() []*projectState

	mu sync.Mutex
	id string
	in *projectState
}

// openStates are the projects open now, and the projects page's own state
// once it has looked at the setup (fromgcp.go).
func (s *Server) openStates() []*projectState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*projectState, 0, len(s.open))
	for _, op := range s.open {
		out = append(out, op.p)
	}
	if s.gcp != nil && s.gcp.host.setup.looked() {
		out = append(out, s.gcp.host)
	}
	return out
}

// now is the step that runs, "" for none, and the project it runs in.
func (r *setupRun) now() (id string, in *projectState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.id, r.in
}

// begin takes the one place for step id in p, an error when it is taken.
func (r *setupRun) begin(id string, in *projectState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.in {
	case nil:
		r.id, r.in = id, in
		return nil
	case in:
		return errStepRunning
	}
	return fmt.Errorf("a setup step is still running in %s's terminal", r.in.name)
}

// end gives the place back.
func (r *setupRun) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.id, r.in = "", nil
}

// tell sends every open project's list to its pages.
func (r *setupRun) tell() {
	for _, p := range r.projects() {
		if p.setup.look != nil {
			p.hub.send("setup", p.setupNow())
		}
	}
}

// setupNow is p's list as last looked at.
func (p *projectState) setupNow() setupView {
	p.setup.mu.Lock()
	defer p.setup.mu.Unlock()
	return p.setupViewLocked()
}

// setupViewLocked is the list's next view. p.setup.mu is held.
func (p *projectState) setupViewLocked() setupView {
	l := &p.setup
	l.seq++
	v := setupView{Setup: l.last, Checking: l.busy != nil, Seq: l.seq}
	v.Steps, v.Alerts = nonNil(v.Steps), nonNil(v.Alerts)
	id, in := l.run.now()
	v.Running = id
	if in != nil && in != p {
		v.RunningIn = in.name
	}
	return v
}

// unfinished says a step was left when last looked at.
func (p *projectState) unfinished() bool {
	p.setup.mu.Lock()
	defer p.setup.mu.Unlock()
	return p.setup.last.Unfinished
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

// looked says the steps have been looked at.
func (l *setupList) looked() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.done > 0
}

// lookSetup looks at the steps and answers with them. With again it answers
// from a look that began after it was asked, as something may just have been
// installed; without, from the one going or one that has just ended. Looks
// don't overlap. It stops when the project closes.
func (p *projectState) lookSetup(again bool) setupView {
	l := &p.setup
	l.mu.Lock()
	defer l.mu.Unlock()
	need := l.begun + 1
	switch {
	case again:
	case l.busy != nil:
		need = l.begun
	case l.done > 0 && time.Since(l.at) <= setupFresh:
		need = l.done
	}
	for l.done < need && p.ctx.Err() == nil {
		if busy := l.busy; busy != nil {
			l.mu.Unlock()
			select {
			case <-busy:
			case <-p.ctx.Done():
			}
			l.mu.Lock()
			continue
		}
		p.lookLocked()
	}
	return p.setupViewLocked()
}

// lookLocked does one look, letting p.setup.mu go meanwhile.
func (p *projectState) lookLocked() {
	l := &p.setup
	busy := make(chan struct{})
	l.busy = busy
	l.begun++
	v, first := p.setupViewLocked(), l.at.IsZero()
	l.mu.Unlock()
	if !first { // nothing to show as being checked yet
		p.hub.send("setup", v)
	}
	found, looked := Setup{}, false
	gitCame := false
	func() {
		ctx, cancel := context.WithTimeout(p.ctx, setupTimeout)
		defer cancel()
		// Deferred, as net/http recovers a page's request that panics: the
		// look is over then too, and the caller unlocks mu.
		defer func() {
			l.mu.Lock()
			if looked = looked && p.ctx.Err() == nil; looked {
				l.last = found
				gitCame = l.gitCameLocked()
			}
			l.busy = nil
			l.done++
			close(busy)
			if looked {
				l.at = time.Now()
			} else if !first && p.ctx.Err() == nil { // pages were told it began
				v := p.setupViewLocked()
				l.mu.Unlock()
				p.hub.send("setup", v)
				l.mu.Lock()
			}
		}()
		found = l.look(ctx)
		looked = true
	}()
	v = p.setupViewLocked()
	l.mu.Unlock()
	defer l.mu.Lock()
	if looked {
		p.hub.send("setup", v)
		// What was missing may be there now: compile, and dry run, again.
		p.recompileOnceFound()
		p.checkCreds()
		if gitCame && !p.projectsPage {
			go p.followGit()
		}
	}
}

// gitCameLocked says git is there as of the last look and wasn't before, once
// each time. l.mu is held.
func (l *setupList) gitCameLocked() bool {
	for _, s := range l.last.Steps {
		if s.ID == check.StepGit {
			came := l.noGit && s.State == check.StepDone
			l.noGit = s.State != check.StepDone
			return came
		}
	}
	return false
}

// followGit does what couldn't be done as the project opened without git:
// it finds the base, unless another was picked meanwhile, tells the pages the
// branch and the changes, and watches them from then on, which the count of
// what the branch changes needs too.
func (p *projectState) followGit() {
	if find := p.deps.FindDefaultBranch; find != nil {
		if base := find(); p.baseBranch() == p.deps.DefaultBranch {
			p.applyBase(base)
		}
	}
	p.sendBranch()
	p.sendSCM()
	go p.watchSCM(p.ctx)
	p.watchHead(p.ctx)
}

// setupSteps is GET /api/setup.
func (p *projectState) setupSteps(w http.ResponseWriter, _ *http.Request) {
	if p.setup.look == nil {
		writeJSON(w, setupView{Setup: Setup{Steps: []check.Step{}, Alerts: []gcpauth.Alert{}}})
		return
	}
	writeJSON(w, p.lookSetup(false))
}

// setupAfterCommand looks again once a command in the terminal tab ends,
// while a step is left: it may have been the step's, typed or pasted.
func (p *projectState) setupAfterCommand() {
	if p.setup.look == nil {
		return
	}
	// The end of a step that runs has every project look (runStep).
	if id, _ := p.setup.run.now(); id == "" && p.unfinished() {
		p.lookSetup(true)
	}
}

// stepCommand is the command of step id, which a page asked to run: an
// error when there is no such step, or nothing for it to run now.
func (p *projectState) stepCommand(id string) (string, error) {
	l := &p.setup
	if l.look == nil {
		return "", fmt.Errorf("no step %q", id)
	}
	if !l.looked() {
		p.lookSetup(false)
	}
	if id == gcpauth.StepCLILogin { // a sign-in alert's alone
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, a := range l.last.Alerts {
			if a.Step == id {
				return a.Command, nil
			}
		}
		return "", errors.New("gcloud is signed in already")
	}
	s, ok := l.step(id)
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

// runStep types step id's command in the terminal tab's shell term, once
// that is at its prompt, and has every open project look at its steps again
// once the command ends, whether or not it worked. One step runs at a time,
// so a second press starts nothing. It answers with the shell it uses: a new
// one when term is older than a tool an earlier step installed.
func (p *projectState) runStep(id, command string, term int) (int, error) {
	r := p.setup.run
	if err := r.begin(id, p); err != nil {
		return 0, err
	}
	typing := false
	defer func() {
		if !typing { // an error, or a panic that net/http recovers
			r.end()
		}
	}()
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
	err := t.start()
	if c := t.busy(); err == nil && c != "" {
		err = errTermBusy(c)
	}
	if err != nil {
		return 0, err
	}
	r.tell()
	typing = true
	go func() {
		p.typeStep(t, command)
		r.end()
		for _, q := range r.projects() {
			switch {
			case q.setup.look == nil:
			case q == p || q.unfinished():
				// Its first word is that the steps are being checked: the
				// one that ran never shows as to do in between.
				go q.lookSetup(true)
			default:
				q.hub.send("setup", q.setupNow())
			}
		}
	}()
	return t.id, nil
}

var errStepRunning = errors.New("a setup step is still running in the terminal")

// typeStep types command in t once t is at its prompt, and waits for it to
// end. What its profile starts first isn't taken for the command, and
// doesn't get its keys.
func (p *projectState) typeStep(t *terminal, command string) {
	prompt := func() bool {
		ok := waitPrompt(p.ctx, t.atPrompt, t.isRunning, promptLimit)
		if !ok && p.ctx.Err() == nil && t.isRunning() {
			t.say("xf: the shell hasn't shown its prompt, so this didn't run: " + command)
		}
		return ok
	}
	if !prompt() {
		return
	}
	line, grace := command, stepGraceBlind
	if t.hasEditor() {
		// ctrl+c first, as at the prompt's key bindings: it leaves a line
		// begun before (quote>) and vi's command mode, where the command
		// would be taken for more of the line, or for keys. The shell drops
		// what comes with it, so the command waits for its next prompt.
		if t.input([]byte("\x03")) != nil || !pause(p.ctx) || !prompt() {
			return
		}
		// Then ctrl+u: keys typed while the profile was read wait at the
		// prompt, and would run as the start of the command.
		line, grace = "\x15"+command, stepGrace
	}
	if err := t.enter(line); err != nil {
		return // the shell has ended, as its tab says
	}
	waitCommand(p.ctx, t.atPrompt, t.isRunning, grace)
}

// waitPrompt waits for a shell to be at its prompt: false when it ends, or
// limit passes, before it is.
func waitPrompt(ctx context.Context, atPrompt, running func() bool, limit time.Duration) bool {
	for start := time.Now(); !atPrompt(); {
		if !running() || time.Since(start) >= limit || !pause(ctx) {
			return false
		}
	}
	return true
}

// waitCommand waits until the command just typed has ended: until the shell
// has left its prompt and is back at it, twice in a row, or hasn't left it
// within grace, for one too quick to see. A shell that has ended, or whose tab
// was closed, ends it too.
func waitCommand(ctx context.Context, atPrompt, running func() bool, grace time.Duration) {
	start, left, back := time.Now(), false, 0
	for pause(ctx) && running() {
		if !atPrompt() {
			left, back = true, 0
			continue
		}
		back++
		if left && back >= 2 || !left && time.Since(start) >= grace {
			return
		}
	}
}

// pause waits a stepTick: false when ctx is done.
func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(stepTick):
		return true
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
