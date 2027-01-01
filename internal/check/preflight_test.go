package check

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// A Databricks project probes its SQL warehouse instead of Google and
// BigQuery, and its report says the warehouse column impact used.
func TestPreflightDatabricks(t *testing.T) {
	p := goodProbes()
	p.Dbt, p.Bin = true, "/usr/bin/dbt"
	p.ADC = func(context.Context) gcpauth.ADC {
		t.Error("asked Google for a Databricks project")
		return gcpauth.ADC{}
	}
	line := Line{Name: "Databricks", Status: Pass, Detail: "SQL warehouse Starter on https://dbc-1 (running)"}
	p.Databricks = func(context.Context) Line { return line }
	pf := Run(context.Background(), p)
	if pf.Stops() || !strings.Contains(pf.Text(), "Databricks") || strings.Contains(pf.Text(), "Google") || strings.Contains(pf.Text(), "BigQuery") {
		t.Errorf("checklist:\n%s", pf.Text())
	}
	// No SQL warehouse warns: query cost reads Query History and needs none.
	line = Line{Name: "Databricks", Status: Warn, Detail: "no SQL warehouse is chosen", Fix: "set databricksWarehouse"}
	if pf := Run(context.Background(), p); pf.Stops() || !strings.Contains(pf.Text(), "set databricksWarehouse") {
		t.Errorf("no warehouse:\n%s", pf.Text())
	}
	line = Line{Name: "Databricks", Status: Fail, Detail: "no valid Databricks credentials"}
	if pf := Run(context.Background(), p); !pf.Stops() {
		t.Errorf("no credentials:\n%s", pf.Text())
	}
	r := &Report{Project: ".", Impact: &impact.Report{DryRunIn: "workspace", Warehouse: &impact.WarehouseUse{Name: "Databricks SQL warehouse `Starter`", Started: true}},
		Cost: &cost.Report{Actions: []cost.Action{}, PastRuns: &cost.PastRuns{Source: "Databricks Query History", Days: 30,
			Runs: []cost.PastRun{{Name: "main.shop.orders", Ran: true, ReadBytes: 4 << 30}, {Name: "main.shop.daily"}}}}}
	md := Markdown(r, Options{Cost: cost.Options{Threshold: 1}})
	for _, want := range []string{"Column impact checked on the Databricks SQL warehouse `Starter`, which this check started",
		"ℹ️ their last runs read 4.00 GiB (1 of 2 models)", "Last runs from Databricks Query History"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	if r.CostTripped(Options{Cost: cost.Options{Threshold: 1}}) {
		t.Error("past runs tripped --fail-over")
	}
}

func TestVerdictUnsetAndDryRuns(t *testing.T) {
	r := &Report{Project: ".", Impact: &impact.Report{Unset: "prodCompilerOptions", DryRunIn: "acme-dev"}, Cost: &cost.Report{DryRunIn: "acme-dev (EU)"}}
	if v := Verdict(r, Options{}); !strings.HasSuffix(v, "· ⚠️ compared with the default targets, which may be dev tables (`prodCompilerOptions` isn't set)") {
		t.Errorf("verdict %q", v)
	}
	if md := Markdown(r, Options{}); !strings.Contains(md, "Column impact dry ran the branch in `acme-dev` · query cost in `acme-dev (EU)`") {
		t.Errorf("markdown:\n%s", md)
	}
	r.Impact.Unset = ""
	if v := Verdict(r, Options{}); strings.Contains(v, "default targets") {
		t.Errorf("set: %q", v)
	}
}

// goodProbes is a project whose every probe passes: Dataform with
// @dataform/core installed, prod options naming acme-prod.
func goodProbes() Probes {
	return Probes{
		Bin: "/usr/bin/dataform", CoreNeeded: true, CoreVersion: "3.0.50",
		Base: "origin/main",
		Git: func(args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				if args[1] == "--is-shallow-repository" {
					return "false", nil
				}
				return "abc", nil
			case "merge-base":
				return "1125280aaaa", nil
			}
			return "", errors.New("unexpected")
		},
		Prod:           Prod{Key: "prodCompilerOptions", Set: true, Value: "--default-database=acme-prod", Source: ".xf/config.json"},
		DefaultProject: "acme-dev", ProdProject: "acme-prod", Location: "EU",
		ADC: func(context.Context) gcpauth.ADC {
			return gcpauth.ADC{Type: "external_account", Account: "xf-check@acme.iam.gserviceaccount.com", SourceFrom: "$GOOGLE_APPLICATION_CREDENTIALS"}
		},
		DryRun:  func(context.Context, string, string) error { return nil },
		Lineage: func(context.Context, string, string) error { return nil },
	}
}

func line(t *testing.T, p *Preflight, name, contains string) Line {
	t.Helper()
	for _, l := range p.Lines {
		if l.Name == name && strings.Contains(l.Detail, contains) {
			return l
		}
	}
	t.Fatalf("no %s line with %q in:\n%s", name, contains, p.Text())
	return Line{}
}

func TestPreflightPasses(t *testing.T) {
	var probed []string
	p := goodProbes()
	p.DryRun = func(_ context.Context, project, location string) error {
		probed = append(probed, project+" "+location)
		return nil
	}
	p.Lineage = func(_ context.Context, project, location string) error {
		probed = append(probed, "lineage "+project+" "+location)
		return nil
	}
	pre := Run(context.Background(), p)
	if pre.Stops() {
		t.Fatalf("stops:\n%s", pre.Text())
	}
	for _, l := range pre.Lines {
		if l.Status != Pass {
			t.Errorf("%s is %s: %s", l.Name, l.Status, l.Detail)
		}
	}
	if got := strings.Join(probed, "|"); got != "acme-dev EU|acme-prod EU|lineage acme-prod eu" {
		t.Errorf("probed %q", got)
	}
	if pre.ImpactIn != "acme-dev" || pre.CostIn != "acme-prod" {
		t.Errorf("dry runs in %q and %q", pre.ImpactIn, pre.CostIn)
	}
	line(t, pre, "Google", "workload identity federation, as xf-check@acme.iam.gserviceaccount.com (from $GOOGLE_APPLICATION_CREDENTIALS)")
	line(t, pre, "BigQuery", "jobs in acme-dev (column impact dry runs the branch here)")
	line(t, pre, "Base branch", "origin/main (merge-base 1125280)")
	if !strings.Contains(pre.Text(), "ok    Google") || !strings.Contains(pre.Markdown(), "| ✅ | Google |") {
		t.Errorf("text or markdown:\n%s\n%s", pre.Text(), pre.Markdown())
	}
}

func TestPreflightStopsOnlyOnTheImpossible(t *testing.T) {
	p := goodProbes()
	p.CoreVersion = ""
	p.DryRun = func(_ context.Context, project, _ string) error {
		if project == "acme-dev" {
			return &warehouse.APIError{Status: 403, Message: "Access Denied: Project acme-dev: User does not have bigquery.jobs.create permission in project acme-dev."}
		}
		return nil
	}
	p.Lineage = func(context.Context, string, string) error {
		return errors.New("no access to Data Lineage in acme-prod")
	}
	pre := Run(context.Background(), p)
	if !pre.Stops() {
		t.Fatal("doesn't stop")
	}
	if l := line(t, pre, "@dataform/core", "node_modules doesn't have it"); l.Status != Fail || !strings.Contains(l.Fix, "npm ci") {
		t.Errorf("core: %+v", l)
	}
	if l := line(t, pre, "BigQuery", "jobs in acme-dev"); l.Status != Fail || l.Fix != "grant roles/bigquery.jobUser on acme-dev to the identity xf runs as" {
		t.Errorf("dev jobs: %+v", l)
	}
	if l := line(t, pre, "BigQuery", "jobs in acme-prod"); l.Status != Pass {
		t.Errorf("prod jobs: %+v", l)
	}
	if l := line(t, pre, "Data Lineage", "acme-prod"); l.Status != Warn {
		t.Errorf("lineage is a warning, not a stop: %+v", l)
	}
	if r := pre.Reason(); !strings.Contains(r, "@dataform/core") || !strings.Contains(r, "jobs in acme-dev") {
		t.Errorf("reason %q", r)
	}
	if !strings.Contains(pre.Text(), "→ run npm ci") {
		t.Errorf("no fix in the text:\n%s", pre.Text())
	}
}

func TestPreflightGit(t *testing.T) {
	p := goodProbes()
	p.Git = func(args ...string) (string, error) {
		if args[0] == "rev-parse" && args[1] == "--is-shallow-repository" {
			return "true", nil
		}
		return "", errors.New("exit 1")
	}
	l := line(t, Run(context.Background(), p), "Base branch", "no origin/main")
	if l.Status != Fail || !strings.Contains(l.Fix, "git fetch origin main") {
		t.Errorf("no base: %+v", l)
	}
	p.Git = func(args ...string) (string, error) {
		switch {
		case args[1] == "--is-shallow-repository":
			return "true", nil
		case args[0] == "rev-parse":
			return "abc", nil
		}
		return "", errors.New("exit 1")
	}
	l = line(t, Run(context.Background(), p), "Base branch", "no common commit")
	if l.Status != Fail || !strings.Contains(l.Fix, "shallow") || !strings.Contains(l.Fix, "GIT_DEPTH") {
		t.Errorf("shallow: %+v", l)
	}
}

func TestPreflightProdSetting(t *testing.T) {
	p := goodProbes()
	p.Prod = Prod{Key: "prodCompilerOptions"}
	pre := Run(context.Background(), p)
	if l := line(t, pre, "Prod project", "not set"); l.Status != Warn || !strings.Contains(l.Fix, "XF_ARGS") {
		t.Errorf("unset: %+v", l)
	}
	if pre.CostIn != "acme-dev" || pre.Stops() {
		t.Errorf("unset: cost dry runs in %q, stops %v", pre.CostIn, pre.Stops())
	}
	// At a terminal xf init works it out; it does that for Dataform alone.
	p.AsYou = true
	if l := line(t, Run(context.Background(), p), "Prod project", "not set"); !strings.Contains(l.Fix, "run `xf init`") {
		t.Errorf("unset, as you: %+v", l)
	}
	dbt := p
	dbt.Dbt, dbt.Prod = true, Prod{Key: "dbtProdTarget"}
	if l := line(t, Run(context.Background(), dbt), "dbtProdTarget", "not set"); strings.Contains(l.Fix, "xf init") {
		t.Errorf("unset in dbt: %+v", l)
	}
	p.AsYou = false
	p.Prod = Prod{Key: "prodCompilerOptions", Set: true, Value: "--default-database=acme-prod", Source: ".xf/config.json", Untracked: true}
	if l := line(t, Run(context.Background(), p), "Prod project", "which git doesn't track"); l.Status != Warn {
		t.Errorf("untracked: %+v", l)
	}
	p.Prod = Prod{Key: "prodCompilerOptions", Set: true, Value: "", Source: ".xf/config.json"}
	if l := line(t, Run(context.Background(), p), "Prod project", "the default targets are prod"); l.Status != Pass {
		t.Errorf("empty: %+v", l)
	}
	p.Prod = Prod{Key: "prodCompilerOptions", Set: true, Value: "--vars=env=prod", Source: "--prod-compiler-options"}
	p.ProdProject, p.ProdUnknown = "", "prodCompilerOptions don't name --default-database"
	pre = Run(context.Background(), p)
	if l := line(t, pre, "BigQuery", "query cost's project is known only after the compile"); l.Status != Skip {
		t.Errorf("unknown prod: %+v", l)
	}
	line(t, pre, "BigQuery", "jobs in acme-dev (column impact dry runs the branch here)")
}

func TestPreflightGoogleAndDbt(t *testing.T) {
	p := goodProbes()
	p.ADC = func(context.Context) gcpauth.ADC { return gcpauth.ADC{Error: "no Application Default Credentials"} }
	pre := Run(context.Background(), p)
	if l := line(t, pre, "Google", "no Application Default Credentials"); l.Status != Fail || !strings.Contains(l.Fix, "GOOGLE_APPLICATION_CREDENTIALS") {
		t.Errorf("no ADC: %+v", l)
	}
	line(t, pre, "BigQuery", "not probed")

	p = goodProbes()
	p.Dbt, p.Bin, p.CoreNeeded, p.Prod = true, "/usr/bin/dbt", false, Prod{Key: "dbtProdTarget"}
	pre = Run(context.Background(), p)
	line(t, pre, "dbt", "/usr/bin/dbt")
	if l := line(t, pre, "BigQuery", "profile"); l.Status != Skip {
		t.Errorf("dbt access: %+v", l)
	}
	if l := line(t, pre, "dbtProdTarget", "not set"); !strings.Contains(l.Fix, "--dbt-prod-target") {
		t.Errorf("dbt prod: %+v", l)
	}

	p = goodProbes()
	p.AsYou = true
	line(t, Run(context.Background(), p), "BigQuery", "as you, not CI's identity")
	p.NoAccess = true
	for _, l := range Run(context.Background(), p).Lines {
		if l.Name == "BigQuery" || l.Name == "Data Lineage" {
			t.Errorf("NoAccess still probed: %+v", l)
		}
	}
}

func TestPreflightToken(t *testing.T) {
	expires := "2026-12-31"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/v4/personal_access_tokens/self":
			_ = json.NewEncoder(w).Encode(map[string]any{"scopes": []string{"api"}, "expires_at": expires})
		case "/api/v4/projects/g%2Fp/merge_requests/7":
			fmt.Fprint(w, `{"iid":7}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	repo := forge.RepoAt(forge.GitLab, srv.URL, "g/p")
	pr := &PR{Repo: repo, Number: 7, Token: "tok"}
	p := goodProbes()
	p.Comment, p.PR, p.Comments = true, pr, forge.NewComments(repo, 7, "tok", nil)
	p.Now = func() time.Time { return time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC) }
	if l := line(t, Run(context.Background(), p), "token", "api scope; expires 2026-12-31; reads merge request !7"); l.Status != Pass {
		t.Errorf("token: %+v", l)
	}
	expires = "2026-11-20"
	if l := line(t, Run(context.Background(), p), "token", "expires on 2026-11-20"); l.Status != Warn {
		t.Errorf("expiring: %+v", l)
	}
	expires = ""
	p.Comments = forge.NewComments(repo, 8, "tok", nil)
	if l := line(t, Run(context.Background(), p), "token", "couldn't read merge request !7"); l.Status != Warn {
		t.Errorf("unreadable MR: %+v", l)
	}

	p = goodProbes()
	p.Comment, p.PRErr = true, fmt.Errorf("%w: set XF_FORGE_TOKEN", ErrNoToken)
	pre := Run(context.Background(), p)
	if l := line(t, pre, "token", "no token to comment with"); l.Status != Warn || pre.Stops() {
		t.Errorf("no token: %+v, stops %v", l, pre.Stops())
	}
	p.PRErr = ErrNoPR
	if l := line(t, Run(context.Background(), p), "token", "doesn't comment"); l.Status != Skip {
		t.Errorf("no PR: %+v", l)
	}
}

func TestReportWithPreflight(t *testing.T) {
	stopped := &Preflight{Lines: []Line{{Name: "@dataform/core", Status: Fail, Detail: "missing", Fix: "run npm ci"}}}
	r := &Report{Project: ".", Preflight: stopped}
	md := Markdown(r, Options{})
	if !strings.Contains(md, "❌ Neither check was made") || !strings.Contains(md, "| ❌ | @dataform/core | missing<br>→ run npm ci |") {
		t.Errorf("stopped markdown:\n%s", md)
	}
	if a, _ := Plan(r, Options{}, "abc", ""); a != Leave {
		t.Errorf("a stopped first run posts: %v", a)
	}
	a, body := Plan(r, Options{}, "abc", Body(Marker("."), "old", "### xf check\n\nold report"))
	if a != Edit || !strings.Contains(body, "Couldn't check this push (abc):** the preflight found what stops both checks") ||
		!strings.Contains(body, "| ❌ | @dataform/core |") || !strings.Contains(body, "old report") {
		t.Errorf("stopped edit %v:\n%s", a, body)
	}
	data, err := JSON(r, Options{})
	if err != nil || !strings.Contains(string(data), `"preflight": {`) {
		t.Errorf("JSON: %s, %v", data, err)
	}
}

func TestPreflightMissingGcloudAndNpmHints(t *testing.T) {
	p := goodProbes()
	p.Bin, p.BinErr, p.NpmMissing = "", errors.New(`could not find "dataform" on PATH`), true
	p.AsYou, p.GcloudMissing = true, true
	p.ADC = func(context.Context) gcpauth.ADC { return gcpauth.ADC{Error: "no Application Default Credentials"} }
	pre := Run(context.Background(), p)
	df := line(t, pre, "Dataform CLI", "dataform")
	if !strings.Contains(df.Fix, "Node.js") {
		t.Errorf("Dataform CLI fix = %q, want Node.js prerequisite", df.Fix)
	}
	g := line(t, pre, "Google", "no Application Default Credentials")
	if !strings.Contains(g.Fix, "Google Cloud CLI") || !strings.Contains(g.Fix, gcpauth.LoginHint) {
		t.Errorf("Google fix = %q, want gcloud install + login hint", g.Fix)
	}
}

// fakeGit answers the git calls of the base branch: the refs there are, and
// what fails.
func fakeGit(refs []string, fails map[string]error) func(args ...string) (string, error) {
	return func(args ...string) (string, error) {
		if err := fails[strings.Join(args, " ")]; err != nil {
			return "", err
		}
		if args[0] == "rev-parse" && args[1] == "--verify" && !slices.Contains(refs, strings.TrimSuffix(args[3], "^{commit}")) {
			return "", errors.New("exit status 1")
		}
		return "1125280aaaa", nil
	}
}

func TestPreflightBaseBranch(t *testing.T) {
	notRepo := &exec.ExitError{Stderr: []byte("fatal: not a git repository (or any of the parent directories): .git\n")}
	dubious := &exec.ExitError{Stderr: []byte("fatal: detected dubious ownership in repository at 'x'\nTo add an exception…\n")}
	inside := "rev-parse --is-inside-work-tree"
	for _, c := range []struct {
		name        string
		git         func(args ...string) (string, error)
		asYou, here bool // here: LocalBase
		status      Status
		detail, fix string
	}{
		{"never fetched, yours", fakeGit(nil, nil), true, false, Fail, "no origin/main: xf never fetches", "git fetch origin main; if your default branch"},
		{"never fetched, CI", fakeGit(nil, nil), false, false, Fail, "no origin/main", "git fetch origin main before xf runs"},
		{"no remote", fakeGit(nil, map[string]error{"remote get-url origin": errors.New("no")}), true, false, Fail, "no origin remote", "git remote add origin"},
		{"no repository", fakeGit(nil, map[string]error{inside: notRepo}), true, false, Fail, "isn't in a Git repository", "Git clone"},
		{"another user's folder", fakeGit(nil, map[string]error{inside: dubious}), false, false, Fail, "git refused: fatal: detected dubious ownership in repository at 'x'", "git status"},
		{"no git", fakeGit(nil, map[string]error{inside: exec.ErrNotFound}), true, false, Fail, "git isn't on PATH", "git-scm.com"},
		{"only a local branch", fakeGit([]string{"main"}, nil), true, false, Fail, "no origin/main", ""},
		{"only a local branch, which will do", fakeGit([]string{"main"}, nil), true, true, Pass, "main (merge-base 1125280; there is no origin/main here)", ""},
	} {
		p := goodProbes()
		p.Git, p.AsYou, p.LocalBase = c.git, c.asYou, c.here
		if l := line(t, Run(context.Background(), p), "Base branch", c.detail); l.Status != c.status || !strings.Contains(l.Fix, c.fix) {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
}

// Outside CI the fixes are for your computer: no XF_ARGS, no CI variables.
func TestPreflightFixesForYou(t *testing.T) {
	p := goodProbes()
	p.AsYou, p.CoreVersion, p.Prod = true, "", Prod{Key: "prodCompilerOptions"}
	p.Bin, p.BinErr = "", dataform.ErrNotOnPath
	p.DryRun = func(context.Context, string, string) error { return &warehouse.APIError{Status: 403, Message: "no"} }
	pre := Run(context.Background(), p)
	for _, l := range pre.Lines {
		if strings.Contains(l.Fix, "XF_") || strings.Contains(l.Fix, "the identity") {
			t.Errorf("%s's fix is for CI: %s", l.Name, l.Fix)
		}
	}
	if l := line(t, pre, "Dataform CLI", "not found on PATH"); !strings.Contains(l.Fix, dataform.InstallCommand) {
		t.Errorf("CLI: %+v", l)
	}
	p.ADC = func(context.Context) gcpauth.ADC {
		return gcpauth.ADC{Type: "service_account", SourceFrom: "$GOOGLE_APPLICATION_CREDENTIALS", Error: "private key parse failed"}
	}
	if l := line(t, Run(context.Background(), p), "Google", "private key"); l.Fix != "check $GOOGLE_APPLICATION_CREDENTIALS" {
		t.Errorf("a broken key file: %+v", l)
	}
}

func TestPreflightNoNetwork(t *testing.T) {
	p := goodProbes()
	p.NoNetwork = true
	p.DryRun = func(context.Context, string, string) error { t.Error("dry ran"); return nil }
	p.Lineage = func(context.Context, string, string) error { t.Error("searched lineage"); return nil }
	pre := Run(context.Background(), p)
	for _, name := range []string{"BigQuery", "Data Lineage"} {
		if l := line(t, pre, name, "--no-network"); l.Status != Skip {
			t.Errorf("%+v", l)
		}
	}
}

func TestSetupText(t *testing.T) {
	p := &Preflight{Lines: []Line{
		{Name: "Dataform CLI", Status: Pass, Detail: "3.1.2"},
		{Name: "Google", Status: Fail, Detail: "not signed in", Fix: "sign in"},
		{Name: "Base branch", Status: Fail, Detail: "no origin/main", Fix: "git fetch origin main"},
	}}
	want := `Setup isn't finished: 2 things to fix

  ok    Dataform CLI  3.1.2
  FAIL  Google        not signed in
                      → sign in
  FAIL  Base branch   no origin/main
                      → git fetch origin main

Or fix these in your browser: xf web
`
	if got := p.SetupText(false, 0, "xf web"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	p.Lines = p.Lines[:2]
	if got := p.SetupText(false, 0, ""); !strings.HasPrefix(got, "Setup isn't finished: 1 thing to fix\n") || strings.Contains(got, "browser") {
		t.Errorf("one thing, no browser:\n%s", got)
	}
}
