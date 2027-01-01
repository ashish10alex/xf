package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
)

// fakeRepoAPI is the Dataform API with one repository, orders, in
// regions, and its release configurations.
type fakeRepoAPI struct {
	regions  []string
	releases []dataformapi.ProdRelease
	disabled []string
	err      error // of reading the release configurations
	asked    []dataformapi.Repository
}

func (f *fakeRepoAPI) FindRepository(_ context.Context, project, name string) ([]string, error) {
	if project != "acme-dev" || name != "orders" {
		return nil, nil
	}
	return f.regions, nil
}

func (f *fakeRepoAPI) ProdReleases(_ context.Context, repo dataformapi.Repository) ([]dataformapi.ProdRelease, []string, error) {
	f.asked = append(f.asked, repo)
	return f.releases, f.disabled, f.err
}

var (
	production = dataformapi.ProdRelease{Name: "production", GitCommitish: "main", Options: "--default-database=acme-data-prod"}
	staging    = dataformapi.ProdRelease{Name: "staging", GitCommitish: "develop", Options: "--default-database=acme-stg --vars=env=stg"}
)

// initProject is a Dataform project whose origin is orders, with main as
// its default branch; git false leaves it out of git.
func initProject(t *testing.T, git bool) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workflow_settings.yaml"), []byte("defaultProject: acme-dev\ndefaultDataset: core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if git {
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@example.com:acme/orders.git"},
			{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "--no-verify", "-m", "start"},
			{"update-ref", "refs/remotes/origin/main", "HEAD"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"}} {
			if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	return root
}

// testInit is an xf init of root with api, answered with answers; "" is
// one without a terminal.
func testInit(root string, api *fakeRepoAPI, answers string) (*initSetup, *bytes.Buffer) {
	var out bytes.Buffer
	return &initSetup{root: root, given: map[string]string{}, ask: answers != "", in: bufio.NewReader(strings.NewReader(answers)), out: &out, progress: io.Discard,
		look: &repoLookup{
			project: func(context.Context) (string, error) { return "acme-dev", nil },
			connect: func(context.Context) (repoAPI, error) {
				if api == nil {
					return nil, dataformapi.ErrAuth
				}
				return api, nil
			}}}, &out
}

func projectFile(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, config.ProjectFile))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func wantFile(t *testing.T, root string, lines ...string) {
	t.Helper()
	want := ""
	if len(lines) > 0 {
		want = "{\n  " + strings.Join(lines, ",\n  ") + "\n}\n"
	}
	if got := projectFile(t, root); got != want {
		t.Errorf("%s is\n%s\nwant\n%s", config.ProjectFile, got, want)
	}
}

const (
	locLine    = `"dataformLocation": "europe-west2"`
	repoLine   = `"dataformRepo": "orders"`
	branchLine = `"defaultBranch": "main"`
	prodLine   = `"prodCompilerOptions": "--default-database=acme-data-prod"`
)

func oneRegion(releases ...dataformapi.ProdRelease) *fakeRepoAPI {
	return &fakeRepoAPI{regions: []string{"europe-west2"}, releases: releases}
}

func TestInitSuggestsTheOneReleaseConfiguration(t *testing.T) {
	root := initProject(t, true)
	api := oneRegion(production)
	s, out := testInit(root, api, "y\n")
	if err := s.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, locLine, repoLine, branchLine, prodLine)
	want := `Found these settings for orders:

  Prod project   acme-data-prod   release configuration "production"
  Base branch    main             origin/HEAD
  Repository     orders           europe-west2, the origin remote's name, found in acme-dev

Save to ` + config.ProjectFile + `? [Y/n/edit] Saved. Commit the file so your team uses the same settings.

Next, on a branch: xf impact
`
	if out.String() != want {
		t.Errorf("printed\n%s\nwant\n%s", out, want)
	}
	if !slices.Equal(api.asked, []dataformapi.Repository{{Project: "acme-dev", Location: "europe-west2", Name: "orders"}}) {
		t.Errorf("asked for %+v", api.asked)
	}
}

func TestInitAnswers(t *testing.T) {
	plain := dataformapi.ProdRelease{Name: "production"}
	partial := production
	partial.NoFlag = []string{"pipelineConfig", "vars.list"}
	for _, c := range []struct {
		name    string
		api     *fakeRepoAPI
		answers string
		want    []string // the file's lines; nil for none
		printed string
	}{
		{"enter is yes", oneRegion(production), "\n", []string{locLine, repoLine, branchLine, prodLine}, ""},
		{"no", oneRegion(production), "n\n", nil, "Nothing saved."},
		{"stdin ends", oneRegion(production), " ", nil, "Nothing saved."},
		{"an answer it doesn't know", oneRegion(production), "what\ny\n", []string{locLine, repoLine, branchLine, prodLine}, "Answer y, n or edit."},
		{"a release configuration of the default targets", oneRegion(plain), "y\n", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": ""`}, "the default targets (acme-dev)"},
		{"what no flag says is named", oneRegion(partial), "y\n", []string{locLine, repoLine, branchLine, prodLine}, "also sets pipelineConfig, vars.list"},
		{"several, by number", oneRegion(production, staging), "9\n2\ny\n", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": "--default-database=acme-stg --vars=env=stg"`}, "Prod flags     --vars=env=stg"},
		{"several, by name", oneRegion(production, staging), "production\ny\n", []string{locLine, repoLine, branchLine, prodLine}, "2 release configurations"},
		{"several, skipped", oneRegion(production, staging), "skip\ny\n", []string{locLine, repoLine, branchLine}, "prodCompilerOptions is left unset"},
		{"several, none of them", oneRegion(production, staging), "none\nacme-other\ny\n", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": "--default-database=acme-other"`}, ""},
		{"none: a project", oneRegion(), "Not A Project\nacme-data-prod\ny\n", []string{locLine, repoLine, branchLine, prodLine}, "has no release configuration"},
		{"none: the default targets", oneRegion(), "default\ny\n", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": ""`}, ""},
		{"none: skip", oneRegion(), "skip\ny\n", []string{locLine, repoLine, branchLine}, "Prod project   skipped"},
		{"none: enter skips", oneRegion(), "\ny\n", []string{locLine, repoLine, branchLine}, ""},
		{"none: flags", oneRegion(), "--vars=\"x\n--schema-suffix=prod\ny\n", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": "--schema-suffix=prod"`}, "unclosed"},
		{"only disabled ones", &fakeRepoAPI{regions: []string{"europe-west2"}, disabled: []string{"old"}}, "skip\ny\n", []string{locLine, repoLine, branchLine}, "are disabled (old)"},
		{"no access to them", &fakeRepoAPI{regions: []string{"europe-west2"}, err: &dataformapi.APIError{Status: 403, Message: "denied"}}, "acme-data-prod\ny\n",
			[]string{locLine, repoLine, branchLine, prodLine}, "can't be read: denied"},
		{"two regions", &fakeRepoAPI{regions: []string{"us-central1", "europe-west2"}, releases: []dataformapi.ProdRelease{production}}, "2\ny\n",
			[]string{locLine, repoLine, branchLine, prodLine}, "more than one region"},
		{"edit", oneRegion(production), "edit\nacme-other\ndevelop\n\n-\ny\n", []string{repoLine, `"defaultBranch": "develop"`, `"prodCompilerOptions": "--default-database=acme-other"`}, "Base branch [main]"},
		{"edit: - leaves each unset", oneRegion(production), "edit\n-\n\n-\n-\ny\n", []string{branchLine}, "Prod project   skipped"},
		{"edit keeps with enter", oneRegion(production), "e\n\n\n\n\ny\n", []string{locLine, repoLine, branchLine, prodLine}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := initProject(t, true)
			s, out := testInit(root, c.api, c.answers)
			if err := s.run(context.Background()); err != nil {
				t.Fatal(err)
			}
			wantFile(t, root, c.want...)
			if !strings.Contains(out.String(), c.printed) {
				t.Errorf("printed\n%s\nwithout %q", out, c.printed)
			}
		})
	}
}

// Without a terminal nothing is asked, and a prod setting that was only
// found isn't saved.
func TestInitUnattended(t *testing.T) {
	prod := config.KeyProdCompilerOptions
	for _, c := range []struct {
		name    string
		git     bool
		api     *fakeRepoAPI
		given   map[string]string
		release string
		want    []string
		printed string
		err     string
	}{
		{"prod only found", true, oneRegion(production), nil, "", []string{locLine, repoLine, branchLine}, "--release-config=production saves it", ""},
		{"several found", true, oneRegion(production, staging), nil, "", []string{locLine, repoLine, branchLine}, "production, staging", ""},
		{"--release-config", true, oneRegion(production, staging), nil, "production", []string{locLine, repoLine, branchLine, prodLine}, "", ""},
		{"--release-config it lacks", true, oneRegion(production), nil, "prod", nil, "", "the repository has production"},
		{"--release-config disabled", true, &fakeRepoAPI{regions: []string{"europe-west2"}, disabled: []string{"old"}}, nil, "old", nil, "", "is disabled"},
		{"--release-config with no sign-in", true, nil, nil, "production", nil, "", "no usable Google sign-in"},
		{"--prod-compiler-options", true, oneRegion(), map[string]string{prod: "--default-database=acme-data-prod"}, "", []string{locLine, repoLine, branchLine, prodLine}, "", ""},
		{"--prod-compiler-options ''", true, oneRegion(production), map[string]string{prod: ""}, "", []string{locLine, repoLine, branchLine, `"prodCompilerOptions": ""`}, "", ""},
		{"both", true, oneRegion(production), map[string]string{prod: ""}, "production", nil, "", "pass one"},
		{"a flag that can't be read", true, oneRegion(), map[string]string{prod: `--vars="a`}, "", nil, "", "unclosed"},
		{"no sign-in", true, nil, nil, "", []string{branchLine}, "no usable Google sign-in", ""},
		{"no Dataform repository", true, &fakeRepoAPI{}, nil, "", []string{branchLine}, `no Dataform repository "orders" in acme-dev`, ""},
		{"two regions", true, &fakeRepoAPI{regions: []string{"a-1", "b-2"}}, nil, "", []string{branchLine}, "is in a-1 and b-2", ""},
		{"no git", false, oneRegion(production), map[string]string{prod: "--schema-suffix=x"}, "", []string{`"prodCompilerOptions": "--schema-suffix=x"`}, "no origin remote", ""},
		{"no git, a repository named", false, oneRegion(production), map[string]string{config.KeyDataformRepo: "orders"}, "production", []string{locLine, repoLine, prodLine}, "", ""},
		{"all by flags asks GCP nothing", false, nil, map[string]string{config.KeyDataformRepo: "orders", config.KeyDataformLocation: "europe-west2", config.KeyDefaultBranch: "main", prod: ""}, "",
			[]string{locLine, repoLine, branchLine, `"prodCompilerOptions": ""`}, "", ""},
		{"nothing found", false, oneRegion(production), nil, "", nil, "Left unset", "nothing to save"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := initProject(t, c.git)
			s, out := testInit(root, c.api, "")
			if c.given != nil {
				s.given = c.given
			}
			s.release = c.release
			err := s.run(context.Background())
			if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("err = %v, want %q", err, c.err)
			}
			wantFile(t, root, c.want...)
			if !strings.Contains(out.String(), c.printed) || strings.Contains(out.String(), "[Y/n/edit]") {
				t.Errorf("printed\n%s\nwant %q and no question", out, c.printed)
			}
		})
	}
}

func TestInitNoDataformCLI(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dataform.json"), []byte(`{"defaultDatabase": "acme-dev"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := config.Loaded{Settings: config.Settings{DataformBin: filepath.Join(root, "missing", "dataform")}}
	s, out := testInit(root, oneRegion(production), "")
	s.look.project = newRepoLookup(root, "", settings).project
	s.given = map[string]string{config.KeyDataformRepo: "orders", config.KeyDefaultBranch: "main"}
	if err := s.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, repoLine, branchLine)
	if !strings.Contains(out.String(), "could not find a dataform binary") {
		t.Errorf("printed\n%s", out)
	}
}

func TestInitKeepsTheFile(t *testing.T) {
	const old = `{"runMode": "api", "defaultBranch": "develop", "team": {"x": 1}}`
	write := func(t *testing.T, text string) string {
		root := initProject(t, true)
		if err := os.MkdirAll(filepath.Join(root, ".xf"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, config.ProjectFile), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}

	root := write(t, old)
	s, out := testInit(root, oneRegion(production), "y\n")
	if err := s.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, `"runMode": "api"`, locLine, repoLine, `"defaultBranch": "develop"`, prodLine, `"team": {"x": 1}`)
	for _, want := range []string{"already sets:", "defaultBranch   develop", "Add to " + config.ProjectFile + "? [Y/n/edit]"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printed\n%s\nwithout %q", out, want)
		}
	}
	if strings.Contains(out.String(), "Base branch") {
		t.Errorf("offers a key that is set:\n%s", out)
	}

	// Again: nothing is missing, and the file stays as it is.
	before := projectFile(t, root)
	s, out = testInit(root, nil, "")
	if err := s.run(context.Background()); err != nil || projectFile(t, root) != before || !strings.Contains(out.String(), "Nothing is missing") {
		t.Errorf("again: %v\n%s", err, out)
	}

	// An answer that is there, even "", isn't asked for.
	root = write(t, `{"prodCompilerOptions": ""}`)
	s, out = testInit(root, oneRegion(production), "n\n")
	if err := s.run(context.Background()); err != nil || projectFile(t, root) != `{"prodCompilerOptions": ""}` || strings.Contains(out.String(), "Prod project") {
		t.Errorf("prod set: %v\n%s", err, out)
	}

	// A flag can't change what the file says, and a broken file stops it.
	root = write(t, old)
	s, _ = testInit(root, nil, "")
	s.given[config.KeyDefaultBranch] = "main"
	if err := s.run(context.Background()); err == nil || projectFile(t, root) != old {
		t.Errorf("a flag against the file: %v", err)
	}
	root = write(t, `{"runMode"`)
	s, _ = testInit(root, nil, "")
	if err := s.run(context.Background()); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("a broken file: %v", err)
	}

	// --force replaces it, and says what goes.
	root = write(t, old)
	s, out = testInit(root, oneRegion(production), "y\n")
	s.force = true
	if err := s.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, locLine, repoLine, branchLine, prodLine)
	if !strings.Contains(out.String(), "which also sets: runMode, team") {
		t.Errorf("--force printed\n%s", out)
	}
}

// With nothing to put in its place, --force leaves the file and fails.
func TestInitForceWithNothingToSave(t *testing.T) {
	for _, answers := range []string{"", "skip\n"} {
		root := initProject(t, false)
		const old = `{"runMode": "api", "prodCompilerOptions": "--schema-suffix=x"}`
		if _, err := config.SetProjectKey(root, config.KeyRunMode, "api"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, config.ProjectFile), []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}
		s, out := testInit(root, nil, answers)
		s.force = true
		if err := s.run(context.Background()); err == nil || err.Error() != "nothing to save" {
			t.Errorf("err = %v", err)
		}
		if got := projectFile(t, root); got != old {
			t.Errorf("the file is now %s", got)
		}
		if strings.Contains(out.String(), "replaces") || strings.Contains(out.String(), "Saved") {
			t.Errorf("printed\n%s", out)
		}
	}
	// Without --force the file is kept, which is no error.
	root := initProject(t, false)
	if _, err := config.SetProjectKey(root, config.KeyRunMode, "api"); err != nil {
		t.Fatal(err)
	}
	s, out := testInit(root, nil, "")
	if err := s.run(context.Background()); err != nil || !strings.Contains(out.String(), "Nothing to add") {
		t.Errorf("%v\n%s", err, out)
	}
}

// The project, which can take a compile, is asked for once, and its time
// isn't the API's.
func TestRepoLookupAsksForTheProjectOnce(t *testing.T) {
	asked := 0
	look := &repoLookup{timeout: 20 * time.Millisecond,
		project: func(ctx context.Context) (string, error) {
			asked++
			if _, ok := ctx.Deadline(); ok {
				t.Error("finding the project has the API's deadline")
			}
			return "acme-dev", nil
		},
		connect: func(context.Context) (repoAPI, error) { return oneRegion(production), nil }}
	ctx := context.Background()
	if project, found, err := look.locations(ctx, "orders"); err != nil || project != "acme-dev" || len(found) != 1 {
		t.Errorf("locations = %s %v %v", project, found, err)
	}
	if releases, _, err := look.releases(ctx, "orders", "europe-west2"); err != nil || len(releases) != 1 {
		t.Errorf("releases = %v %v", releases, err)
	}
	if asked != 1 {
		t.Errorf("the project was asked for %d times", asked)
	}
	look.api = slowRepoAPI{}
	if _, _, err := look.locations(ctx, "orders"); err == nil || err.Error() != "the Dataform API didn't answer in time" {
		t.Errorf("a slow API: %v", err)
	}
}

// slowRepoAPI never answers.
type slowRepoAPI struct{ repoAPI }

func (slowRepoAPI) FindRepository(ctx context.Context, _, _ string) ([]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// The file the team shares takes nothing from the user's own.
func TestRunInitLeavesTheUsersSettingsOut(t *testing.T) {
	userDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", userDir)
	if err := os.MkdirAll(filepath.Join(userDir, "xf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "xf", "config.json"), []byte(`{"prodCompilerOptions": "--default-database=mine", "defaultBranch": "mine", "dataformRepo": "mine", "dataformLocation": "mine-1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := initProject(t, false)
	if err := runInit([]string{"--yes", "--dir", root, "--default-branch", "trunk"}); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, `"defaultBranch": "trunk"`)
}

// From a folder of the project it saves to the project's root, as the other
// commands find it; an explicit --dir must be the root.
func TestRunInitFromASubfolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(initProject(t, true))
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "definitions")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--yes", "--dataform-repo", "orders", "--dataform-location", "europe-west2", "--prod-compiler-options", ""}
	if err := runInit(append(args, "--dir", sub)); !errors.Is(err, backend.ErrNoProject) {
		t.Errorf("--dir on a folder inside the project: %v", err)
	}
	t.Chdir(sub)
	if err := runInit(args); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, locLine, repoLine, branchLine, `"prodCompilerOptions": ""`)
	if got := projectFile(t, sub); got != "" {
		t.Errorf("saved in the subfolder:\n%s", got)
	}
}

// Only what origin/HEAD says is offered as the default branch: not the
// fallback the other commands use.
func TestInitNamesNoBranchGitDoesNot(t *testing.T) {
	root := initProject(t, true)
	if out, err := exec.Command("git", "-C", root, "symbolic-ref", "-d", "refs/remotes/origin/HEAD").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s, out := testInit(root, oneRegion(), "")
	if err := s.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantFile(t, root, locLine, repoLine)
	if !strings.Contains(out.String(), "this clone has no origin/HEAD") {
		t.Errorf("printed\n%s", out)
	}
}

func TestRunInitDbtAsBefore(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dbt_project.yml"), []byte("name: shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runInit([]string{"--dir", root}); err == nil || !strings.Contains(err.Error(), "works on Dataform projects") {
		t.Errorf("err = %v", err)
	}
}

func TestSuggestReleases(t *testing.T) {
	ctx := context.Background()
	origin := func() string { return "git@example.com:acme/orders.git" }
	look := func(api repoAPI) *repoLookup {
		return &repoLookup{project: func(context.Context) (string, error) { return "acme-dev", nil }, connect: func(context.Context) (repoAPI, error) { return api, nil }}
	}
	got, err := suggestReleases(ctx, look(oneRegion(production, staging)), config.Loaded{}, origin)
	if err != nil || len(got) != 2 || got[0].Name != "production" {
		t.Errorf("found %+v, %v", got, err)
	}
	// The settings in effect name the repository before origin does.
	api := &fakeRepoAPI{}
	settings := config.Loaded{Settings: config.Settings{DataformRepo: "shop", DataformLocation: "us-east1"}}
	if _, err := suggestReleases(ctx, look(api), settings, origin); err != nil || api.asked[0] != (dataformapi.Repository{Project: "acme-dev", Location: "us-east1", Name: "shop"}) {
		t.Errorf("asked for %+v, %v", api.asked, err)
	}
	if _, err := suggestReleases(ctx, look(&fakeRepoAPI{}), config.Loaded{}, origin); err == nil {
		t.Error("no repository: no error")
	}
	if _, err := suggestReleases(ctx, look(api), config.Loaded{}, func() string { return "" }); err == nil {
		t.Error("no origin: no error")
	}
}
