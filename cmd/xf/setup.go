package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/diagnose"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// setupCheck is the project xf cost or xf impact checks. Once the check has
// failed, explain says whether its setup is why: a check that works probes
// nothing.
type setupCheck struct {
	tool, root, base string
	head             changes.Head
	settings         config.Loaded
	// dir is --dir as given, "" for none.
	dir string
	// probes are the preflight's, or fakes in tests.
	probes func() check.Probes
}

func newSetupCheck(tool, root, base string, head changes.Head, settings config.Loaded, dir string) setupCheck {
	return setupCheck{tool: tool, root: root, base: base, head: head, settings: settings, dir: dir,
		probes: func() check.Probes { return preflightProbes(tool, root, base, settings, false, nil, nil) }}
}

// setupError is a check its setup stopped: the whole checklist, rather than
// the first thing that was missing.
type setupError struct {
	pre *check.Preflight
	// web opens xf web to fix them in, "" when it can't.
	web string
	err error // what stopped the check
}

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

// explain is err with the checklist, when the setup is what stopped a
// Dataform project's check, else err.
func (s setupCheck) explain(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil || s.tool != backend.Dataform || !s.stopped(ctx, err) {
		return err
	}
	p := s.probes()
	p.LocalBase = true // as changes.ResolveBase does
	p.Version = dataformVersion
	pre := runPreflight(ctx, p)
	if ctx.Err() != nil || !pre.Stops() {
		return err
	}
	e := &setupError{pre: pre, err: err}
	// xf web opens without a CLI on PATH, to install it, but not with a
	// dataformBin that names none; and a CI job has no browser.
	if p.AsYou && (p.BinErr == nil || errors.Is(p.BinErr, dataform.ErrNotOnPath)) {
		e.web = "xf web"
		if s.dir != "" {
			dir := s.dir
			if strings.ContainsAny(dir, " \t") {
				dir = strconv.Quote(dir)
			}
			e.web += " --dir " + dir
		}
	}
	return e
}

// stopped says a check that ended with err was stopped by its setup: no
// CLI, no @dataform/core, no base branch, no Google credentials or no
// permission to dry run. The CLI and the branch are looked at here, in
// milliseconds and with no network. An error from xf serve is only text, so
// the others are told by the text of theirs: a
// compile can fail for its own reasons where @dataform/core isn't installed
// too, and that error must show.
func (s setupCheck) stopped(ctx context.Context, err error) bool {
	if _, err := resolveBin(s.settings); err != nil {
		return true
	}
	_, baseErr := changes.ResolveBase(ctx, s.root, s.base, s.head)
	if baseErr != nil && !errors.Is(baseErr, changes.ErrNotPushed) && !errors.Is(baseErr, changes.ErrDetached) {
		return true
	}
	text := err.Error()
	return diagnose.NeedsCoreInstall(text) || slices.ContainsFunc([]error{warehouse.ErrAuth, lineage.ErrAuth, cost.ErrRefused},
		func(e error) bool { return strings.Contains(text, e.Error()) })
}

// dataformVersion is the version of the Dataform CLI at bin.
func dataformVersion(ctx context.Context, bin string) (string, error) {
	return dataform.Backend{Bin: bin}.Version(ctx)
}

// printCheckError says on stderr why cmd's check couldn't be made, as the
// setup checklist when that is why. color is the --color flag's value.
func printCheckError(cmd string, err error, color string) {
	setup, ok := errors.AsType[*setupError](err)
	if !ok {
		fmt.Fprintln(os.Stderr, cmd+":", err)
		return
	}
	colour, _ := useColor(color, os.Stderr, os.Getenv) // parsed before the check
	fmt.Fprint(os.Stderr, setup.pre.SetupText(colour, terminalWidth(os.Stderr), setup.web))
}
