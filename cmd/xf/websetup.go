package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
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
		if toolMissing(settings) {
			// It may have been installed since xf started.
			toolpath.Refresh(ctx)
		}
		var adc gcpauth.ADC
		var cli gcpauth.CLI
		var wg sync.WaitGroup
		wg.Go(func() { adc = gcpauth.Lookup{}.ADC(ctx) })
		wg.Go(func() { cli = gcpauth.Lookup{}.Gcloud(ctx) })
		_, binErr := resolveBin(settings)
		stub := gitStub(ctx)
		wg.Wait()

		out := web.Setup{Alerts: gcpauth.Alerts(adc, cli)}
		out.Steps, out.Unfinished = check.Steps(check.StepProbes{GOOS: runtime.GOOS, LookPath: exec.LookPath, Getenv: os.Getenv,
			GitStub: stub, ADC: adc, BinErr: binErr, Remote: remote})
		for _, s := range out.Steps {
			for i := range out.Alerts { // the banner shows the command its button runs
				if out.Alerts[i].Step == s.ID && s.Command != "" {
					out.Alerts[i].Command = s.Command
				}
			}
		}
		return out
	}
}

// toolMissing says a program the setup's steps install isn't on PATH.
func toolMissing(settings config.Loaded) bool {
	for _, name := range []string{"git", "gcloud", "npm"} {
		if _, err := exec.LookPath(name); err != nil {
			return true
		}
	}
	_, err := resolveBin(settings)
	return err != nil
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
		if _, err := dataform.ResolveBinary("", os.Getenv, exec.LookPath); err != nil {
			toolpath.Refresh(ctx)
		}
		return compile(ctx)
	}
}
