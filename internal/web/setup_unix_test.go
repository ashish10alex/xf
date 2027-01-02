//go:build darwin || linux

package web

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/toolpath"
)

// useShell has the terminal tab start name, whose profile is the given one,
// and skips the test where it isn't installed.
func useShell(t *testing.T, name, profile string) {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip(err)
	}
	home := t.TempDir()
	profile = "unset HISTFILE\n" + profile // written as it ends, while home is removed
	for _, f := range []string{".bash_profile", ".zshrc", ".profile"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte(profile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", path)
}

// writeScript writes an executable shell script to dir.
func writeScript(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// A step's command runs in the terminal tab once however often its button
// is pressed, in this project or another, and the steps are looked at again
// when it ends: one that failed is still to do and runs again, and one that
// worked is done.
func TestSetupStepRunsInTheTerminal(t *testing.T) {
	useShell(t, "bash", "")
	dir := t.TempDir()
	installed, gate := filepath.Join(dir, "installed"), filepath.Join(dir, "gate")
	// It waits for the gate, then fails the first time.
	script := writeScript(t, dir, "install", `cd "`+dir+`"
echo run >> runs
while [ ! -e gate ]; do sleep 0.05; done
rm gate
if [ -e failed ]; then touch installed; echo it-worked; else touch failed; echo it-failed; exit 1; fi
`)
	look := func(context.Context) Setup {
		if exists(installed) {
			return steps(check.StepDone, "")
		}
		return steps(check.StepTodo, script)
	}
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
	p, key := s.only(), s.startKey
	other := s.adopt(&Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look}).p
	other.lookSetup(false)
	_, ch, err := p.terminal().subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	press := func() {
		t.Helper()
		if code, text := postStep(t, c, ts.URL, check.StepNode, key); code != http.StatusOK || !strings.Contains(text, `"term":1`) {
			t.Fatalf("run: %d %s", code, text)
		}
		if code, text := postStep(t, c, ts.URL, check.StepNode, key); code != http.StatusConflict || text != errStepRunning.Error() {
			t.Errorf("pressed twice: %d %s", code, text)
		}
		if _, err := other.runStep(check.StepNode, script, 0); err == nil {
			t.Error("another project ran it too")
		}
		if v := p.setupNow(); v.Running != check.StepNode {
			t.Errorf("running = %q", v.Running)
		}
		if err := os.WriteFile(gate, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	press()
	waitForTerm(t, ch, &seen, "it-failed")
	waitFor(t, func() bool { v := p.setupNow(); return v.Running == "" && !v.Checking })
	if step, _ := p.setup.step(check.StepNode); step.State != check.StepTodo {
		t.Errorf("after it failed: %+v", step)
	}
	press()
	waitForTerm(t, ch, &seen, "it-worked")
	for _, p := range []*projectState{p, other} {
		waitFor(t, func() bool { step, _ := p.setup.step(check.StepNode); return step.State == check.StepDone })
		if step, _ := p.setup.step(check.StepDataform); step.State != check.StepTodo {
			t.Errorf("%s: the step after it: %+v", p.name, step)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "runs")); string(b) != "run\nrun\n" {
		t.Errorf("ran %q, want twice", b)
	}
}

// A new shell reads its profile first: what that starts isn't taken for the
// step's command, which is typed at the prompt in place of any keys typed
// meanwhile, and the steps are looked at once it has run.
func TestSetupStepWaitsForThePrompt(t *testing.T) {
	for _, c := range []struct{ name, shell, mode string }{
		{"bash", "bash", ""}, {"bash vi", "bash", "set -o vi\n"}, {"zsh", "zsh", ""}, {"zsh vi", "zsh", "bindkey -v\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			helper := writeScript(t, dir, "helper", "sleep 0.5\n")
			// A program, then a second or two of the shell's own work.
			useShell(t, c.shell, c.mode+helper+"\nend=$((SECONDS + 2)); while [ $SECONDS -lt $end ]; do :; done\necho profile >> "+dir+"/order\n")
			script := writeScript(t, dir, "install", "echo run >> "+dir+"/order\n")
			var early atomic.Int32
			look := func(context.Context) Setup {
				if b, _ := os.ReadFile(filepath.Join(dir, "order")); strings.Contains(string(b), "run") {
					return steps(check.StepDone, "")
				}
				early.Add(1)
				return steps(check.StepTodo, script)
			}
			s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
			p := s.only()
			if code, text := postStep(t, c, ts.URL, check.StepNode); code != http.StatusOK {
				t.Fatalf("run: %d %s", code, text)
			}
			if err := p.terminal().input([]byte("NOPE_")); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(20 * time.Second)
			for p.setupNow().Running != "" {
				if time.Now().After(deadline) {
					t.Fatal("the step never ended")
				}
				time.Sleep(20 * time.Millisecond)
			}
			waitFor(t, func() bool { step, _ := p.setup.step(check.StepNode); return step.State == check.StepDone })
			if b, _ := os.ReadFile(filepath.Join(dir, "order")); string(b) != "profile\nrun\n" {
				t.Errorf("order = %q, want the profile and then one run", b)
			}
			if n := early.Load(); n != 1 {
				t.Errorf("looked %d times before the command had run, want the first look alone", n)
			}
		})
	}
}

// A step ends with its shell: its tab closed or the shell gone while the
// command runs, the step can run again.
func TestSetupStepEndsWithItsShell(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, p *projectState, c *http.Client, url string){
		"tab closed": func(t *testing.T, _ *projectState, c *http.Client, url string) {
			res, err := c.Post(url+"/api/term/close", "application/json", strings.NewReader(`{"term":1}`))
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
		},
		"shell killed": func(t *testing.T, p *projectState, _ *http.Client, _ string) {
			term := p.terminalByID(1)
			term.mu.Lock()
			defer term.mu.Unlock()
			if err := term.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			useShell(t, "bash", "")
			dir := t.TempDir()
			runs := filepath.Join(dir, "runs")
			// The first run goes on until its terminal does.
			script := writeScript(t, dir, "install", `echo run >> "`+runs+`"
[ "$(wc -l < "`+runs+`")" -gt 1 ] || sleep 60
`)
			ran := func(want string) func() bool {
				return func() bool { b, _ := os.ReadFile(runs); return string(b) == want }
			}
			look := func(context.Context) Setup { return steps(check.StepTodo, script) }
			p, c, url := setupProject(t, look)
			if code, text := postStep(t, c, url, check.StepNode); code != http.StatusOK {
				t.Fatalf("run: %d %s", code, text)
			}
			waitFor(t, ran("run\n"))
			end(t, p, c, url)
			waitFor(t, func() bool { return p.setupNow().Running == "" })
			if code, text := postStep(t, c, url, check.StepNode); code != http.StatusOK {
				t.Fatalf("run again: %d %s", code, text)
			}
			waitFor(t, ran("run\nrun\n"))
			waitFor(t, func() bool { return p.setupNow().Running == "" })
		})
	}
}

// A shell started before a tool's folder was found can't run the tool, so
// the next step gets a new one.
func TestSetupStepAfterPATHChanged(t *testing.T) {
	useShell(t, "bash", "")
	dir, bin := t.TempDir(), t.TempDir()
	writeScript(t, bin, "xf-test-npm", "echo new-tool-$1\n")
	look := func(context.Context) Setup { return steps(check.StepTodo, "xf-test-npm works") }
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
	p := s.only()
	if _, _, err := p.terminal().subscribe(); err != nil { // starts the shell
		t.Fatal(err)
	}
	// As an installer leaves it: the folder is in the profile, which only
	// the look for it reads here, so that it's xf that gives it to the shell.
	t.Setenv("XF_TEST_BIN", bin)
	profile := filepath.Join(os.Getenv("HOME"), ".bash_profile")
	if err := os.WriteFile(profile, []byte("PATH=\"$PATH:$XF_TEST_BIN\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !toolpath.Refresh(t.Context()) {
		t.Fatal("the new folder wasn't found")
	}
	if err := os.WriteFile(profile, []byte("unset HISTFILE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { toolpath.Refresh(context.Background()) }) // drops it again
	if code, text := postStep(t, c, ts.URL, check.StepNode); code != http.StatusOK || !strings.Contains(text, `"term":2`) {
		t.Fatalf("run: %d %s, want shell 2", code, text)
	}
	_, ch, err := p.terminalByID(2).subscribe()
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	waitForTerm(t, ch, &seen, "new-tool-works")
}

// A command typed in the terminal tab has the steps looked at again when it
// ends, while one is left.
func TestSetupLooksAfterATypedCommand(t *testing.T) {
	useShell(t, "bash", "")
	var looks atomic.Int32
	look := func(context.Context) Setup { looks.Add(1); return steps(check.StepTodo, "echo node") }
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look})
	getJSON(t, c, ts.URL+"/api/setup", new(setupView))
	term := s.only().terminal()
	_, ch, err := term.subscribe()
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, term.atPrompt)
	var seen strings.Builder
	_ = term.input([]byte("sleep 0.7; echo typed-$((1+1))\r"))
	waitForTerm(t, ch, &seen, "typed-2")
	waitFor(t, func() bool { return looks.Load() == 2 })
}

// A line begun before the step, or vi's command mode, doesn't swallow its
// command.
func TestSetupStepAfterALineBegun(t *testing.T) {
	for _, c := range []struct{ name, shell, profile, typed string }{
		{"bash quote", "bash", "", "echo 'begun\r"}, {"zsh quote", "zsh", "", "echo 'begun\r"},
		{"bash vi", "bash", "set -o vi\n", "echo begun\x1b"}, {"zsh vi", "zsh", "bindkey -v\n", "echo begun\x1b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			useShell(t, c.shell, c.profile)
			dir := t.TempDir()
			script := writeScript(t, dir, "install", "echo run >> "+dir+"/order\n")
			look := func(context.Context) Setup { return steps(check.StepTodo, script) }
			s, ts, client := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: dir}, Setup: look})
			p := s.only()
			getJSON(t, client, ts.URL+"/api/setup", new(setupView))
			term := p.terminal()
			if err := term.start(); err != nil {
				t.Fatal(err)
			}
			waitFor(t, term.atPrompt)
			if err := term.input([]byte(c.typed)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(700 * time.Millisecond) // vi waits for more of an escape
			if code, text := postStep(t, client, ts.URL, check.StepNode); code != http.StatusOK {
				t.Fatalf("run: %d %s", code, text)
			}
			waitFor(t, func() bool { return p.setupNow().Running == "" })
			if b, _ := os.ReadFile(filepath.Join(dir, "order")); string(b) != "run\n" {
				t.Errorf("order = %q, want one run", b)
			}
		})
	}
}
