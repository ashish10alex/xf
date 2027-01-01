package check

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// stepProbes is a computer running goos with these programs on PATH, signed
// in when gcloud is one of them.
func stepProbes(goos string, programs ...string) StepProbes {
	p := StepProbes{
		GOOS: goos,
		LookPath: func(name string) (string, error) {
			if slices.Contains(programs, name) {
				return name, nil
			}
			return "", exec.ErrNotFound
		},
		Getenv: func(name string) string {
			if name == "DISPLAY" {
				return ":0"
			}
			return ""
		},
		ADC: gcpauth.ADC{Error: "no credentials"},
	}
	if slices.Contains(programs, "gcloud") {
		p.ADC = gcpauth.ADC{Type: "authorized_user"}
	}
	if !slices.Contains(programs, "dataform") {
		p.BinErr = fmt.Errorf("could not find dataform: %w", dataform.ErrNotOnPath)
	}
	return p
}

// stepStates is the steps in order, as "git done, gcloud todo".
func stepStates(steps []Step) string {
	var out []string
	for _, s := range steps {
		out = append(out, s.ID+" "+string(s.State))
	}
	return strings.Join(out, ", ")
}

func stepNamed(t *testing.T, steps []Step, id string) Step {
	t.Helper()
	i := slices.IndexFunc(steps, func(s Step) bool { return s.ID == id })
	if i < 0 {
		t.Fatalf("no step %q in %s", id, stepStates(steps))
	}
	return steps[i]
}

// Each step is to do when what it gives is missing, and one that needs an
// earlier step waits for it.
func TestStepsEachMissing(t *testing.T) {
	signedOut := func(p *StepProbes) { p.ADC = gcpauth.ADC{Error: "no credentials"} }
	for name, c := range map[string]struct {
		programs []string
		change   func(*StepProbes)
		want     string
		done     bool
	}{
		"nothing missing": {[]string{"git", "gcloud", "npm", "dataform"}, nil, "git done, gcloud done, signin done, node done, dataform done", true},
		"everything":      {nil, nil, "git todo, gcloud todo, signin waiting, node todo, dataform waiting", false},
		"git":             {[]string{"gcloud", "npm", "dataform"}, nil, "git todo, gcloud done, signin done, node done, dataform done", false},
		"gcloud":          {[]string{"git", "npm", "dataform"}, nil, "git done, gcloud todo, signin waiting, node done, dataform done", false},
		"sign-in":         {[]string{"git", "gcloud", "npm", "dataform"}, signedOut, "git done, gcloud done, signin todo, node done, dataform done", false},
		"node":            {[]string{"git", "gcloud"}, nil, "git done, gcloud done, signin done, node todo, dataform waiting", false},
		"dataform":        {[]string{"git", "gcloud", "npm"}, nil, "git done, gcloud done, signin done, node done, dataform todo", false},
		// What was only needed to get further isn't asked for.
		"npm, with the Dataform CLI": {[]string{"git", "gcloud", "dataform"}, nil, "git done, gcloud done, signin done, node done, dataform done", true},
		"gcloud, signed in": {[]string{"git", "npm", "dataform"}, func(p *StepProbes) { p.ADC = gcpauth.ADC{Type: gcpauth.MetadataServer} },
			"git done, gcloud done, signin done, node done, dataform done", true},
		"Apple's tools": {[]string{"git", "gcloud", "npm", "dataform"}, func(p *StepProbes) { p.GitStub = func(path string) bool { return path == "git" } },
			"git todo, gcloud done, signin done, node done, dataform done", false},
	} {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			p := stepProbes(goos, c.programs...)
			if c.change != nil {
				c.change(&p)
			}
			steps, unfinished := Steps(p)
			if got := stepStates(steps); got != c.want || unfinished == c.done {
				t.Errorf("%s missing on %s: %s, unfinished %v\nwant %s, unfinished %v", name, goos, got, unfinished, c.want, !c.done)
			}
		}
	}
}

// A step has a command that works on this computer, or its official
// installer's page: never neither, and never brew without Homebrew.
func TestStepsInstallHere(t *testing.T) {
	for name, c := range map[string]struct {
		goos              string
		programs          []string
		git, gcloud, node string
	}{
		"macOS with Homebrew": {"darwin", []string{"brew"}, "xcode-select --install", "brew install --cask gcloud-cli", "brew install node"},
		"macOS without":       {"darwin", nil, "xcode-select --install", gcpauth.GcloudInstallURL, dataform.NodeInstallURL},
		"Linux":               {"linux", nil, GitInstallURL, gcpauth.GcloudInstallURL, dataform.NodeInstallURL},
		"Windows":             {"windows", nil, GitInstallURL, gcpauth.GcloudInstallURL, dataform.NodeInstallURL},
	} {
		steps, _ := Steps(stepProbes(c.goos, c.programs...))
		for id, want := range map[string]string{StepGit: c.git, gcpauth.StepGcloud: c.gcloud, StepNode: c.node, StepDataform: dataform.InstallCommand} {
			s := stepNamed(t, steps, id)
			if s.Command+s.URL != want { // one of the two
				t.Errorf("%s: %s has command %q and URL %q, want %q", name, id, s.Command, s.URL, want)
			}
		}
	}
}

// Sign-in says what is wrong with it and how to sign in from here. One that
// has expired doesn't make a working setup unfinished.
func TestStepsSignIn(t *testing.T) {
	all := []string{"git", "gcloud", "npm", "dataform"}
	expired := gcpauth.ADC{Type: "authorized_user", Error: "reauth related error", Reauth: true}
	ssh := func(name string) string {
		if name == "SSH_CONNECTION" {
			return "10.0.0.1"
		}
		return ""
	}
	p := stepProbes("darwin", all...)
	p.ADC = expired
	steps, unfinished := Steps(p)
	s := stepNamed(t, steps, gcpauth.StepSignIn)
	if s.State != StepTodo || s.Detail != "your sign-in has expired" || s.Command != gcpauth.LoginCommand || unfinished {
		t.Errorf("expired: %+v, unfinished %v", s, unfinished)
	}

	p = stepProbes("darwin", "git", "gcloud")
	p.ADC = expired
	if _, unfinished = Steps(p); !unfinished {
		t.Error("expired, with no Dataform CLI: want unfinished")
	}

	for name, change := range map[string]func(*StepProbes){
		"over SSH":               func(p *StepProbes) { p.Getenv = ssh },
		"Linux with no display":  func(p *StepProbes) { p.GOOS, p.Getenv = "linux", func(string) string { return "" } },
		"open on another device": func(p *StepProbes) { p.Remote = true },
	} {
		p := stepProbes("darwin", all...)
		change(&p)
		steps, _ := Steps(p)
		s := stepNamed(t, steps, gcpauth.StepSignIn)
		if s.Command != gcpauth.LoginCommandFor(true) || !strings.Contains(s.Note, "link") {
			t.Errorf("%s: %q, %q", name, s.Command, s.Note)
		}
	}

	// A key file that doesn't work is mended, not signed in over.
	p = stepProbes("darwin", "git", "npm", "dataform")
	p.ADC = gcpauth.ADC{Type: "service_account", SourceFrom: "$" + gcpauth.EnvFile, Error: "invalid key"}
	steps, unfinished = Steps(p)
	s = stepNamed(t, steps, gcpauth.StepSignIn)
	if s.State != StepTodo || s.Command != "" || !strings.Contains(s.Note, gcpauth.EnvFile) || unfinished {
		t.Errorf("a broken key file: %+v, unfinished %v", s, unfinished)
	}
}

// A path to the Dataform CLI that was set and is wrong says so, and isn't
// fixed by installing one.
func TestStepsWrongDataformPath(t *testing.T) {
	p := stepProbes("darwin", "git", "gcloud", "npm")
	p.BinErr = fmt.Errorf("--dataform-bin: no such file")
	steps, unfinished := Steps(p)
	s := stepNamed(t, steps, StepDataform)
	if s.State != StepTodo || s.Command != "" || s.Detail != "--dataform-bin: no such file" || !unfinished {
		t.Errorf("%+v, unfinished %v", s, unfinished)
	}
}
