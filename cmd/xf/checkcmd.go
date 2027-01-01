package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/impact"
)

// checkFlags are xf check's own flags.
type checkFlags struct {
	pushed      bool
	opts        check.Options
	output      string
	asJSON      bool
	comment     bool
	codequality string
	// preflight runs the probes alone.
	preflight bool
	// attention filters the Markdown printed or written to output, not
	// the comment.
	attention bool
}

// printed are the options of the report printed or written to --output.
func (cf checkFlags) printed() check.Options {
	o := cf.opts
	o.Attention = cf.attention
	return o
}

// runCheck checks the branch's column impact and query cost in one report
// (ADR 0040) and returns the exit code.
func runCheck(args []string) int {
	if len(args) > 0 && args[0] == "init" {
		return runCheckInit(args[1:])
	}
	fs := flag.NewFlagSet("xf check", flag.ContinueOnError)
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, config.KeyDataformBin, config.KeyDbtBin, config.KeyDbtTarget, config.KeyDbtProdTarget, config.KeyDbtCompileWithHooks, config.KeyDbtColumnLineage,
		config.KeyDatabricksWarehouse, config.KeyDatabricksProfile, config.KeyDatabricksSystemTables, config.KeySnowflakeWarehouse, config.KeySnowflakeConnection,
		config.KeyDefaultBranch, config.KeyDevCompilerOptions, config.KeyProdCompilerOptions, config.KeyDisableDryRunPreOps, config.KeyLineageProjects,
		config.KeyQueryHistoryProjects, config.KeyQueryHistoryDays, config.KeyQueryHistoryMaxGB, config.KeyUSDPerTiB)
	pushed := fs.Bool("pushed", false, "check the branch pushed to origin (what an API run compiles) instead of the working tree; Dataform only")
	failOn := fs.String("fail-on", "", "exit 1 when a column change of this `severity` or worse is found: critical, warning or unknown")
	failOnUnchecked := fs.Bool("fail-on-unchecked", false, "exit 1 when any changed model failed to check (dry run or schema error; ignores operations/scripts and tables not yet built)")
	failOver := fs.String("fail-over", "", "exit 1 when the changed actions scan more than this `size` between them, e.g. 100GB (units are binary)")
	failOverDelta := fs.String("fail-over-delta", "", "exit 1 when the branch adds more than this `size` of scan per run compared to the merge-base, e.g. 50GB (units are binary)")
	failOnUnfiltered := fs.Bool("fail-on-unfiltered", false, "exit 1 when any estimated query reads a partitioned table without naming its partition column, or couldn't be checked for that")
	failOnUnestimated := fs.Bool("fail-on-unestimated", false, "exit 1 when any changed action could not be estimated, or only without the DML in its pre_operations")
	quietUnder := fs.String("quiet-under", "1GiB", "a run that grows by less than this `size` isn't worth a comment on cost alone")
	output := fs.String("output", "", "write the report to `path` instead of stdout")
	fs.StringVar(output, "o", "", "")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	comment := fs.Bool("comment", false, "post the report on the pull request (merge request) as one comment, edited on each push; in GitHub Actions or GitLab CI")
	codequality := fs.String("codequality", "", "also write the findings as a GitLab Code Quality report to `path`")
	attention := fs.Bool("attention", false, "list only the models and actions that need a look in the Markdown it prints or writes to --output, as xf impact --attention and xf cost --attention do (a run growing by --quiet-under or more needs one); the --comment stays whole")
	preflight := fs.Bool("preflight", false, "only probe what the checks need (tools, git history, prod settings, Google access, the token), print the checklist, and exit 0, or 2 when something stops them")
	commandUsage(fs, "xf check [flags]", `Checks the column impact and the query cost of the actions this branch
changes, as xf impact and xf cost do, in one report for a pull request:
Markdown, or JSON with --json. On a terminal it prints the two reports as
text instead, unless --output is given (- is stdout, as Markdown). With
--comment it posts the report on the pull request (GitHub Actions) or merge
request (GitLab CI) as one comment, edited on each push, and only when there
is something to say. In GitHub Actions the findings also go on the changed
lines; --codequality writes them for GitLab. Progress goes to stderr.

It first probes, in seconds, what the checks need, and prints the checklist
on stderr; a probe that makes a check impossible stops it there. Exits 0, 1
when --fail-on or --fail-over trips, or 2 when neither check could be made,
or --comment couldn't comment (the checks run first).

  xf check init gitlab|github   writes the CI job (see xf check init --help)`)
	help, err := parseArgs(fs, args)
	if help {
		return check.OK
	}
	if err == nil && fs.NArg() > 0 {
		err = fmt.Errorf("unexpected arguments: %v (see xf check --help)", fs.Args())
	}
	cf := checkFlags{pushed: *pushed, output: *output, asJSON: *asJSON, comment: *comment, codequality: *codequality, preflight: *preflight, attention: *attention}
	cf.opts.FailOnUnchecked = *failOnUnchecked
	cf.opts.Cost.FailOnUnfiltered = *failOnUnfiltered
	cf.opts.Cost.FailOnUnestimated = *failOnUnestimated
	if err == nil && *attention && *asJSON {
		err = errors.New("--attention can't be used with --json, which has every model and action")
	}
	if err == nil {
		err = sf.checkFlag(config.KeyUSDPerTiB)
	}
	if err == nil {
		err = sf.checkFlag(config.KeyLineageProjects)
	}
	if err == nil {
		err = sf.checkFlag(config.KeyQueryHistoryProjects)
	}
	if err == nil {
		err = sf.checkFlag(config.KeyQueryHistoryDays)
	}
	if err == nil {
		err = sf.checkFlag(config.KeyQueryHistoryMaxGB)
	}
	if err == nil {
		cf.opts.FailOn, cf.opts.Gate, err = parseFailOn(*failOn)
	}
	if err == nil && *failOver != "" {
		if cf.opts.Cost.Threshold, err = cost.ParseSize(*failOver); err == nil && cf.opts.Cost.Threshold <= 0 {
			err = errors.New("must be more than 0")
		}
		if err != nil {
			err = fmt.Errorf("--fail-over: %w", err)
		}
	}
	if err == nil && *failOverDelta != "" {
		if cf.opts.Cost.DeltaThreshold, err = cost.ParseSize(*failOverDelta); err == nil && cf.opts.Cost.DeltaThreshold <= 0 {
			err = errors.New("must be more than 0")
		}
		if err != nil {
			err = fmt.Errorf("--fail-over-delta: %w", err)
		}
	}
	if err == nil {
		if cf.opts.QuietUnder, err = cost.ParseSize(*quietUnder); err != nil {
			err = fmt.Errorf("--quiet-under: %w", err)
		}
	}
	if err == nil {
		var code int
		if code, err = checkBranch(pf, sf, cf); err == nil {
			return code
		}
	}
	fmt.Fprintln(os.Stderr, "xf check:", err)
	return check.Failed
}

// parseFailOn reads --fail-on: critical, warning, unknown, or "" for no gate.
func parseFailOn(s string) (impact.Severity, bool, error) {
	switch s {
	case "":
		return 0, false, nil
	case "critical":
		return impact.SeverityCritical, true, nil
	case "warning":
		return impact.SeverityWarning, true, nil
	case "unknown":
		return impact.SeverityUnknown, true, nil
	}
	return 0, false, fmt.Errorf("--fail-on must be critical, warning or unknown, not %q", s)
}

func checkBranch(pf projectFlags, sf *settingFlags, cf checkFlags) (int, error) {
	root, name, err := pf.find()
	if err != nil {
		return 0, err
	}
	settings, err := sf.load(root)
	if err != nil {
		return 0, err
	}
	if settings.USDPerTiB != "" {
		cf.opts.Cost.USDPerTiB, _ = strconv.ParseFloat(settings.USDPerTiB, 64)
	}
	for _, w := range settings.Warnings {
		fmt.Fprintln(os.Stderr, "xf check:", w)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Find the pull request before the checks. A missing token waits for
	// them: the job fails after it has a report (ADR 0041).
	var pr *check.PR
	var prErr, tokenErr error
	if cf.comment {
		pr, prErr = check.FindPR(os.Getenv, os.ReadFile)
		switch {
		case errors.Is(prErr, check.ErrNoPR):
			fmt.Fprintln(os.Stderr, "xf check: not commenting:", prErr)
		case errors.Is(prErr, check.ErrNoToken):
			tokenErr = prErr
		case prErr != nil:
			return 0, fmt.Errorf("--comment: %w", prErr)
		}
	}
	commenting := pr != nil && pr.Token != ""

	base := cmp.Or(settings.DefaultBranch, config.DefaultBranch)
	prefix := gitPrefix(root)
	r := &check.Report{Project: cmp.Or(prefix, ".")}
	colour, err := useColor("auto", os.Stderr, os.Getenv)
	if err != nil {
		return 0, err
	}
	stopProbing := func() {}
	if isLiveTerminal(os.Stderr) { // a log has the checklist soon enough
		p := newCheckProgress(os.Stderr, colour, stepGroup{words: func(phase string) frontend.CheckStep { return frontend.CheckStep{Label: phase} }})
		p.step(rootGroup, "Check the tools, settings and access the checks need", 0, 0)
		stopProbing = p.done
	}
	r.Preflight = runPreflight(ctx, preflightProbes(name, root, base, settings, cf.comment, pr, prErr))
	stopProbing()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	fmt.Fprint(os.Stderr, r.Preflight.FormatText(colour, terminalWidth(os.Stderr)))
	if cf.preflight {
		if cf.asJSON {
			data, err := json.MarshalIndent(r.Preflight, "", "  ")
			if err != nil {
				return 0, err
			}
			if _, err := os.Stdout.Write(append(data, '\n')); err != nil {
				return 0, err
			}
		}
		if r.Preflight.Stops() {
			return check.Failed, nil
		}
		return check.OK, nil
	}
	if r.Preflight.Stops() {
		if cf.output != "" {
			if err := writeCheck(os.Stdout, cf.output, r, cf.printed(), cf.asJSON); err != nil {
				return 0, err
			}
		}
		if commenting {
			if err := postComment(ctx, pr, r, cf.opts, cmp.Or(pr.Commit, gitHead(root))); err != nil {
				fmt.Fprintln(os.Stderr, "xf check: --comment:", err)
			}
		}
		return 0, errors.New(r.Preflight.Reason())
	}

	b, err := openBackend(name, root, settings)
	if err != nil {
		return 0, err
	}
	steps := newCheckProgress(os.Stderr, colour, stepGroup{words: frontend.ImpactStep},
		stepGroup{name: impactGroup, words: frontend.ImpactStep, ahead: frontend.ImpactAhead},
		stepGroup{name: costGroup, words: frontend.CostStep, ahead: costStepsAhead(name)})
	defer steps.done()
	steps.step(rootGroup, frontend.FindingPhase+base, 0, 0) // before connect, which may have to start xf serve
	client, err := connect(ctx, root, b, nil)
	if err != nil {
		return 0, err
	}
	defer client.Close()

	head := changes.HeadWorktree
	if cf.pushed {
		head = changes.HeadPushed
	}

	disablePreOps := name == backend.Dataform && settings.DisableDryRunPreOps == "true"
	ireq := engine.ImpactRequest{DefaultBranch: base, Head: head, Refresh: true,
		DevCompilerOptions: settings.DevCompilerOptions, ProdCompilerOptions: settings.ProdCompilerOptions, LineageProjects: settings.LineageProjects,
		QueryHistoryProjects: settings.QueryHistoryProjects, QueryHistoryDays: settings.QueryHistoryDays, QueryHistoryMaxGB: settings.QueryHistoryMaxGB,
		Unset: unsetProdOptions(settings), DisableDryRunPreOps: disablePreOps}
	creq := engine.CostRequest{DefaultBranch: base, Head: head, Refresh: true,
		ProdCompilerOptions: settings.ProdCompilerOptions, Unset: unsetProdOptions(settings), DisableDryRunPreOps: disablePreOps}
	if name == backend.DBT {
		ireq.DevCompilerOptions, ireq.ProdCompilerOptions = "", ""
		ireq.DbtProdTarget, ireq.Unset = settings.DbtProdTarget, unsetDbtProdTarget(settings, os.Getenv)
		ireq.DbtColumnLineage = settings.DbtColumnLineage == "true"
		creq.DbtProdTarget, creq.Unset = settings.DbtProdTarget, unsetDbtProdTarget(settings, os.Getenv)
	}
	client.Prepare(engine.PrepareRequest{DefaultBranch: base, Head: head, Impact: true, Cost: true, DevCompilerOptions: ireq.DevCompilerOptions, ProdCompilerOptions: ireq.ProdCompilerOptions})
	if err := compileHead(ctx, client, head, "xf check"); err != nil {
		return 0, err
	}
	var impactErr, costErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		r.Impact, impactErr = client.ColumnImpact(ctx, ireq, func(p impact.Progress) { steps.step(impactGroup, p.Phase, p.Done, p.Total) })
		steps.finish(impactGroup, impactErr == nil)
	})
	wg.Go(func() {
		r.Cost, costErr = client.QueryCost(ctx, creq, func(p cost.Progress) { steps.step(costGroup, p.Phase, p.Done, p.Total) })
		steps.finish(costGroup, costErr == nil)
	})
	wg.Wait()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if impactErr != nil {
		r.ImpactError = explainCompile(ctx, client, impactErr).Error()
	}
	if costErr != nil {
		r.CostError = explainCompile(ctx, client, costErr).Error()
	}
	steps.done()

	// On a terminal the report is text, which says these itself.
	asText := !cf.asJSON && cf.output == "" && isLiveTerminal(os.Stdout) && !r.Neither()
	if !asText {
		if r.ImpactError != "" {
			fmt.Fprintln(os.Stderr, "xf check: column impact couldn't be checked:", r.ImpactError)
		} else if hint := impact.UnsetHint(r.Impact); hint != "" {
			fmt.Fprintln(os.Stderr, "xf check:", strings.ReplaceAll(hint, "`", ""))
		}
	}
	if r.CostError != "" && !asText {
		fmt.Fprintln(os.Stderr, "xf check: query cost couldn't be checked:", r.CostError)
	} else if r.Cost != nil && r.Cost.BaseError != "" {
		suffix := ""
		if cf.opts.Cost.DeltaThreshold > 0 {
			suffix = " (--fail-over-delta counted the total as growth)"
		}
		fmt.Fprintf(os.Stderr, "xf check: no change in cost against the merge-base is shown, as it could not be compiled: %s%s\n", r.Cost.BaseError, suffix)
	}

	if !r.Neither() {
		if asText {
			text := impact.TextOptions{Width: terminalWidth(os.Stdout)}
			if text.Color, err = useColor("auto", os.Stdout, os.Getenv); err != nil {
				return 0, err
			}
			text.Links = text.Color && hasHyperlinks(os.Getenv)
			fmt.Fprint(os.Stdout, "\n"+check.Text(r, cf.printed(), text))
		} else if err := writeCheck(os.Stdout, cf.output, r, cf.printed(), cf.asJSON); err != nil {
			return 0, err
		}
		notes := check.Notes(r, cf.opts, gitSource{root: root, mergeBase: mergeBase(r)}, prefix)
		if check.GitHubActions(os.Getenv) {
			fmt.Fprint(os.Stderr, check.GitHub(notes))
		}
		if cf.codequality != "" {
			data, err := check.CodeQuality(notes)
			if err == nil {
				err = writeFile(cf.codequality, data)
			}
			if err != nil {
				return 0, fmt.Errorf("--codequality: %w", err)
			}
		}
	}

	if commenting {
		commit := cmp.Or(pr.Commit, gitHead(root))
		if err := postComment(ctx, pr, r, cf.opts, commit); err != nil {
			return 0, fmt.Errorf("--comment: %w", err)
		}
	}
	switch {
	case r.Neither():
		return 0, errors.New("neither check could be made")
	case tokenErr != nil:
		return 0, fmt.Errorf("--comment: the checks ran, but %w", tokenErr)
	}
	return r.Code(cf.opts), nil
}

// postComment posts, edits or leaves the project's comment on pr.
func postComment(ctx context.Context, pr *check.PR, r *check.Report, o check.Options, commit string) error {
	cs := forge.NewComments(pr.Repo, pr.Number, pr.Token, nil)
	marker := check.Marker(r.Project)
	existing, err := cs.Find(ctx, func(body string) bool { return check.IsOurs(body, marker) })
	if err != nil {
		return err
	}
	prev := ""
	if existing != nil {
		prev = existing.Body
	}
	action, body := check.Plan(r, o, commit, prev)
	switch action {
	case check.Post:
		err = cs.Post(ctx, body)
		fmt.Fprintln(os.Stderr, "xf check: commented on", what(pr))
	case check.Edit:
		err = cs.Edit(ctx, existing.ID, body)
		fmt.Fprintln(os.Stderr, "xf check: edited the comment on", what(pr))
	default:
		fmt.Fprintln(os.Stderr, "xf check: nothing to comment on", what(pr))
	}
	return err
}

func what(pr *check.PR) string {
	if pr.Repo.Kind == forge.GitHub {
		return fmt.Sprintf("pull request #%d", pr.Number)
	}
	return fmt.Sprintf("merge request !%d", pr.Number)
}

// writeCheck writes the report as Markdown, or with asJSON as JSON: to
// output when given, else to w.
func writeCheck(w io.Writer, output string, r *check.Report, o check.Options, asJSON bool) error {
	data := []byte(check.Markdown(r, o))
	if asJSON {
		var err error
		if data, err = check.JSON(r, o); err != nil {
			return err
		}
	}
	if output != "" && output != "-" {
		return writeFile(output, data)
	}
	_, err := w.Write(data)
	return err
}

// writeFile writes data to path, making its folders.
func writeFile(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

// mergeBase is the merge-base a report compared with.
func mergeBase(r *check.Report) string {
	if r.Impact != nil && r.Impact.Comparison != nil {
		return r.Impact.Comparison.MergeBase
	}
	if r.Cost != nil && r.Cost.Comparison != nil {
		return r.Cost.Comparison.MergeBase
	}
	return ""
}

// gitPrefix is root's folder from its repository's root, "" at the root.
func gitPrefix(root string) string {
	out, err := exec.Command("git", "-C", root, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(string(out)), "/")
}

// gitHead is the commit checked out at root, "" when unknown.
func gitHead(root string) string {
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gitSource is check.Source for the project at root: its files on disk and
// their diff against mergeBase.
type gitSource struct{ root, mergeBase string }

func (s gitSource) Text(file string) string {
	data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(file)))
	if err != nil {
		return ""
	}
	return string(data)
}

func (s gitSource) Diff(file string) string {
	if s.mergeBase == "" {
		return ""
	}
	out, err := exec.Command("git", "-C", s.root, "diff", "-U0", "--no-color", "--no-ext-diff", s.mergeBase, "--", file).Output()
	if err != nil {
		return ""
	}
	return string(out)
}
