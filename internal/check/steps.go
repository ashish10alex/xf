package check

import (
	"cmp"
	"errors"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// GitInstallURL is Git's official download page.
const GitInstallURL = "https://git-scm.com/downloads"

// StepState is how one step of the setup stands.
type StepState string

const (
	StepDone StepState = "done"
	StepTodo StepState = "todo"
	// StepWaiting is a step an earlier one must be done before.
	StepWaiting StepState = "waiting"
)

// The steps' IDs, which the page names them by; Google's are gcpauth's.
const (
	StepGit      = "git"
	StepNode     = "node"
	StepDataform = "dataform"
)

// Step is one step of setting a computer up for Dataform on BigQuery.
type Step struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// For says what the step is for, in a sentence.
	For   string    `json:"for"`
	State StepState `json:"state"`
	// Detail is what was found, such as a sign-in that has expired.
	Detail string `json:"detail,omitempty"`
	// Command does the step; "" when there is none for this computer, where
	// URL is the page to install it from.
	Command string `json:"command,omitempty"`
	URL     string `json:"url,omitempty"`
	// Note is what to expect of Command.
	Note string `json:"note,omitempty"`
	// After is the name of the step a waiting one waits for.
	After string `json:"after,omitempty"`
	// OffPath says the step is to do as its program isn't on PATH, where it
	// may be by now (toolpath.Refresh).
	OffPath bool `json:"-"`
}

// StepProbes are what Steps reads of the computer.
type StepProbes struct {
	GOOS     string
	LookPath func(string) (string, error)
	Getenv   func(string) string
	// GitStub says git, found at path, is macOS's stand-in for one, which
	// only offers to install it; nil for never.
	GitStub func(path string) bool
	ADC     gcpauth.ADC
	// BinErr is why the Dataform CLI wasn't found, nil when it was.
	BinErr error
	// Remote says the page may be open on another device (--allow-host),
	// where a browser opened here isn't seen.
	Remote bool
}

// Steps are the steps that set a computer up for a Dataform project, in the
// order to do them, and whether the setup is unfinished. A tool that isn't
// needed counts as done: gcloud and Node.js are there to sign in and to
// install the Dataform CLI.
//
// A sign-in that was made and has since failed isn't an unfinished setup:
// alone, it is the sign-in banner's (gcpauth.Alerts), as Workspace accounts
// must sign in again every few hours.
func Steps(p StepProbes) (steps []Step, unfinished bool) {
	has := func(name string) bool { _, err := p.LookPath(name); return err == nil }

	git := Step{ID: StepGit, Name: "Git", For: "Shows what your branch changes, and commits it.", State: StepDone}
	if path, err := p.LookPath("git"); err != nil {
		git.State, git.OffPath = StepTodo, true
	} else if p.GitStub != nil && p.GitStub(path) {
		git.State = StepTodo
	}
	if p.GOOS == "darwin" {
		// Apple's own, which needs no Homebrew (Homebrew needs it).
		git.Command, git.Note = "xcode-select --install", "macOS opens a window that installs it, in a few minutes."
	} else {
		git.URL = GitInstallURL
	}

	signedIn := p.ADC.Error == "" && p.ADC.Type != ""
	keyFile := p.ADC.OwnFile() // a login wouldn't be used
	gcloud := Step{ID: gcpauth.StepGcloud, Name: "Google Cloud CLI", For: "Signs you in to Google Cloud from this computer.", State: StepDone}
	gcloud.Command = gcpauth.GcloudInstallCommandFor(p.GOOS, p.LookPath)
	if gcloud.Command == "" {
		gcloud.URL = gcpauth.GcloudInstallURL
	}
	hasGcloud := has("gcloud")
	switch {
	case hasGcloud:
	case signedIn:
		gcloud.Detail = "not needed: you are signed in"
	case keyFile:
		gcloud.Detail = "not needed with a credentials file"
	default:
		gcloud.State, gcloud.OffPath = StepTodo, true
	}

	signIn := Step{ID: gcpauth.StepSignIn, Name: "Google sign-in", For: "Lets xf dry run your queries in BigQuery as you. Dry runs are free.", State: StepDone}
	headless := p.Remote || gcpauth.Headless(p.GOOS, p.Getenv)
	signIn.Command = gcpauth.LoginCommandFor(headless)
	signIn.Note = "Your browser opens to sign in."
	if headless {
		signIn.Note = "It prints a link: open it in your browser, sign in, and paste the code it gives in the terminal."
	}
	if !signedIn {
		signIn.State = StepTodo
		switch {
		case p.ADC.Reauth:
			signIn.Detail = "your sign-in has expired"
		case p.ADC.Type != "":
			signIn.Detail = "sign-in failed: " + p.ADC.Error
		case keyFile:
			signIn.Detail = p.ADC.Error
		}
		switch {
		case keyFile:
			signIn.Command, signIn.Note = "", "Check "+cmp.Or(p.ADC.SourceFrom, p.ADC.Source, "your credentials file")+"."
		case !hasGcloud:
			signIn.State, signIn.After = StepWaiting, gcloud.Name
		}
	}

	node := Step{ID: StepNode, Name: "Node.js", For: "Installs and runs the Dataform CLI.", State: StepDone}
	node.Command = dataform.NodeInstallCommandFor(p.GOOS, p.LookPath)
	if node.Command == "" {
		node.URL = dataform.NodeInstallURL
	}
	hasNpm, toInstall := has("npm"), errors.Is(p.BinErr, dataform.ErrNotOnPath)
	switch {
	case hasNpm:
	case toInstall:
		node.State, node.OffPath = StepTodo, true
	case p.BinErr != nil: // a path that was set, and is wrong
		node.Detail = "not needed: your settings name a Dataform CLI"
	default:
		node.Detail = "not needed: the Dataform CLI is installed"
	}

	cli := Step{ID: StepDataform, Name: "Dataform CLI", For: "Compiles this project to SQL.", State: StepDone, Command: dataform.InstallCommand}
	switch {
	case p.BinErr == nil:
	case !toInstall:
		cli.State, cli.Command, cli.Detail = StepTodo, "", p.BinErr.Error()
	case !hasNpm:
		cli.State, cli.After = StepWaiting, node.Name
	default:
		cli.State, cli.OffPath = StepTodo, true
	}

	steps = []Step{git, gcloud, signIn, node, cli}
	for _, s := range steps {
		if s.State != StepDone && (s.ID != gcpauth.StepSignIn || p.ADC.Type == "") {
			unfinished = true
		}
	}
	return steps, unfinished
}
