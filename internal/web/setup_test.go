package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/warehouse"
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

// postStep asks for step, in the project with key when more than one is open,
// and answers with the status and the text.
func postStep(t *testing.T, c *http.Client, base, step string, key ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/term/fix", strings.NewReader(`{"step":"`+step+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, k := range key {
		req.Header.Set(projectHeader, k)
	}
	res, err := c.Do(req)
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

// refused is the status of a step that doesn't run: where there is no
// terminal tab none does.
func refused() int {
	if !termSupported {
		return http.StatusNotFound
	}
	return http.StatusConflict
}

func setupProject(t *testing.T, look func(context.Context) Setup) (*projectState, *http.Client, string) {
	t.Helper()
	s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph()), Root: t.TempDir()}, Setup: look})
	return s.only(), c, ts.URL
}

// Only a step that is to do and has a command here runs: the page names it,
// and nothing else it sends is a command.
func TestSetupStepRefused(t *testing.T) {
	p, c, base := setupProject(t, func(context.Context) Setup { return steps(check.StepTodo, "echo node") })
	for step, want := range map[string]string{
		"rm -rf":             `no step "rm -rf"`,
		"brew install hello": `no step "brew install hello"`,
		check.StepGit:        "Git is done already",
		check.StepDataform:   "Dataform CLI comes after Node.js",
		gcpauth.StepGcloud:   "Google Cloud CLI has no command to run here",
		gcpauth.StepCLILogin: "gcloud is signed in already",
	} {
		if command, err := p.stepCommand(step); command != "" || err == nil || err.Error() != want {
			t.Errorf("step %q: %q, %v, want %q", step, command, err, want)
		}
		if code, text := postStep(t, c, base, step); code != refused() || termSupported && text != want {
			t.Errorf("step %q answered %d %q, want %d", step, code, text, refused())
		}
	}
	if command, err := p.stepCommand(check.StepNode); command != "echo node" || err != nil {
		t.Errorf("the step to do: %q, %v", command, err)
	}
	if id, _ := p.setup.run.now(); id != "" {
		t.Errorf("a refused step %q runs", id)
	}
}

// The gcloud CLI's own sign-in runs as its alert says, for a computer with
// no browser too.
func TestSetupCLILogin(t *testing.T) {
	want := gcpauth.CLILoginCommandFor(true)
	p, _, _ := setupProject(t, func(context.Context) Setup {
		return Setup{Alerts: []gcpauth.Alert{{Step: gcpauth.StepCLILogin, Command: want}}}
	})
	if got, err := p.stepCommand(gcpauth.StepCLILogin); got != want || err != nil {
		t.Errorf("%q, %v, want %q", got, err, want)
	}
}

// A project with no setup list, such as a dbt one, has no steps and runs
// none.
func TestNoSetupList(t *testing.T) {
	p, c, base := setupProject(t, nil)
	p.mu.Lock()
	has := p.capsLocked().Setup
	p.mu.Unlock()
	if has {
		t.Error("the page is told there is a setup list")
	}
	var v setupView
	getJSON(t, c, base+"/api/setup", &v)
	if len(v.Steps) != 0 || v.Unfinished {
		t.Errorf("setup = %+v, want none", v)
	}
	if _, err := p.stepCommand(check.StepNode); err == nil {
		t.Error("a step has a command")
	}
	if code, _ := postStep(t, c, base, check.StepNode); code != refused() {
		t.Errorf("a step answered %d, want %d", code, refused())
	}
}

// bareSetup is a project with nothing but its setup list, for tests in a
// synctest bubble.
func bareSetup(ctx context.Context, look func(context.Context) Setup) *projectState {
	p := &projectState{hub: newHub(), name: "shop"}
	p.ctx, p.stop = context.WithCancel(ctx)
	p.setup.look, p.setup.run = look, &setupRun{projects: func() []*projectState { return []*projectState{p} }}
	return p
}

// Pages that ask while a look is going, however long it takes, or soon after
// it, share it. One that must see what a command did gets a look that began
// after it asked, even at the same instant.
func TestSetupLooksAreShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		looks := 0 // they don't overlap
		p := bareSetup(t.Context(), func(context.Context) Setup {
			looks++
			time.Sleep(time.Minute)
			return steps(check.StepTodo, "echo node")
		})
		ask := func(again ...bool) {
			t.Helper()
			var wg sync.WaitGroup
			for _, again := range again {
				wg.Go(func() {
					if v := p.lookSetup(again); !v.Unfinished {
						t.Errorf("view = %+v", v)
					}
				})
				synctest.Wait()
			}
			wg.Wait()
		}
		expect := func(what string, want int) {
			t.Helper()
			if looks != want {
				t.Errorf("%s: %d looks, want %d", what, looks, want)
			}
		}
		ask(false, false, false)
		expect("three at once", 1)
		ask(false)
		expect("just after a long one", 1)
		ask(true)
		expect("asked for a new one in the same instant", 2)
		ask(false, true, true, false)
		expect("two new ones asked for just after", 4) // the first page's is the second's too
		time.Sleep(setupFresh + time.Second)
		ask(false)
		expect("later", 5)
		p.stop()
	})
}

// A look stops when its project closes, as does what waits for one, and
// nothing follows it.
func TestSetupLookStopsWithItsProject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		looks := 0
		p := bareSetup(t.Context(), func(ctx context.Context) Setup {
			looks++
			<-ctx.Done()
			return steps(check.StepTodo, "echo node")
		})
		checked := false
		p.credsCheck = func() { checked = true }
		start := time.Now()
		var wg sync.WaitGroup
		wg.Go(func() { p.lookSetup(false) })
		synctest.Wait()
		wg.Go(func() { p.lookSetup(true) })
		synctest.Wait()
		p.stop()
		wg.Wait()
		if looks != 1 || checked || p.setup.last.Unfinished || time.Since(start) != 0 {
			t.Errorf("%d looks, credentials checked %v, kept %+v, after %s", looks, checked, p.setup.last, time.Since(start))
		}
	})
}

// A probe that panics, which net/http recovers, ends its look: the next one
// isn't kept waiting, nor answered from it, and pages told that the steps are
// being checked hear that they no longer are.
func TestSetupLookPanics(t *testing.T) {
	broken := false
	p := bareSetup(t.Context(), func(context.Context) Setup {
		if broken {
			panic("broken probe")
		}
		return steps(check.StepTodo, "echo node")
	})
	defer p.stop()
	events, _ := p.hub.subscribe()
	look := func(again bool) {
		defer func() {
			if recover() == nil {
				t.Error("the panic was kept")
			}
		}()
		p.lookSetup(again)
	}
	broken = true
	look(false)
	look(false)
	if len(events) != 0 {
		t.Errorf("with nothing to show yet, %d events", len(events))
	}
	broken = false
	p.lookSetup(false)
	<-events // the steps
	broken = true
	look(true)
	var checking []bool
	for len(events) > 0 {
		var v setupView
		if err := json.Unmarshal((<-events).data, &v); err != nil {
			t.Fatal(err)
		}
		checking = append(checking, v.Checking)
	}
	if !slices.Equal(checking, []bool{true, false}) {
		t.Errorf("pages were told checking = %v", checking)
	}
	broken = false
	if v := p.lookSetup(false); v.Checking || !v.Unfinished {
		t.Errorf("after a panic: %+v", v)
	}
}

// lateBranches can't watch the checkout until git is installed.
type lateBranches struct {
	fakeBranches
	installed bool
	watched   chan struct{}
}

func (l *lateBranches) Watch(ctx context.Context, _ time.Duration) (<-chan struct{}, error) {
	if !l.installed {
		return nil, errors.New("no git")
	}
	l.watched <- struct{}{}
	ch := make(chan struct{})
	context.AfterFunc(ctx, func() { close(ch) })
	return ch, nil
}

// A project opened without git follows its checkout once the list finds it:
// the branch, source control and the count of changes come with no reload.
func TestSetupFollowsGitOnceInstalled(t *testing.T) {
	p, _, asked := followed(t)
	b := &lateBranches{watched: make(chan struct{}, 4)}
	p.deps.Branches, p.headWatched, p.comparing = b, false, nil
	git := check.StepTodo
	p.setup.run = &setupRun{projects: func() []*projectState { return []*projectState{p} }}
	p.setup.look = func(context.Context) Setup {
		return Setup{Unfinished: true, Steps: []check.Step{{ID: check.StepGit, State: git}}}
	}
	count := func() *branchChanges { p.mu.Lock(); defer p.mu.Unlock(); return p.branchChangesLocked() }
	p.watchHead(p.ctx) // as the project opens
	p.lookSetup(true)
	if count() != nil || len(asked) > 0 {
		t.Fatal("followed without git")
	}

	events, _ := p.hub.subscribe()
	defer p.hub.unsubscribe(events)
	b.installed, git = true, check.StepDone
	p.lookSetup(true)
	<-b.watched
	<-asked
	if count() == nil {
		t.Error("no count once git is there")
	}
	told := map[string]bool{}
	for !told["branch"] || !told["scm"] {
		told[(<-events).name] = true
	}
	p.lookSetup(true)
	if p.setup.noGit || len(b.watched) > 0 {
		t.Error("followed twice")
	}
}

// The base is looked for again with git there, unless one was picked.
func TestSetupFindsTheBaseOnceGitIsInstalled(t *testing.T) {
	for picked, want := range map[string]string{"": "develop", "release": "release"} {
		p, _, _ := followed(t)
		p.deps.Branches = &lateBranches{}
		p.deps.DefaultBranch, p.deps.FindDefaultBranch = p.baseBranch(), func() string { return "develop" }
		if picked != "" {
			p.applyBase(picked)
		}
		p.followGit()
		if got := p.baseBranch(); got != want {
			t.Errorf("picked %q: compares with %s, want %s", picked, got, want)
		}
	}
}

// One step runs at a time in all the open projects, and the others' pages
// say where.
func TestSetupStepRunsInOneProject(t *testing.T) {
	a := bareSetup(t.Context(), nil)
	b := bareSetup(t.Context(), nil)
	a.name, b.name = "shop", "billing"
	b.setup.run = a.setup.run
	r := a.setup.run
	if err := r.begin(check.StepNode, a); err != nil {
		t.Fatal(err)
	}
	if err := r.begin(check.StepNode, a); err != errStepRunning {
		t.Errorf("again: %v", err)
	}
	if err := r.begin(gcpauth.StepGcloud, b); err == nil || !strings.Contains(err.Error(), "shop's terminal") {
		t.Errorf("in another project: %v", err)
	}
	if v := a.setupNow(); v.Running != check.StepNode || v.RunningIn != "" {
		t.Errorf("its own view: %+v", v)
	}
	if v := b.setupNow(); v.Running != check.StepNode || v.RunningIn != "shop" {
		t.Errorf("the other's view: %+v", v)
	}
	r.end()
	if err := r.begin(gcpauth.StepGcloud, b); err != nil {
		t.Errorf("once it ended: %v", err)
	}
}

// since says whether a shell is at its prompt by how long it has run.
func since(prompt func(since time.Duration) bool) func() bool {
	start := time.Now()
	return func() bool { return prompt(time.Since(start)) }
}

// waitPrompt waits for the profile to be read, however long its pauses, and
// gives up once the shell has ended, its project closes or limit passes.
func TestWaitPrompt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		never, always := func() bool { return false }, func() bool { return true }
		start := time.Now()
		if !waitPrompt(t.Context(), since(func(d time.Duration) bool { return d >= 30*time.Second }), always, time.Minute) || time.Since(start) != 30*time.Second {
			t.Errorf("a slow profile: after %s", time.Since(start))
		}
		start = time.Now()
		if waitPrompt(t.Context(), never, always, time.Minute) || time.Since(start) != time.Minute {
			t.Errorf("no prompt: after %s", time.Since(start))
		}
		if waitPrompt(t.Context(), never, never, time.Minute) {
			t.Error("the shell ended, and has a prompt")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if waitPrompt(ctx, never, always, time.Minute) {
			t.Error("the project closed, and the shell has a prompt")
		}
	})
}

// waitCommand ends once the command has, whether it was seen or too quick
// to be, and not in the gap between two commands of one line.
func TestWaitCommand(t *testing.T) {
	for name, c := range map[string]struct {
		prompt func(since time.Duration) bool
		ends   time.Duration // the shell
		want   time.Duration
	}{
		"never seen":  {func(time.Duration) bool { return true }, 2 * time.Hour, 2 * time.Second},
		"a minute":    {func(d time.Duration) bool { return d < 300*time.Millisecond || d >= time.Minute }, 2 * time.Hour, time.Minute + stepTick},
		"with a gap":  {func(d time.Duration) bool { return d >= 10*time.Second || d == 5*time.Second }, 2 * time.Hour, 10*time.Second + stepTick},
		"closed":      {func(time.Duration) bool { return false }, 2 * time.Hour, time.Hour},
		"shell ended": {func(time.Duration) bool { return false }, 5 * time.Second, 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				start := time.Now()
				waitCommand(ctx, since(c.prompt), since(func(d time.Duration) bool { return d < c.ends }), 2*time.Second)
				if got := time.Since(start); got != c.want {
					t.Errorf("waited %s, want %s", got, c.want)
				}
			})
		})
	}
}

// A sign-in that fails through xf serve, which passes on only the text, is
// still told apart.
func TestErrorKindFromTheEngine(t *testing.T) {
	for text, want := range map[string]string{
		warehouse.ErrAuth.Error() + ": Token has been expired or revoked.": "auth",
		"column impact: " + lineage.ErrAuth.Error() + ": sign in":          "auth",
		"Access Denied": "",
	} {
		w := httptest.NewRecorder()
		writeError(w, errors.New(text))
		var v errorView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Kind != want {
			t.Errorf("%q: kind %q, %v; want %q", text, v.Kind, err, want)
		}
	}
}

// Credentials of one's own that are gone aren't mended by a login, which the
// fix says where no setup list does: in a dbt project, and before the first look.
func TestAuthFixForCredentialsOfOnesOwn(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "key.json")
	t.Setenv(gcpauth.EnvFile, gone)
	p := bareSetup(t.Context(), nil)
	defer p.stop()
	if f := p.authFixLocked(); f == nil || f.Command != "" || !f.NoRun || !strings.Contains(f.Why, gone) || !strings.Contains(f.Note, gcpauth.EnvFile) {
		t.Errorf("fix = %+v", f)
	}
	p.setup.look = func(context.Context) Setup { return Setup{} }
	if f := p.authFixLocked(); f == nil || f.Command != "" || !f.NoRun {
		t.Errorf("before the first look, fix = %+v", f)
	}
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(k, t.TempDir())
	}
	t.Setenv(gcpauth.EnvFile, "")
	if f := p.authFixLocked(); f == nil || f.Step == "" {
		t.Errorf("without credentials, fix = %+v", f)
	}
}
