//go:build darwin || linux

package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/frontend"
)

// A step's command runs in the terminal tab once however often its button
// is pressed, and the steps are looked at again when it ends: one that
// failed is still to do and runs again, and one that worked is done.
func TestSetupStepRunsInTheTerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	installed, gate := filepath.Join(dir, "installed"), filepath.Join(dir, "gate")
	// It waits for the gate, then fails the first time.
	script := filepath.Join(dir, "install")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
cd "`+dir+`"
echo run >> runs
while [ ! -e gate ]; do sleep 0.05; done
rm gate
if [ -e failed ]; then touch installed; echo it-worked; else touch failed; echo it-failed; exit 1; fi
`), 0o755); err != nil {
		t.Fatal(err)
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	look := func(context.Context) Setup {
		if exists(installed) {
			return steps(check.StepDone, "")
		}
		return steps(check.StepTodo, script)
	}
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
	p := s.only()
	_, ch, err := p.terminal().subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	view := func() setupView {
		p.setup.mu.Lock()
		defer p.setup.mu.Unlock()
		return p.setup.viewLocked()
	}
	press := func() {
		t.Helper()
		if code, text := postStep(t, c, ts.URL, check.StepNode); code != http.StatusOK || !strings.Contains(text, `"term":1`) {
			t.Fatalf("run: %d %s", code, text)
		}
		if code, text := postStep(t, c, ts.URL, check.StepNode); code != http.StatusConflict || text != errStepRunning.Error() {
			t.Errorf("pressed twice: %d %s", code, text)
		}
		if v := view(); v.Running != check.StepNode {
			t.Errorf("running = %q", v.Running)
		}
		if err := os.WriteFile(gate, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	press()
	waitForTerm(t, ch, &seen, "it-failed")
	waitFor(t, func() bool { v := view(); return v.Running == "" && !v.Checking })
	if step, _ := p.setup.step(check.StepNode); step.State != check.StepTodo {
		t.Errorf("after it failed: %+v", step)
	}
	press()
	waitForTerm(t, ch, &seen, "it-worked")
	waitFor(t, func() bool { step, _ := p.setup.step(check.StepNode); return step.State == check.StepDone })
	if step, _ := p.setup.step(check.StepDataform); step.State != check.StepTodo {
		t.Errorf("the step after it: %+v", step)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "runs")); string(b) != "run\nrun\n" {
		t.Errorf("ran %q, want twice", b)
	}
}

// A shell started before a tool's folder was on PATH can't run the tool, so
// the next step gets a new one.
func TestSetupStepAfterPATHChanged(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "xf-test-npm"), []byte("#!/bin/sh\nsleep 1; echo new-tool-$1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	look := func(context.Context) Setup { return steps(check.StepTodo, "xf-test-npm works") }
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
	p := s.only()
	if _, _, err := p.terminal().subscribe(); err != nil { // starts the shell
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+bin)
	if code, text := postStep(t, c, ts.URL, check.StepNode); code != http.StatusOK || !strings.Contains(text, `"term":2`) {
		t.Fatalf("run: %d %s, want shell 2", code, text)
	}
	_, ch, err := p.terminalByID(2).subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	waitForTerm(t, ch, &seen, "new-tool-works")
	waitFor(t, func() bool { p.setup.mu.Lock(); defer p.setup.mu.Unlock(); return p.setup.running == "" })
}

// A command typed in the terminal tab has the steps looked at again when it
// ends, while one is left.
func TestSetupLooksAfterATypedCommand(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	var looks atomic.Int32
	look := func(context.Context) Setup { looks.Add(1); return steps(check.StepTodo, "echo node") }
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look})
	getJSON(t, c, ts.URL+"/api/setup", new(setupView))
	term := s.only().terminal()
	_, ch, err := term.subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	_ = term.input([]byte("sleep 0.7; echo typed-$((1+1))\r"))
	waitForTerm(t, ch, &seen, "typed-2")
	waitFor(t, func() bool { return looks.Load() == 2 })
}
