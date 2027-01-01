package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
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
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/gitscm"
	"github.com/ashish10alex/xf/internal/lineage"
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

	// --dir keeps its meaning, and xf init writes only where it is run.
	none := ""
	if _, _, err := (projectFlags{dir: &sub, backend: &none}).find(); !errors.Is(err, backend.ErrNoProject) {
		t.Errorf("--dir looked above: %v", err)
	}
	t.Chdir(sub)
	if _, _, err := (projectFlags{dir: &none, backend: &none}).findHere(); !errors.Is(err, backend.ErrNoProject) {
		t.Errorf("findHere looked above: %v", err)
	}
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
