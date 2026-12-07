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
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/backend/dbt"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const doctorTimeout = 30 * time.Second

// Exit codes of xf doctor.
const (
	doctorOK     = 0 // all required checks passed (warnings allowed)
	doctorFailed = 1 // one or more required checks failed
	doctorUsage  = 2 // bad flags/arguments, unreadable config, or invalid --dir
)

// doctorStatus mirrors check.Status so xf doctor's checklist matches
// xf check --preflight visually and in JSON.
type doctorStatus = check.Status

type doctorCheck struct {
	Name   string       `json:"name"`
	Status doctorStatus `json:"status"`
	Detail string       `json:"detail"`
	Fix    string       `json:"fix,omitempty"`
}

type doctorReport struct {
	Project string        `json:"project,omitempty"`
	Backend string        `json:"backend,omitempty"`
	Checks  []doctorCheck `json:"checks"`
}

func (r *doctorReport) hasFailures() bool {
	for _, c := range r.Checks {
		if c.Status == check.Fail {
			return true
		}
	}
	return false
}

var doctorMarks = map[doctorStatus]string{
	check.Pass: "ok  ",
	check.Warn: "warn",
	check.Fail: "FAIL",
	check.Skip: "skip",
}

func (r *doctorReport) Text() string {
	width := 0
	for _, c := range r.Checks {
		width = max(width, len(c.Name))
	}
	var b strings.Builder
	b.WriteString("xf doctor\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "  %s  %-*s  %s\n", doctorMarks[c.Status], width, c.Name, c.Detail)
		if c.Fix != "" && (c.Status == check.Warn || c.Status == check.Fail) {
			fmt.Fprintf(&b, "  %s  %-*s  → %s\n", "    ", width, "", c.Fix)
		}
	}
	var fails, warns int
	for _, c := range r.Checks {
		switch c.Status {
		case check.Fail:
			fails++
		case check.Warn:
			warns++
		}
	}
	b.WriteString("\n")
	switch {
	case fails > 0:
		fmt.Fprintf(&b, "%s found", plural(fails, "issue"))
		if warns > 0 {
			fmt.Fprintf(&b, ", %s", plural(warns, "warning"))
		}
		b.WriteString(" — fix the FAIL items above, then re-run `xf doctor`.\n")
	case warns > 0:
		fmt.Fprintf(&b, "ready, with %s.\n", plural(warns, "warning"))
	default:
		b.WriteString("all checks passed.\n")
	}
	return b.String()
}

// doctorEnv holds the external probes xf doctor runs so tests can inject fakes.
type doctorEnv struct {
	lookPath      func(string) (string, error)
	dfVersion     func(ctx context.Context, bin string) (string, error)
	dbtVersion    func(ctx context.Context, bin string) (string, error)
	adc           func(ctx context.Context, offline bool) gcpauth.ADC
	gcloud        func(ctx context.Context, offline bool) gcpauth.CLI
	dryRun        func(ctx context.Context, project, location string) error
	warehouseKind func(root string, settings config.Loaded) string
	warehouse     func(ctx context.Context, root string, settings config.Loaded) *check.Line
	stat          func(string) (os.FileInfo, error)
	dataform      func(settings config.Loaded) (string, error)
	dbt           func(settings config.Loaded, root string) (string, error)
	core          func(root string) (bool, string)
	defProj       func(root string, settings config.Loaded) (string, string)
	location      func(root string) string
}

func defaultDoctorEnv() doctorEnv {
	return doctorEnv{
		lookPath: exec.LookPath,
		dfVersion: func(ctx context.Context, bin string) (string, error) {
			return dataform.Backend{Bin: bin}.Version(ctx)
		},
		dbtVersion: func(ctx context.Context, bin string) (string, error) {
			return (&dbt.Backend{Bin: bin}).Version(ctx)
		},
		adc: func(ctx context.Context, offline bool) gcpauth.ADC {
			return gcpauth.Lookup{Offline: offline}.ADC(ctx)
		},
		gcloud: func(ctx context.Context, offline bool) gcpauth.CLI {
			return gcpauth.Lookup{Offline: offline}.Gcloud(ctx)
		},
		dryRun: func(ctx context.Context, project, location string) error {
			c, err := newWarehouse(ctx)
			if err != nil {
				return err
			}
			_, err = c.Check(ctx, project, location, "SELECT 1")
			return err
		},
		warehouseKind: func(root string, settings config.Loaded) string {
			pw := newProjectWarehouse(root, settings.DbtTarget, func() (config.Loaded, error) { return settings, nil })
			return pw.kind()
		},
		warehouse: func(ctx context.Context, root string, settings config.Loaded) *check.Line {
			pw := newProjectWarehouse(root, settings.DbtTarget, func() (config.Loaded, error) { return settings, nil })
			switch pw.kind() {
			case project.Databricks:
				l := pw.preflight(ctx)
				return &l
			case project.Snowflake:
				l := pw.snowflakePreflight(ctx)
				return &l
			default:
				return nil
			}
		},
		stat:     os.Stat,
		dataform: resolveBin,
		dbt:      resolveDbtBin,
		core:     dataformCore,
		defProj:  defaultProject,
		location: func(root string) string { return dataform.ReadWorkflowSetting(root, "defaultLocation") },
	}
}

func runDoctor(args []string) int {
	fs := flag.NewFlagSet("xf doctor", flag.ContinueOnError)
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, config.KeyDataformBin, config.KeyDbtBin, config.KeyDbtTarget, config.KeyRunMode, config.KeyDatabaseSuffix)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	noNetwork := fs.Bool("no-network", false, "skip network probes (token refresh, BigQuery dry run, warehouse API)")
	commandUsage(fs, "xf doctor [flags]", `Checks your local development environment for xf and tells you how to fix
anything missing: Node.js/npm, Dataform CLI or dbt, @dataform/core, local
Dataform credentials, Google Cloud CLI (gcloud), Application Default
Credentials, and (inside a project) a free BigQuery dry-run check.

Works both inside a Dataform or dbt project and outside any project.
Exits 0 when everything required is ready (warnings allowed), 1 when a
required check failed, or 2 on bad flags, config or --dir.`)
	help, err := parseArgs(fs, args)
	if help {
		return doctorOK
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "xf doctor:", err)
		return doctorUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "xf doctor: unexpected arguments: %v (see xf doctor --help)\n", fs.Args())
		return doctorUsage
	}

	root, name, err := pf.find()
	switch {
	case errors.Is(err, backend.ErrNoProject) && *pf.dir == "" && *pf.backend == "":
		root, name, err = "", "", nil
	case err != nil:
		fmt.Fprintln(os.Stderr, "xf doctor:", err)
		return doctorUsage
	}
	settings, err := sf.load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "xf doctor:", err)
		return doctorUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()

	report := runDoctorChecks(ctx, root, name, settings, *noNetwork, defaultDoctorEnv())
	if err := writeDoctorReport(os.Stdout, report, *asJSON); err != nil {
		fmt.Fprintln(os.Stderr, "xf doctor:", err)
		return doctorUsage
	}
	if report.hasFailures() {
		return doctorFailed
	}
	return doctorOK
}

func writeDoctorReport(w io.Writer, r *doctorReport, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(r)
	}
	_, err := io.WriteString(w, r.Text())
	return err
}

func warehouseDisplayName(kind string) string {
	switch kind {
	case project.Databricks:
		return "Databricks"
	case project.Snowflake:
		return "Snowflake"
	default:
		return kind
	}
}

func runDoctorChecks(ctx context.Context, root, name string, settings config.Loaded, noNetwork bool, env doctorEnv) *doctorReport {
	r := &doctorReport{Project: root, Backend: name, Checks: []doctorCheck{}}
	add := func(c doctorCheck) { r.Checks = append(r.Checks, c) }

	// 1. Project detection
	if root != "" {
		add(doctorCheck{Name: "Project", Status: check.Pass, Detail: name + " at " + root})
	} else {
		add(doctorCheck{Name: "Project", Status: check.Skip, Detail: "not in a Dataform or dbt project (checking global tools)"})
	}

	// Probe gcloud and ADC concurrently while we check local CLIs.
	var adc gcpauth.ADC
	var cli gcpauth.CLI
	var gcloudBin string
	var gcloudErr error
	var wg sync.WaitGroup

	// Check if this is a non-BigQuery dbt project (Databricks/Snowflake).
	var nonBQLine *check.Line
	isNonBQDbt := false
	if name == backend.DBT && root != "" {
		kind := ""
		if env.warehouseKind != nil {
			kind = env.warehouseKind(root, settings)
		}
		if kind == project.Databricks || kind == project.Snowflake {
			isNonBQDbt = true
			if noNetwork {
				l := check.Line{Name: warehouseDisplayName(kind), Status: check.Skip, Detail: "skipped (--no-network)"}
				nonBQLine = &l
			} else if env.warehouse != nil {
				nonBQLine = env.warehouse(ctx, root, settings)
			}
		} else if !noNetwork && env.warehouse != nil {
			if l := env.warehouse(ctx, root, settings); l != nil {
				isNonBQDbt = true
				nonBQLine = l
			}
		}
	}

	if !isNonBQDbt {
		gcloudBin, gcloudErr = env.lookPath("gcloud")
		wg.Go(func() {
			if env.adc != nil {
				adc = env.adc(ctx, noNetwork)
			}
		})
		wg.Go(func() {
			if env.gcloud != nil {
				cli = env.gcloud(ctx, noNetwork)
			}
		})
	}

	// 2. Tool CLIs
	switch name {
	case backend.Dataform:
		checkDataformTools(ctx, root, settings, env, add)
	case backend.DBT:
		checkDbtTools(ctx, root, settings, env, add)
	default:
		checkGlobalTools(ctx, settings, env, add)
	}

	wg.Wait()

	// 3. Warehouse / Google Cloud
	if isNonBQDbt {
		if nonBQLine != nil {
			add(doctorCheck{Name: nonBQLine.Name, Status: nonBQLine.Status, Detail: nonBQLine.Detail, Fix: nonBQLine.Fix})
		}
	} else {
		checkGoogleCloud(ctx, root, name, settings, noNetwork, env, gcloudBin, gcloudErr, adc, cli, add)
	}

	// 4. Git (informational)
	if gitPath, err := env.lookPath("git"); err != nil {
		add(doctorCheck{Name: "git", Status: check.Warn, Detail: "not found on PATH (needed for branch diffs, xf cost/impact/check)"})
	} else {
		add(doctorCheck{Name: "git", Status: check.Pass, Detail: gitPath})
	}

	return r
}

func checkDataformTools(ctx context.Context, root string, settings config.Loaded, env doctorEnv, add func(doctorCheck)) {
	bin, binErr := env.dataform(settings)
	if binErr != nil {
		if errors.Is(binErr, dataform.ErrNotOnPath) {
			if _, npmErr := env.lookPath("npm"); npmErr != nil {
				add(doctorCheck{
					Name:   "Node.js / npm",
					Status: check.Fail,
					Detail: "npm not found on PATH (required to install @dataform/cli)",
					Fix:    dataform.NodeInstallHint(),
				})
				add(doctorCheck{
					Name:   "Dataform CLI",
					Status: check.Fail,
					Detail: "not found on PATH",
					Fix:    "after installing Node.js, run `" + dataform.InstallCommand + "` (or set dataformBin)",
				})
			} else {
				add(doctorCheck{
					Name:   "Dataform CLI",
					Status: check.Fail,
					Detail: "not found on PATH",
					Fix:    "run `" + dataform.InstallCommand + "`, or set dataformBin",
				})
			}
		} else {
			add(doctorCheck{
				Name:   "Dataform CLI",
				Status: check.Fail,
				Detail: binErr.Error(),
				Fix:    "check your dataformBin setting, --dataform-bin, or $" + dataform.BinEnv,
			})
		}
	} else {
		detail := bin
		if env.dfVersion != nil {
			if v, err := env.dfVersion(ctx, bin); err == nil && v != "" {
				detail = bin + " (" + v + ")"
			}
		}
		add(doctorCheck{Name: "Dataform CLI", Status: check.Pass, Detail: detail})
	}

	if needed, ver := env.core(root); needed {
		if ver == "" {
			add(doctorCheck{
				Name:   "@dataform/core",
				Status: check.Fail,
				Detail: "package.json lists @dataform/core, but node_modules doesn't have it",
				Fix:    "run `dataform install` (or `npm ci`)",
			})
		} else {
			add(doctorCheck{Name: "@dataform/core", Status: check.Pass, Detail: ver + " in node_modules"})
		}
	}

	if settings.RunMode != "api" {
		credsPath := filepath.Join(root, ".df-credentials.json")
		if _, err := env.stat(credsPath); err == nil {
			add(doctorCheck{Name: "Run credentials", Status: check.Pass, Detail: ".df-credentials.json found"})
		} else {
			add(doctorCheck{
				Name:   "Run credentials",
				Status: check.Warn,
				Detail: "no .df-credentials.json (needed for local `dataform run`, not for compile, dry runs, or API runs)",
				Fix:    "run `dataform init-creds` in this project",
			})
		}
	}
}

func checkDbtTools(ctx context.Context, root string, settings config.Loaded, env doctorEnv, add func(doctorCheck)) {
	bin, err := env.dbt(settings, root)
	if err != nil {
		detail := err.Error()
		fix := "check your dbtBin setting, --dbt-bin, or $DBT_BIN"
		if strings.Contains(detail, `could not find "dbt" on PATH`) && !strings.Contains(detail, "(from ") {
			detail = "not found on PATH"
			fix = "install dbt and its adapter (`brew install dbt-labs/dbt/dbt` or `pip install dbt-core dbt-bigquery`), or set dbtBin"
		}
		add(doctorCheck{
			Name:   "dbt",
			Status: check.Fail,
			Detail: detail,
			Fix:    fix,
		})
		return
	}
	detail := bin
	if env.dbtVersion != nil {
		if v, err := env.dbtVersion(ctx, bin); err == nil && v != "" {
			detail = bin + " (" + v + ")"
		}
	}
	add(doctorCheck{Name: "dbt", Status: check.Pass, Detail: detail})
}

func checkGlobalTools(ctx context.Context, settings config.Loaded, env doctorEnv, add func(doctorCheck)) {
	dfBin, dfErr := env.dataform(settings)
	dbtBin, dbtErr := env.dbt(settings, "")
	_, npmErr := env.lookPath("npm")

	if dfErr == nil {
		detail := dfBin
		if env.dfVersion != nil {
			if v, err := env.dfVersion(ctx, dfBin); err == nil && v != "" {
				detail = dfBin + " (" + v + ")"
			}
		}
		add(doctorCheck{Name: "Dataform CLI", Status: check.Pass, Detail: detail})
	} else {
		status := check.Skip
		if dbtErr != nil {
			status = check.Warn
		}
		fix := "run `" + dataform.InstallCommand + "`"
		if npmErr != nil {
			fix = dataform.NodeInstallHint() + ", then run `" + dataform.InstallCommand + "`"
		}
		add(doctorCheck{
			Name:   "Dataform CLI",
			Status: status,
			Detail: "not found on PATH (needed for Dataform projects)",
			Fix:    fix,
		})
	}

	if dbtErr == nil {
		detail := dbtBin
		if env.dbtVersion != nil {
			if v, err := env.dbtVersion(ctx, dbtBin); err == nil && v != "" {
				detail = dbtBin + " (" + v + ")"
			}
		}
		add(doctorCheck{Name: "dbt", Status: check.Pass, Detail: detail})
	} else {
		status := check.Skip
		if dfErr != nil {
			status = check.Warn
		}
		add(doctorCheck{
			Name:   "dbt",
			Status: status,
			Detail: "not found on PATH (needed for dbt projects)",
			Fix:    "install dbt (`brew install dbt-labs/dbt/dbt` or `pip install dbt-core dbt-bigquery`)",
		})
	}
}

func checkGoogleCloud(
	ctx context.Context,
	root, name string,
	settings config.Loaded,
	noNetwork bool,
	env doctorEnv,
	gcloudBin string,
	gcloudErr error,
	adc gcpauth.ADC,
	cli gcpauth.CLI,
	add func(doctorCheck),
) {
	gcloudMissing := gcloudErr != nil || cli.IsNotFound()
	adcOK := adc.Error == "" && adc.Type != ""
	needsGcloud := !adcOK && adc.IsUserCredential()

	// gcloud CLI line
	switch {
	case gcloudMissing:
		status := check.Warn
		detail := "not found on PATH (xf doesn't need gcloud while Google credentials work)"
		if needsGcloud {
			status = check.Fail
			detail = "not found on PATH (needed to sign in to Google Cloud)"
		}
		add(doctorCheck{
			Name:   "gcloud CLI",
			Status: status,
			Detail: detail,
			Fix:    gcpauth.GcloudInstallHint(),
		})
	case cli.Error != "":
		add(doctorCheck{
			Name:   "gcloud CLI",
			Status: check.Warn,
			Detail: cli.Error,
		})
	case cli.Reauth:
		add(doctorCheck{
			Name:   "gcloud CLI",
			Status: check.Warn,
			Detail: cmp.Or(cli.Account, gcloudBin) + " (reauthentication required)",
			Fix:    gcpauth.CLILoginHint,
		})
	case cli.SignInError != "":
		add(doctorCheck{
			Name:   "gcloud CLI",
			Status: check.Warn,
			Detail: cmp.Or(cli.Account, gcloudBin) + ": " + cli.SignInError,
			Fix:    gcpauth.CLILoginHint,
		})
	default:
		detail := gcloudBin
		if cli.Account != "" {
			detail += " (account " + cli.Account
			if cli.Project != "" {
				detail += ", project " + cli.Project
			}
			detail += ")"
		} else {
			detail += " (no active account)"
		}
		if noNetwork && cli.Account != "" {
			detail += " [token not verified: --no-network]"
		}
		add(doctorCheck{Name: "gcloud CLI", Status: check.Pass, Detail: detail})
	}

	// Google ADC line
	if adcOK {
		who := gcpauth.TypeText(adc.Type)
		if adc.Account != "" {
			who += ", as " + adc.Account
		}
		if adc.QuotaProject != "" {
			who += " (quota project " + adc.QuotaProject + ")"
		}
		if noNetwork {
			who += " [token not verified: --no-network]"
		}
		add(doctorCheck{Name: "Google", Status: check.Pass, Detail: who})
	} else {
		detail := cmp.Or(adc.Error, "no Application Default Credentials")
		if adc.Reauth && adc.Account != "" {
			detail = adc.Account + " needs reauthentication"
		}
		var fix string
		switch {
		case !adc.IsUserCredential():
			where := cmp.Or(adc.SourceFrom, adc.Source, "your credentials file")
			fix = "check " + where
		case gcloudMissing:
			fix = "after installing gcloud, " + gcpauth.LoginHint
		default:
			fix = gcpauth.LoginHint
		}
		add(doctorCheck{
			Name:   "Google",
			Status: check.Fail,
			Detail: detail,
			Fix:    fix,
		})
	}

	// BigQuery dry-run smoke test (Dataform project with known defaultProject)
	if name != backend.Dataform || root == "" {
		return
	}
	proj, unknown := env.defProj(root, settings)
	loc := env.location(root)
	switch {
	case noNetwork:
		add(doctorCheck{Name: "BigQuery", Status: check.Skip, Detail: "skipped (--no-network)"})
	case !adcOK:
		add(doctorCheck{Name: "BigQuery", Status: check.Skip, Detail: "skipped without Google credentials"})
	case proj == "":
		add(doctorCheck{Name: "BigQuery", Status: check.Skip, Detail: "project unknown until compile (" + unknown + ")"})
	default:
		if err := env.dryRun(ctx, proj, loc); err != nil {
			fix := "grant roles/bigquery.jobUser on " + proj + " to your Google account"
			if errors.Is(err, warehouse.ErrAuth) {
				fix = gcpauth.AuthHintFor(!gcloudMissing)
			}
			msg := err.Error()
			if api, ok := errors.AsType[*warehouse.APIError](err); ok {
				msg = api.Message
			}
			add(doctorCheck{Name: "BigQuery", Status: check.Fail, Detail: "dry run in " + proj + ": " + msg, Fix: fix})
		} else {
			where := proj
			if loc != "" {
				where += " (" + loc + ")"
			}
			add(doctorCheck{Name: "BigQuery", Status: check.Pass, Detail: "dry run in " + where + " succeeded"})
		}
	}
}
