package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/gitscm"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// gitProject is a Dataform project in a repository on branch master, with
// origin/master and, with originHEAD, origin/HEAD naming it.
func gitProject(t *testing.T, originHEAD bool) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // as git names it
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(root, "definitions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workflow_settings.yaml"), []byte("defaultProject: acme-dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "master")
	git("add", "-A")
	git("commit", "-q", "-m", "one")
	git("update-ref", "refs/remotes/origin/master", "HEAD")
	if originHEAD {
		git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	}
	return root
}

// A master repository with origin/HEAD set needs no configuration, and the
// checks, xf config and xf web's settings page agree on it.
func TestDefaultBranchOfMasterRepository(t *testing.T) {
	root := gitProject(t, true)
	sf := addSettingFlags(flag.NewFlagSet("xf", flag.ContinueOnError), config.Keys...)
	settings, err := sf.load(root)
	if err != nil {
		t.Fatal(err)
	}
	if b := defaultBranch(t.Context(), root, settings); b != "master" {
		t.Errorf("the checks compare with %q", b)
	}
	if v, from := defaultSetting(config.KeyDefaultBranch, settings, root); v != "master" || from != gitscm.FromOriginHEAD {
		t.Errorf("xf config says %q from %q", v, from)
	}
	if k := keyOf(t, settingsView(sf, root, backend.Dataform), config.KeyDefaultBranch); k.Value != "master" || k.Default != "master" {
		t.Errorf("the settings page says %q, default %q", k.Value, k.Default)
	}
	p := preflightProbes(backend.Dataform, root, defaultBranch(t.Context(), root, settings), settings, false, nil, nil)
	p.NoAccess, p.ADC = true, nil
	for _, l := range check.Run(t.Context(), p).Lines {
		if l.Name == "Base branch" && (l.Status != check.Pass || !strings.HasPrefix(l.Detail, "origin/master ")) {
			t.Errorf("xf check says %+v", l)
		}
	}
	settings.DefaultBranch = "main"
	if b := defaultBranch(t.Context(), root, settings); b != "main" {
		t.Errorf("the setting lost to origin/HEAD: %q", b)
	}

	// xf web's base picker keeps what the team committed: a CI checkout may
	// have no origin/HEAD.
	var deps frontend.Deps
	addChangesDeps(&deps, root, settings, nil)
	for _, branch := range []string{"master", "main", "master"} {
		if err := deps.SaveBranch(branch); err != nil {
			t.Fatal(err)
		}
		if keys, err := config.ReadKeys(filepath.Join(root, config.ProjectFile)); err != nil || keys[config.KeyDefaultBranch] != branch {
			t.Errorf("picked %s: %v, the file says %q", branch, err, keys[config.KeyDefaultBranch])
		}
	}
}

func TestFindFrom(t *testing.T) {
	root := gitProject(t, false)
	sub := filepath.Join(root, "definitions")
	var said bytes.Buffer
	if got, tool, err := findFrom(sub, "", &said); err != nil || got != root || tool != backend.Dataform {
		t.Errorf("from a subfolder: %q, %q, %v", got, tool, err)
	}
	if said.String() != "xf: using the project in "+root+"\n" {
		t.Errorf("said %q", said.String())
	}
	said.Reset()
	if got, _, err := findFrom(root, "", &said); err != nil || got != root || said.Len() > 0 {
		t.Errorf("at the root: %q, %v, said %q", got, err, said.String())
	}

	// --dir keeps its meaning.
	none := ""
	if _, _, err := (projectFlags{dir: &sub, backend: &none}).find(); !errors.Is(err, backend.ErrNoProject) {
		t.Errorf("--dir looked above: %v", err)
	}
	t.Chdir(sub)
	if got, err := watchRoot(""); err != nil || got != root {
		t.Errorf("xf watch: %q, %v", got, err)
	}
	// xf web <folder> opens the folder it is given.
	if got, tool, _, err := findPath(sub, ""); err != nil || got != sub || tool != backend.Folder {
		t.Errorf("xf web <folder>: %q, %q, %v", got, tool, err)
	}
}

func TestExplainSetup(t *testing.T) {
	root := gitProject(t, true)
	exe, err := os.Executable() // stands in for the Dataform CLI
	if err != nil {
		t.Fatal(err)
	}
	good := config.Loaded{Settings: config.Settings{DataformBin: exe}, Sources: map[string]string{config.KeyDataformBin: "test"}}
	bad := config.Loaded{Settings: config.Settings{DataformBin: filepath.Join(root, "nope")}, Sources: map[string]string{config.KeyDataformBin: "test"}}
	signedOut := gcpauth.ADC{Error: "no Application Default Credentials"}
	signedIn := gcpauth.ADC{Type: "authorized_user"}
	denied := &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: User does not have bigquery.jobs.create permission in project acme-dev."}
	for _, c := range []struct {
		name, tool, base, dir, err string
		settings                   config.Loaded
		edit                       func(p *check.Probes)
		adc                        gcpauth.ADC
		probes                     bool // the preflight runs
		want                       []string
		web                        string
	}{
		{name: "worked", settings: good, adc: signedOut},
		{name: "a compile error", err: "the project has compile errors", settings: good, adc: signedOut},
		{name: "not signed in", err: "column impact: " + lineage.ErrAuth.Error() + ": sign in", settings: good, adc: signedOut,
			probes: true, want: []string{"Google not signed in"}, web: "xf web"},
		{name: "refused, but all is well now", err: warehouse.ErrAuth.Error(), settings: good, adc: signedIn, probes: true},
		{name: "no base branch", base: "nope", err: "neither origin/nope nor nope exists", settings: good, adc: signedIn,
			probes: true, want: []string{"Base branch no origin/nope"}, web: "xf web"},
		{name: "core isn't installed", err: "install @dataform/core: run dataform install", settings: good, adc: signedOut,
			edit:   func(p *check.Probes) { p.CoreVersion = "" },
			probes: true, want: []string{"@dataform/core", "Google not signed in"}, web: "xf web"},
		{name: "no CLI, and the rest too", base: "nope", err: "no dataform", settings: bad, adc: signedOut, dir: "my project",
			edit:   func(p *check.Probes) { p.Bin, p.BinErr = "", dataform.ErrNotOnPath },
			probes: true, want: []string{"Dataform CLI", "Base branch", "Google"}, web: `xf web --dir "my project"`},
		{name: "a wrong dataformBin, which xf web can't open with", err: "no dataform", settings: bad, adc: signedIn,
			edit:   func(p *check.Probes) { p.Bin, p.BinErr = "", errors.New("no such file") },
			probes: true, want: []string{"Dataform CLI"}},
		{name: "in CI", err: warehouse.ErrAuth.Error(), settings: good, adc: signedOut, edit: func(p *check.Probes) { p.AsYou = false },
			probes: true, want: []string{"Google"}},
		{name: "no permission to dry run", err: fmt.Errorf("%w: %w", cost.ErrRefused, denied).Error(), settings: good, adc: signedIn,
			edit:   func(p *check.Probes) { p.DryRun = func(context.Context, string, string) error { return denied } },
			probes: true, want: []string{"BigQuery jobs in acme-dev"}, web: "xf web"},
		{name: "no access to the tables", err: fmt.Errorf("%w: Access Denied: Table acme-prod:marts.orders", cost.ErrRefused).Error(), settings: good, adc: signedIn, probes: true},
		{name: "a dbt project", tool: backend.DBT, err: warehouse.ErrAuth.Error(), settings: good, adc: signedOut},
	} {
		t.Run(c.name, func(t *testing.T) {
			tool, base := c.tool, c.base
			if tool == "" {
				tool = backend.Dataform
			}
			if base == "" {
				base = "master"
			}
			probed := false
			s := newSetupCheck(tool, root, base, changes.HeadWorktree, c.settings, c.dir)
			s.probes = func() check.Probes {
				probed = true
				p := fakeProbes(c.edit)(t.Context(), root, c.settings)
				p.Bin = "" // nothing to ask the version of
				p.ADC = func(context.Context) gcpauth.ADC { return c.adc }
				p.Base = "origin/" + base
				p.Git = func(args ...string) (string, error) { return gitOut(root, args...) }
				return p
			}
			var in error
			if c.err != "" {
				in = errors.New(c.err)
			}
			out := s.explain(t.Context(), in)
			if probed != c.probes {
				t.Errorf("probed: %v, want %v", probed, c.probes)
			}
			if !errors.Is(out, in) {
				t.Errorf("lost the error: %v", out)
			}
			setup, ok := errors.AsType[*setupError](out)
			if ok != (len(c.want) > 0) {
				t.Fatalf("a checklist: %v, want %v", ok, len(c.want) > 0)
			}
			if !ok {
				return
			}
			for _, w := range c.want {
				if !strings.Contains(setup.pre.Reason(), w) {
					t.Errorf("no %q among what stops it: %s", w, setup.pre.Reason())
				}
			}
			if setup.web != c.web {
				t.Errorf("web = %q, want %q", setup.web, c.web)
			}
		})
	}
}

// expiredBQ is BigQuery with a login that is there, and has expired.
type expiredBQ struct{ warehouse.Warehouse }

var errExpired = fmt.Errorf("%w: Token has been expired or revoked.", warehouse.ErrAuth)

func (expiredBQ) Table(context.Context, string, string, string) (*warehouse.Table, error) {
	return nil, errExpired
}
func (expiredBQ) DefaultProject() string { return "" }

// A login file that is there but expired gets xf impact's checklist, not a
// report of models that weren't checked.
func TestImpactWithAnExpiredLogin(t *testing.T) {
	root := gitProject(t, true)
	adc := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(adc, []byte(`{"type":"authorized_user","client_id":"id","client_secret":"secret","refresh_token":"expired"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(gcpauth.EnvFile, adc)
	target := project.Target{Database: "acme-dev", Schema: "marts", Name: "orders"}
	g := project.NewGraph([]*project.Action{{ID: target.ID(), Target: target, Kind: project.KindTable, Query: "select 1 as id"}})
	g.DefaultDatabase = "acme-dev"
	res := &changes.Result{BaseRef: "origin/master", MergeBase: "abc1234", HeadRef: "feat",
		Diff: changes.Diff{Changed: []changes.Changed{{ID: target.ID(), Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}}}}
	refused := func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, errExpired }
	base := &changes.Source{Root: root, Compile: func(context.Context, string) (*project.Graph, error) { return nil, errors.New("not compiled") }}
	impactOf := impactChecker(func(context.Context) (warehouse.Warehouse, error) { return expiredBQ{}, nil }, refused, "", root, base, nil)

	report, err := impactOf(t.Context(), engine.ImpactRequest{}, res, g, func(impact.Progress) {})
	if report != nil || !errors.Is(err, warehouse.ErrAuth) {
		t.Fatalf("got %+v, %v", report, err)
	}
	exe, err2 := os.Executable()
	if err2 != nil {
		t.Fatal(err2)
	}
	s := newSetupCheck(backend.Dataform, root, "master", changes.HeadWorktree, config.Loaded{Settings: config.Settings{DataformBin: exe}, Sources: map[string]string{config.KeyDataformBin: "test"}}, "")
	s.probes = func() check.Probes {
		return fakeProbes(func(p *check.Probes) {
			p.Bin = ""
			p.ADC = func(context.Context) gcpauth.ADC { return gcpauth.ADC{Type: "authorized_user"} }
			p.DryRun = func(context.Context, string, string) error { return errExpired }
		})(t.Context(), root, config.Loaded{})
	}
	setup, ok := errors.AsType[*setupError](s.explain(t.Context(), errors.New(err.Error()))) // as xf serve sends it: text
	if !ok || setup.web != "xf web" {
		t.Fatalf("no checklist for %v", err)
	}
	if text := setup.pre.SetupText(false, 0, setup.web); !strings.Contains(text, "expired or revoked") || !strings.Contains(text, gcpauth.AuthHintFor(true)) {
		t.Errorf("the checklist doesn't say how to sign in:\n%s", text)
	}
}

// An expired login stops a dbt project's check on BigQuery too.
func TestDbtImpactWithAnExpiredLogin(t *testing.T) {
	root := dbtProject(t, "bigquery")
	adc := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(adc, []byte(`{"type":"authorized_user","client_id":"id","client_secret":"secret","refresh_token":"expired"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(gcpauth.EnvFile, adc)
	target := project.Target{Database: "p", Schema: "shop", Name: "orders"}
	g := project.NewGraph([]*project.Action{{ID: target.ID(), Target: target, Kind: project.KindTable, Query: "select 1 as id"}})
	res := &changes.Result{BaseRef: "origin/master", MergeBase: "abc1234", HeadRef: "feat",
		Diff: changes.Diff{Changed: []changes.Changed{{ID: target.ID(), Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}}}}
	pw := newProjectWarehouse(root, "", nil)
	pw.bq = func(context.Context) (warehouse.Warehouse, error) { return expiredBQ{}, nil }
	refused := func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, errExpired }
	report, err := dbtImpact(pw, refused, newDbtTargets(dbtBackendForTest(""), root, nil))(t.Context(), engine.ImpactRequest{}, res, g, func(impact.Progress) {})
	if report != nil || !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), gcpauth.AuthHint()) {
		t.Fatalf("got %+v, %v", report, err)
	}
}
