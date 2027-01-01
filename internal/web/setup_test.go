package web

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// steps is a setup with Node.js in state node, and the Dataform CLI waiting
// for it or to do.
func steps(node check.StepState, command string) Setup {
	cli := check.Step{ID: check.StepDataform, Name: "Dataform CLI", State: check.StepTodo, Command: "echo cli"}
	if node != check.StepDone {
		cli.State, cli.After = check.StepWaiting, "Node.js"
	}
	return Setup{Unfinished: true, Steps: []check.Step{
		{ID: check.StepGit, Name: "Git", State: check.StepDone, Command: "echo git"},
		{ID: gcpauth.StepGcloud, Name: "Google Cloud CLI", State: check.StepTodo, URL: gcpauth.GcloudInstallURL},
		{ID: check.StepNode, Name: "Node.js", State: node, Command: command}, cli}}
}

// postStep asks for step, and answers with the status and the text.
func postStep(t *testing.T, c *http.Client, base, step string) (int, string) {
	t.Helper()
	res, err := c.Post(base+"/api/term/fix", "application/json", strings.NewReader(`{"step":"`+step+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, strings.TrimSpace(string(b))
}

// Only a step that is to do and has a command here runs: the page names it,
// and nothing else it sends is a command.
func TestSetupStepRefused(t *testing.T) {
	look := func(context.Context) Setup { return steps(check.StepTodo, "echo node") }
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look})
	for step, want := range map[string]string{
		"rm -rf":             `no step "rm -rf"`,
		check.StepGit:        "Git is done already",
		check.StepDataform:   "Dataform CLI comes after Node.js",
		gcpauth.StepGcloud:   "Google Cloud CLI has no command to run here",
		"brew install hello": `no step "brew install hello"`,
	} {
		if code, text := postStep(t, c, ts.URL, step); code != http.StatusConflict || text != want {
			t.Errorf("step %q: %d %q, want %d %q", step, code, text, http.StatusConflict, want)
		}
	}
	if s.only().terminal().command() != "" || s.only().setup.running != "" {
		t.Error("a refused step ran")
	}
}

// A project with no setup list, such as a dbt one, has no steps and runs
// none.
func TestNoSetupList(t *testing.T) {
	s, ts, c := newTest(t, frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()})
	p := s.only()
	p.mu.Lock()
	has := p.capsLocked().Setup
	p.mu.Unlock()
	if has {
		t.Error("the page is told there is a setup list")
	}
	var v setupView
	getJSON(t, c, ts.URL+"/api/setup", &v)
	if len(v.Steps) != 0 || v.Unfinished {
		t.Errorf("setup = %+v, want none", v)
	}
	if code, _ := postStep(t, c, ts.URL, check.StepNode); code != http.StatusConflict {
		t.Errorf("a step answered %d", code)
	}
}

// Pages that ask at about the same time share one look.
func TestSetupLooksAreShared(t *testing.T) {
	var looks atomic.Int32
	release := make(chan struct{})
	look := func(context.Context) Setup {
		looks.Add(1)
		<-release
		return steps(check.StepTodo, "echo node")
	}
	s, _, _ := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look})
	p := s.only()
	asked := time.Now().Add(-setupFresh)
	got := make(chan setupView)
	for range 5 {
		go func() { got <- p.lookSetup(asked) }()
	}
	close(release)
	for range 5 {
		if v := <-got; !v.Unfinished || v.Checking {
			t.Errorf("view = %+v", v)
		}
	}
	if n := looks.Load(); n != 1 {
		t.Errorf("looked %d times, want once", n)
	}
	first, second := p.lookSetup(time.Time{}), p.lookSetup(time.Now())
	if n := looks.Load(); n != 2 || second.Seq <= first.Seq {
		t.Errorf("after one asked for a new look: %d looks, seq %d then %d", n, first.Seq, second.Seq)
	}
}

// waitCommand ends once the command has, whether it was seen or too quick
// to be, and not in the gap between two commands of one line.
func TestWaitCommand(t *testing.T) {
	for name, c := range map[string]struct {
		running func(since time.Duration) bool
		want    time.Duration
	}{
		"never seen": {func(time.Duration) bool { return false }, 2 * time.Second},
		"a minute":   {func(d time.Duration) bool { return d >= 300*time.Millisecond && d < time.Minute }, time.Minute + stepTick},
		"with a gap": {func(d time.Duration) bool { return d < 10*time.Second && d != 5*time.Second }, 10*time.Second + stepTick},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				waitCommand(func() string {
					if c.running(time.Since(start)) {
						return "brew"
					}
					return ""
				}, 2*time.Second)
				if got := time.Since(start); got != c.want {
					t.Errorf("waited %s, want %s", got, c.want)
				}
			})
		})
	}
}
