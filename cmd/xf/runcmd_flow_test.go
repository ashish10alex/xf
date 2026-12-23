package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/deferral"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/remote"
	"github.com/ashish10alex/xf/internal/testutil"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// fakeRunEngine defers p.s.raw always, and p.s.stg (changed on the
// branch) unless the run builds it; leftover Proxy Views when asked.
type fakeRunEngine struct {
	mu      sync.Mutex
	proxies []project.Target
	ons     []bool
	sqls    []string
	// missing is a table of p.s that every dry run says isn't there.
	missing string
}

func (f *fakeRunEngine) Deferral(_ context.Context, req engine.DeferralRequest) (*engine.DeferralResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	on := req.On != nil && *req.On
	f.ons = append(f.ons, on)
	if !on {
		return &engine.DeferralResult{Proxies: f.proxies}, nil
	}
	prodRaw, prodStg := tgt("prod", "s", "raw"), tgt("prod", "s", "stg")
	d := &deferral.Deferral{Entries: []deferral.Entry{{Dev: tgt("p", "s", "raw"), Prod: &prodRaw, Status: deferral.Deferred}}}
	if !slices.Contains(req.Actions, "p.s.stg") {
		d.Entries = append(d.Entries, deferral.Entry{Dev: tgt("p", "s", "stg"), Prod: &prodStg, Status: deferral.Deferred, Stale: true})
	}
	return &engine.DeferralResult{Deferral: d, StaleKnown: true}, nil
}

func (f *fakeRunEngine) DryRun(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
	f.mu.Lock()
	f.sqls = append(f.sqls, sql)
	f.mu.Unlock()
	if f.missing != "" {
		return nil, errors.New("Not found: Table p:s." + f.missing + " was not found in location EU")
	}
	for _, unbuilt := range []string{"fct", "inc"} {
		if strings.Contains(sql, "`p.s."+unbuilt+"`") {
			return nil, errors.New("Not found: Table p:s." + unbuilt + " was not found in location EU")
		}
	}
	return &warehouse.Check{Bytes: 100, Accuracy: warehouse.AccuracyPrecise}, nil
}

func (f *fakeRunEngine) ChangedActions(context.Context, changes.Request) (*changes.Result, error) {
	return &changes.Result{}, nil
}

func tgt(db, schema, name string) project.Target {
	return project.Target{Database: db, Schema: schema, Name: name}
}

func runGraph() *project.Graph {
	table := func(name, sql string, deps ...string) *project.Action {
		a := &project.Action{ID: project.ActionID("p.s." + name), Target: tgt("p", "s", name), Kind: project.KindTable, Query: sql}
		for _, d := range deps {
			a.DependencyTargets = append(a.DependencyTargets, tgt("p", "s", d))
		}
		return a
	}
	return project.NewGraph([]*project.Action{
		table("raw", "select 1"),
		table("stg", "select 2"),
		table("fct", "select * from `p.s.raw` join `p.s.stg` using (id)", "raw", "stg"),
		table("agg", "select count(*) from `p.s.fct`", "fct"),
		{ID: "p.s.inc", Target: tgt("p", "s", "inc"), Kind: project.KindIncremental, Query: "select 3",
			IncrementalQuery: "select 3 from `p.s.inc` where false"},
	})
}

func TestXfRunDryRunOfAnUnbuiltIncrementalIsItsFullBuild(t *testing.T) {
	rc, out := newTestRun(t, &fakeRunEngine{}, "--actions", "inc", "--dry-run", "--json")
	plan, code := checkAndDryRun(t, rc)
	if code != runOK || plan.refusal != nil {
		t.Fatalf("code %d\n%s", code, out)
	}
	if !strings.Contains(out.String(), `"firstBuild": true`) || !strings.Contains(out.String(), `"failed": 0`) {
		t.Errorf("the incremental query of an unbuilt table isn't a failure:\n%s", out)
	}
}

func newTestRun(t *testing.T, f *fakeRunEngine, args ...string) (*runCtx, *bytes.Buffer) {
	t.Helper()
	ra, err := parseRunArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	ta, err := readToolArgs(backend.Dataform, ra.tool)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return &runCtx{ra: ra, ta: ta, tool: backend.Dataform, b: dataform.Backend{}, engine: f, g: runGraph(), out: &out,
		writer: func(context.Context) (deferral.Writer, error) { return nil, errors.New("no BigQuery in tests") }}, &out
}

func checkAndDryRun(t *testing.T, rc *runCtx) (*runPlan, int) {
	t.Helper()
	ctx := context.Background()
	plan, err := rc.check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	code, err := rc.dryRun(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	return plan, code
}

func TestXfRunDeferRefusesStaleReads(t *testing.T) {
	f := &fakeRunEngine{}
	rc, out := newTestRun(t, f, "--actions", "fct", "--include-dependents", "--defer", "--dry-run")
	plan, code := checkAndDryRun(t, rc)
	if code != runNeedsDecision || plan.refusal == nil || plan.refusal.Reason != "stale" {
		t.Fatalf("code %d, refusal %+v", code, plan.refusal)
	}
	if !slices.Equal(plan.runSet, []project.ActionID{"p.s.agg", "p.s.fct"}) {
		t.Errorf("run set %v", plan.runSet)
	}
	if !slices.Contains(f.sqls, "select * from `prod.s.raw` join `prod.s.stg` using (id)") {
		t.Errorf("fct's dry run reads prod: %q", f.sqls)
	}
	text := out.String()
	for _, want := range []string{"↳ p.s.agg", "which this run builds first", "p.s.stg → prod.s.stg  ⚠ changed on this branch", "a run would start: dataform run --actions fct --include-dependents"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if slices.Contains(f.ons, false) {
		t.Errorf("--defer asks with defer on: %v", f.ons)
	}
}

// After --defer-remove-views, what reads a graph or view left in dev can't be
// dry run until the run makes its proxy views again: no failure.
func TestXfRunDryRunOfAMissingProxyView(t *testing.T) {
	rc, out := newTestRun(t, &fakeRunEngine{missing: "raw"}, "--actions", "fct", "--defer", "--defer-allow-stale", "--dry-run")
	if _, code := checkAndDryRun(t, rc); code != runOK || !strings.Contains(out.String(), "↳ p.s.fct  reads p.s.raw, where this run makes a proxy view first") {
		t.Errorf("code %d\n%s", code, out)
	}
	rc, out = newTestRun(t, &fakeRunEngine{missing: "raw"}, "--actions", "fct", "--dry-run")
	if _, code := checkAndDryRun(t, rc); code != runDryRunFailed {
		t.Errorf("without --defer nothing makes it: code %d\n%s", code, out)
	}
}

func TestXfRunDeferBuildChangedAddsThemToTheRun(t *testing.T) {
	f := &fakeRunEngine{}
	rc, out := newTestRun(t, f, "--actions", "fct", "--defer", "--defer-build-changed", "--dry-run", "--json")
	plan, code := checkAndDryRun(t, rc)
	if code != runOK || plan.refusal != nil {
		t.Fatalf("code %d, refusal %+v\n%s", code, plan.refusal, out)
	}
	if !slices.Equal(plan.added, []project.ActionID{"p.s.stg"}) || !slices.Equal(plan.args, []string{"--actions", "fct", "--json", "--actions", "p.s.stg"}) {
		t.Errorf("added %v, args %q", plan.added, plan.args)
	}
	if !slices.Equal(plan.runSet, []project.ActionID{"p.s.fct", "p.s.stg"}) {
		t.Errorf("run set %v", plan.runSet)
	}
	if !strings.Contains(out.String(), `"readsFromProd": [`) || !strings.Contains(out.String(), `"added": [`) {
		t.Errorf("JSON plan:\n%s", out)
	}
	if !slices.Contains(f.sqls, "select * from `prod.s.raw` join `p.s.stg` using (id)") {
		t.Errorf("stg is built by the run, so read from dev: %q", f.sqls)
	}
}

func TestXfRunWithoutDeferRefusesLeftoverProxyViews(t *testing.T) {
	f := &fakeRunEngine{proxies: []project.Target{tgt("p", "s", "raw")}}
	rc, _ := newTestRun(t, f, "--actions", "fct", "--dry-run")
	plan, code := checkAndDryRun(t, rc)
	if code != runNeedsDecision || plan.refusal == nil || plan.refusal.Reason != "proxyViews" {
		t.Fatalf("code %d, refusal %+v", code, plan.refusal)
	}
	if slices.Contains(f.ons, true) {
		t.Errorf("without --defer, defer is off: %v", f.ons)
	}
	if !slices.Contains(f.sqls, "select * from `p.s.raw` join `p.s.stg` using (id)") {
		t.Errorf("without --defer, the SQL is as compiled: %q", f.sqls)
	}

	rc, _ = newTestRun(t, f, "--actions", "fct", "--dry-run", "--allow-proxy-views")
	if plan, code := checkAndDryRun(t, rc); code != runOK || plan.refusal != nil {
		t.Errorf("allowed: code %d, refusal %+v", code, plan.refusal)
	}
}

func TestXfRunDryRunDisablePreOps(t *testing.T) {
	f := &fakeRunEngine{}
	rc, _ := newTestRun(t, f, "--actions", "fct", "--dry-run")
	rc.g.Actions["p.s.fct"].PreOps = []string{"DECLARE d DATE DEFAULT CURRENT_DATE()"}
	if _, code := checkAndDryRun(t, rc); code != runOK {
		t.Fatalf("default dry run code = %d", code)
	}
	if len(f.sqls) != 1 || !strings.Contains(f.sqls[0], "DECLARE d DATE") {
		t.Fatalf("default dry run SQLs = %q, want pre_operations included", f.sqls)
	}

	f.sqls = nil
	rc.settings.DisableDryRunPreOps = "true"
	if _, code := checkAndDryRun(t, rc); code != runOK {
		t.Fatalf("disable pre_ops dry run code = %d", code)
	}
	if len(f.sqls) != 1 || strings.Contains(f.sqls[0], "DECLARE d DATE") {
		t.Fatalf("disable pre_ops dry run SQLs = %q, want pre_operations omitted", f.sqls)
	}
}

// xf run starts its run as soon as it has a plan, so it has to wait for
// the CLI to say whether it takes --job-prefix.
func TestXfRunPrefixesJobsWhenTheCLICan(t *testing.T) {
	bin := testutil.FakeCLI(t, "dataform")
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(dir, "none.json")) // no BigQuery in tests
	t.Setenv("FAKE_RUN_SLEEP", "0")
	for _, tt := range []struct{ name, env, want string }{
		{"dataform 3.0.70 and later", "1", "args: run --actions fct --job-prefix xf-"},
		{"an older dataform", "", "args: run --actions fct\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FAKE_JOB_PREFIX", tt.env)
			rc, _ := newTestRun(t, &fakeRunEngine{}, "--actions", "fct")
			rc.b, rc.root, rc.client = dataform.Backend{Bin: bin}, t.TempDir(), &remote.Client{}

			stdout := os.Stdout
			f, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			os.Stdout = f
			code, err := rc.run(context.Background(), &runPlan{runSet: []project.ActionID{"p.s.fct"}, args: []string{"--actions", "fct"}})
			os.Stdout = stdout
			if err != nil || code != runOK {
				t.Fatalf("code %d, %v", code, err)
			}
			got, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(got), tt.want) {
				t.Errorf("no %q in\n%s", tt.want, got)
			}
		})
	}
}
