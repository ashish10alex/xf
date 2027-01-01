package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// Exit codes of xf impact.
const (
	impactOK     = 0
	impactFailOn = 1 // a change at or above --fail-on was found
	impactFailed = 2 // the check could not be made
)

// runImpact prints the column impact of the project's Changed Actions and
// returns the exit code.
func runImpact(args []string) int {
	fs := flag.NewFlagSet("xf impact", flag.ContinueOnError)
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, config.KeyDataformBin, config.KeyDbtBin, config.KeyDbtTarget, config.KeyDbtProdTarget, config.KeyDbtCompileWithHooks, config.KeyDbtColumnLineage,
		config.KeyDatabricksWarehouse, config.KeyDatabricksProfile, config.KeyDatabricksSystemTables, config.KeySnowflakeWarehouse, config.KeySnowflakeConnection,
		config.KeyDefaultBranch, config.KeyDevCompilerOptions, config.KeyProdCompilerOptions, config.KeyDisableDryRunPreOps, config.KeyLineageProjects,
		config.KeyQueryHistoryProjects, config.KeyQueryHistoryDays, config.KeyQueryHistoryMaxGB)
	pushed := fs.Bool("pushed", false, "compare the branch pushed to origin (what an API run compiles) instead of the working tree; Dataform only")
	failOn := fs.String("fail-on", "", "exit 1 when a change of this `severity` or worse is found: critical, warning or unknown")
	failOnUnchecked := fs.Bool("fail-on-unchecked", false, "exit 1 when any changed model failed to check (dry run or schema error; ignores operations/scripts and tables not yet built)")
	output := fs.String("output", "", "also write the report to `path`: as Markdown, for a pull request comment, or as JSON with --json")
	fs.StringVar(output, "o", "", "")
	asJSON := fs.Bool("json", false, "print the report as JSON instead of text")
	color := fs.String("color", "auto", "colour the text: `when` is auto (on a terminal, unless $NO_COLOR is set), always or never")
	web := fs.Bool("web", false, "open xf web on its Checks page instead, where the check runs as I runs it there")
	attention := fs.Bool("attention", false, "list only the models to fix, review or look into, in the text and the --output Markdown; the summary still counts every model")
	verbose := fs.Bool("verbose", false, "show how the report was generated (diff, schema dry-runs, reader sources and coverage)")
	fs.BoolVar(verbose, "v", false, "")
	commandUsage(fs, "xf impact [flags]", `Prints the column impact of the actions this branch changes, or with --json
as JSON for scripts; --output also writes it as Markdown for a pull request:
every changed table, view and incremental table (in dbt: model) is dry run
and compared with its table in BigQuery, and Dataplex is asked who reads the
columns it drops or retypes and the tables it deletes. A dbt project on
Databricks is checked there instead: each changed model's query is planned
with DESCRIBE QUERY on its SQL warehouse, which starts if it is stopped and
bills while it runs, and Unity Catalog gives the tables and their readers;
the report names the warehouse. It always checks
afresh, and shares the work with xf through xf serve. Progress goes to
stderr. With --web it opens xf web on the column impact tab of its Checks
page instead, where y copies the Markdown, and runs until ctrl+c as xf web
does. Exits 0, 1 with --fail-on when a change that severe is found, or 2
when the check could not be made.`)
	help, err := parseArgs(fs, args)
	if help {
		return impactOK
	}
	if err == nil && fs.NArg() > 0 {
		err = fmt.Errorf("unexpected arguments: %v (see xf impact --help)", fs.Args())
	}
	var threshold impact.Severity
	var gate bool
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
		threshold, gate, err = parseFailOn(*failOn)
	}
	if err == nil && *web && (*pushed || *failOn != "" || *failOnUnchecked || *output != "" || *asJSON || *attention || *verbose) {
		err = errors.New("--web can't be used with --pushed, --fail-on, --fail-on-unchecked, --output, --json, --attention or --verbose")
	}
	if err == nil && *attention && *asJSON {
		err = errors.New("--attention can't be used with --json, which has every model: keep those whose severity isn't low")
	}
	if err == nil && *verbose && *asJSON {
		err = errors.New("--verbose can't be used with --json, which already includes comparison and coverage details")
	}
	useColour := false
	if err == nil {
		useColour, err = useColor(*color, os.Stdout, os.Getenv)
	}
	if err == nil && *web {
		if err = startWeb(pf, sf, webStart{cmdName: "xf impact", check: "impact"}); err == nil {
			return impactOK
		}
	}
	if err == nil {
		var code int
		if code, err = checkImpact(pf, sf, *pushed, gate, threshold, *failOnUnchecked, *output, *asJSON, *color, impact.TextOptions{Color: useColour, Attention: *attention, Verbose: *verbose}); err == nil {
			return code
		}
	}
	printCheckError("xf impact", err, *color)
	return impactFailed
}

func checkImpact(pf projectFlags, sf *settingFlags, pushed, gate bool, threshold impact.Severity, failOnUnchecked bool, output string, asJSON bool, color string, text impact.TextOptions) (code int, err error) {
	root, name, err := pf.find()
	if err != nil {
		return 0, err
	}
	settings, err := sf.load(root)
	if err != nil {
		return 0, err
	}
	for _, w := range settings.Warnings {
		fmt.Fprintln(os.Stderr, "xf impact:", w)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	base := defaultBranch(ctx, root, settings)
	head := changes.HeadWorktree
	if pushed {
		head = changes.HeadPushed
	}
	defer func() { err = newSetupCheck(name, root, base, head, settings, *pf.dir).explain(ctx, err) }()
	b, err := openBackend(name, root, settings)
	if err != nil {
		return 0, err
	}
	progressColour, err := useColor(color, os.Stderr, os.Getenv)
	if err != nil {
		return 0, err
	}
	pr := newCheckProgress(os.Stderr, progressColour, stepGroup{words: frontend.ImpactStep, ahead: frontend.ImpactAhead})
	defer pr.done()
	pr.step(rootGroup, frontend.FindingPhase+base, 0, 0) // before connect, which may have to start xf serve
	client, err := connect(ctx, root, b, nil)
	if err != nil {
		return 0, err
	}
	defer client.Close()

	req := engine.ImpactRequest{DefaultBranch: base, Head: head, Refresh: true,
		DevCompilerOptions: settings.DevCompilerOptions, ProdCompilerOptions: settings.ProdCompilerOptions, LineageProjects: settings.LineageProjects,
		QueryHistoryProjects: settings.QueryHistoryProjects, QueryHistoryDays: settings.QueryHistoryDays, QueryHistoryMaxGB: settings.QueryHistoryMaxGB,
		Unset: unsetProdOptions(settings), DisableDryRunPreOps: name == backend.Dataform && settings.DisableDryRunPreOps == "true"}
	if name == backend.DBT {
		req.DevCompilerOptions, req.ProdCompilerOptions = "", ""
		req.DbtProdTarget, req.Unset = settings.DbtProdTarget, unsetDbtProdTarget(settings, os.Getenv)
		req.DbtColumnLineage = settings.DbtColumnLineage == "true"
	}
	client.Prepare(engine.PrepareRequest{DefaultBranch: base, Head: req.Head, Impact: true, DevCompilerOptions: req.DevCompilerOptions, ProdCompilerOptions: req.ProdCompilerOptions})
	if err := compileHead(ctx, client, req.Head, "xf impact"); err != nil {
		return 0, err
	}
	report, err := client.ColumnImpact(ctx, req, func(p impact.Progress) { pr.step(rootGroup, p.Phase, p.Done, p.Total) })
	pr.done()
	if err != nil {
		return 0, explainCompile(ctx, client, err)
	}
	text.Width = terminalWidth(os.Stdout)
	text.Links = text.Color && text.Width > 0 && hasHyperlinks(os.Getenv)
	if err := writeReport(os.Stdout, output, report, asJSON, text); err != nil {
		return 0, err
	}

	if hint := impact.UnsetHint(report); hint != "" && asJSON { // the text says it under its summary
		fmt.Fprintln(os.Stderr, "xf impact:", strings.ReplaceAll(hint, "`", ""))
	}
	worst, found := impact.Worst(report)
	if !(gate && threshold <= impact.SeverityUnknown) {
		if unknown := countUnknown(report); unknown == 1 {
			fmt.Fprintln(os.Stderr, "xf impact: the readers of 1 change could not be looked up; --fail-on doesn't count it (use --fail-on unknown to fail on it)")
		} else if unknown > 1 {
			fmt.Fprintf(os.Stderr, "xf impact: the readers of %d changes could not be looked up; --fail-on doesn't count them (use --fail-on unknown to fail on them)\n", unknown)
		}
	}
	if (gate && found && worst >= threshold) || (failOnUnchecked && (len(impact.UncheckedFailures(report)) > 0 || len(impact.PartiallyChecked(report)) > 0)) {
		return impactFailOn, nil
	}
	return impactOK, nil
}

// hasHyperlinks says the terminal is known to make OSC 8 links clickable.
// Others, and tmux, which may drop them, are shown the URL.
func hasHyperlinks(getenv func(string) string) bool {
	switch getenv("TERM_PROGRAM") {
	case "iTerm.app", "WezTerm", "ghostty", "vscode", "rio", "WarpTerminal":
		return true
	case "tmux", "screen":
		return false
	}
	switch getenv("TERM") {
	case "xterm-kitty", "xterm-ghostty", "alacritty":
		return true
	}
	return getenv("WT_SESSION") != ""
}

// writeReport writes the impact report to w as text, laid out as opts says,
// and to output when given as Markdown for a pull request comment; with
// asJSON, as JSON to both. opts.Attention goes for the Markdown too.
func writeReport(w io.Writer, output string, report *impact.Report, asJSON bool, opts impact.TextOptions) error {
	text, file := impact.FormatText(report, opts), impact.Markdown(report)+"\n"
	if opts.Attention {
		file = impact.AttentionMarkdown(report) + "\n"
	}
	if asJSON {
		data, err := impact.JSON(report)
		if err != nil {
			return err
		}
		text, file = string(data), string(data)
	}
	if _, err := io.WriteString(w, text); err != nil {
		return err
	}
	if output == "" {
		return nil
	}
	if dir := filepath.Dir(output); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(output, []byte(file), 0o644)
}

// countUnknown counts the changes whose readers couldn't be looked up.
func countUnknown(r *impact.Report) int {
	n := 0
	for _, t := range r.AtRisk {
		if t.Deleted && t.ReadersError != "" {
			n++
		}
		for _, c := range t.Columns {
			if c.ReadersError != "" && !c.Change.OnBase {
				n++
			}
		}
	}
	return n
}

// progressPrinter shows progress on one line rewritten in place on a
// terminal, else a line per phase, so CI logs stay short.
type progressPrinter struct {
	mu       sync.Mutex
	w        io.Writer
	terminal bool
	phases   map[string]string
	shown    bool
}

func newProgressPrinter(f *os.File) *progressPrinter {
	st, err := f.Stat()
	return &progressPrinter{w: f, terminal: err == nil && st.Mode()&os.ModeCharDevice != 0, phases: map[string]string{}}
}

func (p *progressPrinter) say(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.terminal {
		_, _ = fmt.Fprintf(p.w, "\r\x1b[K%s…", text)
		p.shown = true
		return
	}
	key := ""
	if prefix, _, ok := strings.Cut(text, ":"); ok {
		key = prefix
	}
	phase := text
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == ' ' {
			phase = text[:i]
			break
		}
	}
	if p.phases == nil {
		p.phases = map[string]string{}
	}
	if phase != p.phases[key] {
		p.phases[key] = phase
		_, _ = fmt.Fprintln(p.w, text+"…")
	}
}

func (p *progressPrinter) done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.terminal && p.shown {
		_, _ = fmt.Fprint(p.w, "\r\x1b[K")
	}
}

// impactChecker checks column impact for xf serve: the tables' schemas from
// BigQuery with the client bq makes, dry runs through dryRun (the engine's
// cached ones) and readers from Dataplex. With dev or prod compiler options
// it compiles the project at root once more with each, using bin: readers
// that are dev or prod runs fold into the actions they run, and with prod
// options the changes are compared with the tables prod runs build. plain
// compiles the merge-base, as it did for the Changed Actions.
func impactChecker(bq func(context.Context) (warehouse.Warehouse, error), dryRun func(ctx context.Context, project, location, sql string) (*warehouse.Check, error), bin, root string, plain *changes.Source, opts *optionSources) engine.ImpactFunc {
	lc := lazyLineage()
	jobCache := lineage.NewJobHistoryCache()
	viewCache := lineage.NewViewReadersCache()
	if opts == nil {
		opts = newOptionSources(bin, root, nil)
	}
	return func(ctx context.Context, req engine.ImpactRequest, res *changes.Result, g *project.Graph, progress func(impact.Progress)) (*impact.Report, error) {
		if g == nil {
			var err error
			if g, err = dataform.ParseCompileJSON(res.HeadJSON); err != nil {
				return nil, fmt.Errorf("the compile of %s: %w", res.HeadRef, err)
			}
		}
		client, err := lc(ctx)
		if err != nil {
			return nil, err
		}
		devRuns, err := runsToActionsWith(ctx, bin, root, config.KeyDevCompilerOptions, req.DevCompilerOptions, g, res, opts, progress)
		if err != nil {
			return nil, err
		}
		prodRuns, err := runsToActionsWith(ctx, bin, root, config.KeyProdCompilerOptions, req.ProdCompilerOptions, g, res, opts, progress)
		if err != nil {
			return nil, err
		}
		toAction := impact.ToProdFunc(merge(devRuns, prodRuns))
		var prodTarget func(string) string
		if req.ProdCompilerOptions != "" {
			prodTarget = impact.ProdTargetFunc(prodRuns)
		}
		tables := lineage.NewTables(lazyTables(bq)).WithReads(lineage.BigQueryTableReads)
		readers := lineage.NewSource(client, tables, g, toAction).WithProjects(config.ParseLineageProjects(req.LineageProjects)...)
		configureViewDefinitions(readers, bq, g.DefaultDatabase, viewCache)
		configureJobHistory(readers, bq, g.DefaultDatabase, req, jobCache)
		dr := newBillingDryRunner(dryRun, func(ctx context.Context) string {
			return billingProject(ctx, bq, g.DefaultDatabase)
		})
		var likelyProd chan []string
		if req.Unset != "" && req.ProdCompilerOptions == "" {
			likelyProd = make(chan []string, 1)
			named := append(config.ParseLineageProjects(req.LineageProjects), config.ParseLineageProjects(req.QueryHistoryProjects)...)
			named = slices.DeleteFunc(named, func(p string) bool { return strings.EqualFold(p, "auto") || strings.EqualFold(p, "org") })
			go func() { likelyProd <- impact.LikelyProd(ctx, g, res, named, tables.Schema) }()
		}
		report, err := impact.Run(ctx, res, g, impact.Deps{
			Schema:        tables.Schema,
			DryRun:        dr.run,
			Readers:       readers,
			ToProd:        toAction,
			ProdTarget:    prodTarget,
			DisablePreOps: req.DisableDryRunPreOps,
			AuthStops:     true,
			AuthAccount: func(ctx context.Context) string {
				return gcpauth.Lookup{}.ADC(ctx).Account
			},
			BaseReady: true,
			// The merge-base as Changed Actions compiled it, to tell the
			// base branch's changes from the branch's.
			Base: func(ctx context.Context) (*project.Graph, error) {
				data, err := plain.Commit(ctx, res.MergeBase)
				if err != nil {
					return nil, err
				}
				return dataform.ParseCompileJSON(data)
			},
		}, progress)
		if report != nil {
			report.BilledIn = dr.billedIn()
			if likelyProd != nil {
				report.LikelyProd = <-likelyProd
			}
		}
		return report, err
	}
}

// runsToActions maps the targets of a compile with the compiler options of
// key to the project's actions (see impact.DevToProd); nil without options.
// With res.Head == changes.HeadPushed, it compiles the pushed commit
// res.HeadSHA rather than the working tree.
func runsToActions(ctx context.Context, bin, root, key, options string, g *project.Graph, res *changes.Result, optSource func(key, options string, args []string) *changes.Source, progress func(impact.Progress)) (map[string]string, error) {
	return runsToActionsCore(ctx, bin, root, key, options, g, res, optSource, nil, progress)
}

func runsToActionsWith(ctx context.Context, bin, root, key, options string, g *project.Graph, res *changes.Result, opts *optionSources, progress func(impact.Progress)) (map[string]string, error) {
	var optSource func(key, options string, args []string) *changes.Source
	var wt func(ctx context.Context, options string, args []string, sig string) (*project.Graph, error)
	if opts != nil {
		optSource = opts.get
		wt = opts.worktree
	}
	return runsToActionsCore(ctx, bin, root, key, options, g, res, optSource, wt, progress)
}

func runsToActionsCore(ctx context.Context, bin, root, key, options string, g *project.Graph, res *changes.Result, optSource func(key, options string, args []string) *changes.Source, wt func(ctx context.Context, options string, args []string, sig string) (*project.Graph, error), progress func(impact.Progress)) (map[string]string, error) {
	if options == "" {
		return nil, nil
	}
	args, err := dataform.SplitOptions(options)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	progress(impact.Progress{Phase: "Compiling with " + key})
	var other *project.Graph
	if res.Head == changes.HeadPushed {
		if res.HeadSHA == "" || optSource == nil {
			return nil, fmt.Errorf("compiling with %s: pushed head commit is unknown", key)
		}
		var data []byte
		data, err = optSource(key, options, args).Commit(ctx, res.HeadSHA)
		if err == nil {
			other, err = dataform.ParseCompileJSON(data)
		}
	} else if wt != nil {
		other, err = wt(ctx, options, args, impact.Signature(res, g))
	} else {
		other, err = dataform.CompileWith(ctx, bin, root, args)
	}
	if err != nil {
		return nil, fmt.Errorf("compiling with %s: %w", key, err)
	}
	if other.HasErrors() {
		return nil, fmt.Errorf("compiling with %s %q: %s", key, options, other.Errors[0].Message)
	}
	return impact.DevToProd(other, g, res.Deleted), nil
}

// merge is the union of maps, the later winning.
func merge(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		maps.Copy(out, m)
	}
	return out
}

// lazyLineage makes a Data Lineage client on first use, as lazyClient does
// for BigQuery.
func lazyLineage() func(ctx context.Context) (*lineage.Client, error) {
	var mu sync.Mutex
	var client *lineage.Client
	return func(ctx context.Context) (*lineage.Client, error) {
		mu.Lock()
		defer mu.Unlock()
		if client == nil {
			c, err := lineage.NewClient(ctx)
			if err != nil {
				return nil, err
			}
			client = c
		}
		return client, nil
	}
}

// lazyQueryExec wraps a lazy warehouse.Warehouse constructor as a
// lineage.QueryExecutor so BigQuery isn't opened until a breaking table
// actually runs query-history discovery.
type lazyQueryExec struct {
	open           func(context.Context) (warehouse.Warehouse, error)
	defaultProject string
}

func (l lazyQueryExec) StartQuery(ctx context.Context, o warehouse.QueryOptions) (warehouse.JobRef, error) {
	w, err := l.open(ctx)
	if err != nil {
		return warehouse.JobRef{}, err
	}
	return w.StartQuery(ctx, o)
}

func (l lazyQueryExec) QueryJob(ctx context.Context, ref warehouse.JobRef) (*warehouse.QueryStatus, error) {
	w, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return w.QueryJob(ctx, ref)
}

func (l lazyQueryExec) Rows(ctx context.Context, ref warehouse.JobRef, token string, size int) (*warehouse.Page, error) {
	w, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	return w.Rows(ctx, ref, token, size)
}

func (l lazyQueryExec) CancelQuery(ctx context.Context, ref warehouse.JobRef) error {
	w, err := l.open(ctx)
	if err != nil {
		return err
	}
	return w.CancelQuery(ctx, ref)
}

func (l lazyQueryExec) DefaultProject() string {
	return billingProject(context.Background(), l.open, l.defaultProject)
}

func configureViewDefinitions(src *lineage.Source, bq func(context.Context) (warehouse.Warehouse, error), defaultProject string, cache *lineage.ViewReadersCache) {
	if bq == nil {
		return
	}
	src.WithViewDefinitions(lazyQueryExec{open: bq, defaultProject: defaultProject}, lineage.ViewReadersConfig{}, cache)
}

func configureJobHistory(src *lineage.Source, bq func(context.Context) (warehouse.Warehouse, error), defaultProject string, req engine.ImpactRequest, cache *lineage.JobHistoryCache) {
	projects := config.ParseLineageProjects(req.QueryHistoryProjects)
	if len(projects) == 0 || bq == nil {
		return
	}
	days, enabled := config.ParseQueryHistoryDays(req.QueryHistoryDays)
	if !enabled {
		return
	}
	src.WithJobHistory(lazyQueryExec{open: bq, defaultProject: defaultProject}, lineage.JobHistoryConfig{
		Projects:       projects,
		Days:           days,
		MaxBytesBilled: config.ParseQueryHistoryMaxBytes(req.QueryHistoryMaxGB),
	}, cache)
}

// errNoEngine is what an impact check reports before the engine is made.
var errNoEngine = errors.New("the engine is not running")
