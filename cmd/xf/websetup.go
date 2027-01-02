package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sync"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/toolpath"
	"github.com/ashish10alex/xf/internal/web"
)

// webSetup is how xf web looks at the setup of a Dataform project opened
// with settings, nil for another backend's, which has no setup list. remote
// says other devices can open the page.
func webSetup(name string, settings config.Loaded, remote bool) func(ctx context.Context) web.Setup {
	if name != backend.Dataform {
		return nil
	}
	return func(ctx context.Context) web.Setup {
		var adc gcpauth.ADC
		var cli gcpauth.CLI
		gcloud := func() { cli = gcpauth.Lookup{}.Gcloud(ctx) }
		var wg sync.WaitGroup
		wg.Go(func() { adc = gcpauth.Lookup{}.ADC(ctx) })
		wg.Go(gcloud)
		wg.Wait()

		stub := gitStub(ctx)
		steps := func() ([]check.Step, bool) {
			_, binErr := resolveBin(settings)
			return check.Steps(check.StepProbes{GOOS: runtime.GOOS, LookPath: toolpath.LookPath, Getenv: os.Getenv,
				GitStub: stub, ADC: adc, BinErr: binErr, Remote: remote})
		}
		var out web.Setup
		out.Steps, out.Unfinished = steps()
		// What a step installs may have been since xf started.
		if offPath(out.Steps) && toolpath.Refresh(ctx) {
			out.Steps, out.Unfinished = steps()
		}
		// It may also have been found since by another project's look.
		if gcloudCame(cli, toolpath.LookPath) {
			gcloud()
		}
		out.Alerts = setupAlerts(gcpauth.Alerts(adc, cli), out.Steps, remote || gcpauth.Headless(runtime.GOOS, os.Getenv))
		return out
	}
}

// gcloudCame says cli was read while gcloud wasn't found, and it is now.
func gcloudCame(cli gcpauth.CLI, lookPath func(string) (string, error)) bool {
	if !cli.IsNotFound() {
		return false
	}
	_, err := lookPath("gcloud")
	return err == nil
}

// offPath says a step is to do for want of a program on PATH.
func offPath(steps []check.Step) bool {
	return slices.ContainsFunc(steps, func(s check.Step) bool { return s.OffPath })
}

// setupAlerts are alerts with the commands their banner's button runs: the
// steps', and gcloud's own sign-in for a computer with no browser to open
// (headless).
func setupAlerts(alerts []gcpauth.Alert, steps []check.Step, headless bool) []gcpauth.Alert {
	for i := range alerts {
		a := &alerts[i]
		if a.Step == gcpauth.StepCLILogin {
			a.Command = gcpauth.CLILoginCommandFor(headless)
		}
		for _, s := range steps {
			if a.Step == s.ID && s.Command != "" {
				a.Command = s.Command
			}
		}
	}
	return alerts
}

// gitStub says whether git at a path is macOS's /usr/bin/git with Apple's
// command line tools not installed: that one opens a window that offers to
// install them. Asking it its version would too, so xcode-select is asked.
func gitStub(ctx context.Context) func(path string) bool {
	return func(path string) bool {
		if runtime.GOOS != "darwin" || path != "/usr/bin/git" {
			return false
		}
		return exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Run() != nil
	}
}

// findingCLI is compile, for xf serve started before the Dataform CLI was
// installed: while there is none on PATH, it looks where a new terminal
// would first.
func findingCLI(compile func(context.Context) (*project.Graph, error)) func(context.Context) (*project.Graph, error) {
	return func(ctx context.Context) (*project.Graph, error) {
		if _, err := dataform.ResolveBinary("", os.Getenv, toolpath.LookPath); err != nil {
			toolpath.Refresh(ctx)
		}
		return compile(ctx)
	}
}
