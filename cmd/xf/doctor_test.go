package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/backend"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/check"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func findDoctorCheck(t *testing.T, r *doctorReport, name string) doctorCheck {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check named %q in:\n%s", name, r.Text())
	return doctorCheck{}
}

// fakeProbes are a Dataform project's whose every probe passes, changed by
// edit.
func fakeProbes(edit func(p *check.Probes)) func(context.Context, string, config.Loaded) check.Probes {
	return func(context.Context, string, config.Loaded) check.Probes {
		p := check.Probes{
			AsYou: true, Bin: "/usr/local/bin/dataform", CoreNeeded: true, CoreVersion: "3.1.5", Base: "origin/main",
			Git:            func(...string) (string, error) { return "1125280aaaa", nil },
			Prod:           check.Prod{Key: config.KeyProdCompilerOptions, Set: true, Value: "--default-database=acme-prod", Source: ".xf/config.json"},
			DefaultProject: "acme-dev", ProdProject: "acme-prod", Location: "EU",
			DryRun:  func(context.Context, string, string) error { return nil },
			Lineage: func(context.Context, string, string) error { return nil },
		}
		if edit != nil {
			edit(&p)
		}
		return p
	}
}

func TestDoctorMissingDataformAndGcloud(t *testing.T) {
	env := doctorEnv{
		lookPath: func(name string) (string, error) {
			if name == "git" {
				return "/usr/bin/git", nil
			}
			return "", exec.ErrNotFound
		},
		dfVersion: func(context.Context, string) (string, error) { return "", errors.New("not found") },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{Error: "no Application Default Credentials"}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI {
			return gcpauth.CLI{Error: "gcloud not found on PATH", NotFound: true}
		},
		stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		probes: fakeProbes(func(p *check.Probes) {
			p.Bin, p.BinErr, p.NpmMissing, p.CoreVersion = "", dataform.ErrNotOnPath, true, ""
			p.DryRun = func(context.Context, string, string) error { t.Error("dry ran without credentials"); return nil }
		}),
	}

	r := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{}, false, env)
	if !r.hasFailures() {
		t.Fatalf("expected failures:\n%s", r.Text())
	}

	node := findDoctorCheck(t, r, "Node.js / npm")
	if node.Status != check.Fail || !strings.Contains(node.Fix, "Node.js") {
		t.Errorf("Node.js check = %+v", node)
	}
	df := findDoctorCheck(t, r, "Dataform CLI")
	if df.Status != check.Fail || df.Detail != "not found on PATH" || !strings.Contains(df.Fix, dataform.InstallCommand) {
		t.Errorf("Dataform CLI check = %+v", df)
	}
	core := findDoctorCheck(t, r, "@dataform/core")
	if core.Status != check.Fail || !strings.Contains(core.Fix, "dataform install") {
		t.Errorf("@dataform/core check = %+v", core)
	}
	creds := findDoctorCheck(t, r, "Run credentials")
	if creds.Status != check.Warn || !strings.Contains(creds.Fix, "dataform init-creds") {
		t.Errorf("Run credentials check = %+v", creds)
	}
	gc := findDoctorCheck(t, r, "gcloud CLI")
	if gc.Status != check.Fail || !strings.Contains(gc.Fix, "Google Cloud CLI") {
		t.Errorf("gcloud CLI check = %+v", gc)
	}
	auth := findDoctorCheck(t, r, "Google")
	if auth.Status != check.Fail || !strings.Contains(auth.Fix, "Google Cloud CLI") || !strings.Contains(auth.Fix, gcpauth.LoginCommand) {
		t.Errorf("Google check = %+v", auth)
	}
	bq := findDoctorCheck(t, r, "BigQuery")
	if bq.Status != check.Skip {
		t.Errorf("BigQuery check = %+v, want skip", bq)
	}

	// Verify JSON output round-trips cleanly.
	var buf bytes.Buffer
	if err := writeDoctorReport(&buf, r, true); err != nil {
		t.Fatal(err)
	}
	var decoded doctorReport
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, buf.String())
	}
	if decoded.Project != "/work/proj" || decoded.Backend != backend.Dataform || len(decoded.Checks) != len(r.Checks) {
		t.Errorf("decoded = %+v", decoded)
	}
}

func TestDoctorMisconfiguredDataformBin(t *testing.T) {
	env := doctorEnv{
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{Type: "authorized_user", Account: "dev@example.com"}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI { return gcpauth.CLI{Account: "dev@example.com"} },
		stat:   func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		probes: fakeProbes(func(p *check.Probes) {
			p.Bin, p.BinErr = "", errors.New(`could not find a dataform binary at "/bad/path/dataform" (from .xf/config.json)`)
		}),
	}

	r := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{}, false, env)
	for _, c := range r.Checks {
		if c.Name == "Node.js / npm" {
			t.Fatalf("should not report Node.js/npm missing when dataformBin is misconfigured:\n%s", r.Text())
		}
	}
	df := findDoctorCheck(t, r, "Dataform CLI")
	if df.Status != check.Fail || !strings.Contains(df.Detail, "/bad/path/dataform") || !strings.Contains(df.Fix, "dataformBin") {
		t.Errorf("Dataform CLI = %+v", df)
	}
}

func TestDoctorHealthyDataformProject(t *testing.T) {
	dir := t.TempDir()
	credsFile := dir + "/.df-credentials.json"
	if err := os.WriteFile(credsFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := doctorEnv{
		lookPath:  func(name string) (string, error) { return "/usr/local/bin/" + name, nil },
		dfVersion: func(context.Context, string) (string, error) { return "3.1.5", nil },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{Type: "authorized_user", Account: "dev@example.com", QuotaProject: "my-proj"}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI {
			return gcpauth.CLI{Account: "dev@example.com", Project: "my-proj"}
		},
		stat:   os.Stat,
		probes: fakeProbes(nil),
	}

	r := runDoctorChecks(context.Background(), dir, backend.Dataform, config.Loaded{}, false, env)
	if r.hasFailures() {
		t.Fatalf("unexpected failures:\n%s", r.Text())
	}
	if !strings.Contains(r.Text(), "all checks passed.") {
		t.Errorf("text =\n%s", r.Text())
	}
	bq := findDoctorCheck(t, r, "BigQuery")
	if bq.Status != check.Pass || !strings.Contains(bq.Detail, "jobs in acme-dev") {
		t.Errorf("BigQuery = %+v", bq)
	}
}

func TestDoctorADCWorksWithoutGcloud(t *testing.T) {
	env := doctorEnv{
		lookPath: func(name string) (string, error) {
			if name == "gcloud" {
				return "", exec.ErrNotFound
			}
			return "/usr/bin/" + name, nil
		},
		dfVersion: func(context.Context, string) (string, error) { return "3.1.5", nil },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{Type: "service_account", Account: "ci@proj.iam.gserviceaccount.com"}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI {
			return gcpauth.CLI{Error: "gcloud not found on PATH", NotFound: true}
		},
		stat:   func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		probes: fakeProbes(nil),
	}

	r := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{Settings: config.Settings{RunMode: "api"}}, false, env)
	if r.hasFailures() {
		t.Fatalf("gcloud missing while ADC works shouldn't fail doctor:\n%s", r.Text())
	}
	if !strings.Contains(r.Text(), "ready, with 1 warning.") {
		t.Errorf("text =\n%s", r.Text())
	}
	gc := findDoctorCheck(t, r, "gcloud CLI")
	if gc.Status != check.Warn {
		t.Errorf("gcloud CLI = %+v, want warn", gc)
	}
}

func TestDoctorBrokenGcloudAndBadServiceAccountKey(t *testing.T) {
	env := doctorEnv{
		lookPath:  func(name string) (string, error) { return "/usr/bin/" + name, nil },
		dfVersion: func(context.Context, string) (string, error) { return "3.1.5", nil },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{
				Type:       "service_account",
				Account:    "sa@proj.iam.gserviceaccount.com",
				SourceFrom: "$GOOGLE_APPLICATION_CREDENTIALS",
				Error:      "private key parse failed",
			}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI { return gcpauth.CLI{Error: "gcloud timed out"} },
		stat:   func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		probes: fakeProbes(nil),
	}

	r := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{Settings: config.Settings{RunMode: "api"}}, false, env)
	gc := findDoctorCheck(t, r, "gcloud CLI")
	if gc.Status != check.Warn || gc.Detail != "gcloud timed out" {
		t.Errorf("broken gcloud = %+v, want Warn with error detail", gc)
	}
	g := findDoctorCheck(t, r, "Google")
	if g.Status != check.Fail || !strings.Contains(g.Fix, "$GOOGLE_APPLICATION_CREDENTIALS") || strings.Contains(g.Fix, "gcloud") {
		t.Errorf("bad service account key = %+v, want file fix not gcloud", g)
	}
}

func TestDoctorDbtAndNoNetwork(t *testing.T) {
	var adcOffline, gcloudOffline bool
	env := doctorEnv{
		lookPath:   func(name string) (string, error) { return "/usr/bin/" + name, nil },
		dbtVersion: func(context.Context, string) (string, error) { return "dbt-core 1.9.1", nil },
		adc: func(_ context.Context, offline bool) gcpauth.ADC {
			adcOffline = offline
			return gcpauth.ADC{Type: "authorized_user", Account: "dev@example.com"}
		},
		gcloud: func(_ context.Context, offline bool) gcpauth.CLI {
			gcloudOffline = offline
			return gcpauth.CLI{Account: "dev@example.com"}
		},
		dbt:           func(config.Loaded, string) (string, error) { return "/usr/bin/dbt", nil },
		warehouseKind: func(string, config.Loaded) string { return project.Databricks },
		warehouse: func(context.Context, string, config.Loaded) *check.Line {
			t.Error("warehouse probe should not run with --no-network")
			return nil
		},
	}

	// Databricks dbt with --no-network skips warehouse and names it "Databricks".
	r := runDoctorChecks(context.Background(), "/work/dbt", backend.DBT, config.Loaded{}, true, env)
	if r.hasFailures() {
		t.Fatalf("unexpected failures:\n%s", r.Text())
	}
	d := findDoctorCheck(t, r, "dbt")
	if d.Status != check.Pass || !strings.Contains(d.Detail, "dbt-core 1.9.1") {
		t.Errorf("dbt = %+v", d)
	}
	dbx := findDoctorCheck(t, r, "Databricks")
	if dbx.Status != check.Skip || !strings.Contains(dbx.Detail, "--no-network") {
		t.Errorf("Databricks = %+v", dbx)
	}

	// BigQuery dbt with --no-network passes offline=true to ADC and gcloud.
	env.warehouseKind = func(string, config.Loaded) string { return project.BigQuery }
	r = runDoctorChecks(context.Background(), "/work/dbt", backend.DBT, config.Loaded{}, true, env)
	if !adcOffline || !gcloudOffline {
		t.Errorf("offline flags: adc=%v gcloud=%v, want both true", adcOffline, gcloudOffline)
	}
	g := findDoctorCheck(t, r, "Google")
	if g.Status != check.Pass || !strings.Contains(g.Detail, "--no-network") {
		t.Errorf("Google = %+v", g)
	}
}

func TestDoctorOutsideProject(t *testing.T) {
	env := doctorEnv{
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		adc: func(context.Context, bool) gcpauth.ADC {
			return gcpauth.ADC{Error: "no Application Default Credentials"}
		},
		gcloud: func(context.Context, bool) gcpauth.CLI {
			return gcpauth.CLI{Error: "gcloud not found on PATH", NotFound: true}
		},
		dataform: func(config.Loaded) (string, error) { return "", dataform.ErrNotOnPath },
		dbt:      func(config.Loaded, string) (string, error) { return "", errors.New("not found") },
	}

	r := runDoctorChecks(context.Background(), "", "", config.Loaded{}, false, env)
	if !r.hasFailures() {
		t.Fatalf("expected failures without Google auth:\n%s", r.Text())
	}
	proj := findDoctorCheck(t, r, "Project")
	if proj.Status != check.Skip {
		t.Errorf("Project = %+v, want skip", proj)
	}
	df := findDoctorCheck(t, r, "Dataform CLI")
	if df.Status != check.Warn || !strings.Contains(df.Fix, "Node.js") {
		t.Errorf("Dataform CLI = %+v, want warn with Node.js prerequisite", df)
	}
	dbtCheck := findDoctorCheck(t, r, "dbt")
	if dbtCheck.Status != check.Warn {
		t.Errorf("dbt = %+v, want warn", dbtCheck)
	}
}

func TestDoctorBigQueryFailuresAndReauth(t *testing.T) {
	baseEnv := func(dryErr error) doctorEnv {
		return doctorEnv{
			lookPath:  func(name string) (string, error) { return "/usr/bin/" + name, nil },
			dfVersion: func(context.Context, string) (string, error) { return "3.1.5", nil },
			adc: func(context.Context, bool) gcpauth.ADC {
				return gcpauth.ADC{Type: "authorized_user", Account: "dev@example.com"}
			},
			gcloud: func(context.Context, bool) gcpauth.CLI {
				return gcpauth.CLI{Account: "dev@example.com", Reauth: true, SignInError: "reauth required"}
			},
			stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			probes: fakeProbes(func(p *check.Probes) {
				p.DryRun = func(context.Context, string, string) error { return dryErr }
			}),
		}
	}

	r := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{Settings: config.Settings{RunMode: "api"}}, false,
		baseEnv(&warehouse.APIError{Status: 403, Message: "Access Denied: bigquery.jobs.create"}))
	if !r.hasFailures() {
		t.Fatalf("expected BigQuery failure:\n%s", r.Text())
	}
	gc := findDoctorCheck(t, r, "gcloud CLI")
	if gc.Status != check.Warn || gc.Fix != gcpauth.CLILoginHint {
		t.Errorf("gcloud CLI reauth = %+v", gc)
	}
	bq := findDoctorCheck(t, r, "BigQuery")
	if bq.Status != check.Fail || !strings.Contains(bq.Fix, "roles/bigquery.jobUser") {
		t.Errorf("BigQuery 403 = %+v", bq)
	}

	r2 := runDoctorChecks(context.Background(), "/work/proj", backend.Dataform, config.Loaded{Settings: config.Settings{RunMode: "api"}}, false,
		baseEnv(warehouse.ErrAuth))
	bq2 := findDoctorCheck(t, r2, "BigQuery")
	if bq2.Status != check.Fail || !strings.Contains(bq2.Fix, gcpauth.LoginHint) {
		t.Errorf("BigQuery ErrAuth = %+v", bq2)
	}
}

func TestRunDoctorExitCodes(t *testing.T) {
	if code := runDoctor([]string{"--help"}); code != doctorOK {
		t.Errorf("--help exit = %d, want %d", code, doctorOK)
	}
	if code := runDoctor([]string{"--no-such-flag"}); code != doctorUsage {
		t.Errorf("bad flag exit = %d, want %d", code, doctorUsage)
	}
	if code := runDoctor([]string{"extra-arg"}); code != doctorUsage {
		t.Errorf("extra arg exit = %d, want %d", code, doctorUsage)
	}
	if code := runDoctor([]string{"--dir", t.TempDir()}); code != doctorUsage {
		t.Errorf("non-project --dir exit = %d, want %d", code, doctorUsage)
	}
}

// Doctor never calls ready a project that xf check's preflight stops on, and
// says what it says: the prod project and Data Lineage too.
func TestDoctorAgreesWithCheck(t *testing.T) {
	refuse := errors.New("exit status 1")
	for _, c := range []struct {
		name   string
		edit   func(p *check.Probes)
		adc    gcpauth.ADC
		line   string
		status check.Status
	}{
		{name: "all is well", line: "Base branch", status: check.Pass},
		{name: "no CLI", edit: func(p *check.Probes) { p.Bin, p.BinErr = "", dataform.ErrNotOnPath }, line: "Dataform CLI", status: check.Fail},
		{name: "no core", edit: func(p *check.Probes) { p.CoreVersion = "" }, line: "@dataform/core", status: check.Fail},
		{name: "no base branch", edit: func(p *check.Probes) { p.Git = func(...string) (string, error) { return "", refuse } }, line: "Base branch", status: check.Fail},
		{name: "not signed in", adc: gcpauth.ADC{Error: "no Application Default Credentials"}, line: "Google", status: check.Fail},
		{name: "no jobs in prod", edit: func(p *check.Probes) {
			p.DryRun = func(_ context.Context, project, _ string) error {
				if project == "acme-prod" {
					return refuse
				}
				return nil
			}
		}, line: "BigQuery", status: check.Fail},
		{name: "no lineage", edit: func(p *check.Probes) {
			p.Lineage = func(context.Context, string, string) error { return refuse }
		}, line: "Data Lineage", status: check.Warn},
		{name: "no prod project", edit: func(p *check.Probes) { p.Prod.Set = false }, line: "Prod project", status: check.Warn},
	} {
		adc := c.adc
		if adc.Error == "" {
			adc = gcpauth.ADC{Type: "authorized_user", Account: "dev@example.com"}
		}
		env := doctorEnv{
			lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
			adc:      func(context.Context, bool) gcpauth.ADC { return adc },
			gcloud:   func(context.Context, bool) gcpauth.CLI { return gcpauth.CLI{Account: "dev@example.com"} },
			stat:     func(string) (os.FileInfo, error) { return nil, nil },
			probes:   fakeProbes(c.edit),
		}
		r := runDoctorChecks(context.Background(), "proj", backend.Dataform, config.Loaded{}, false, env)
		p := env.probes(context.Background(), "proj", config.Loaded{})
		p.ADC = func(context.Context) gcpauth.ADC { return adc }
		if stops := check.Run(context.Background(), p).Stops(); stops != r.hasFailures() {
			t.Errorf("%s: xf check stops: %v, xf doctor fails: %v\n%s", c.name, stops, r.hasFailures(), r.Text())
		}
		found := false
		for _, l := range r.Checks {
			found = found || l.Name == c.line && l.Status == c.status
		}
		if !found {
			t.Errorf("%s: no %s line that is %s:\n%s", c.name, c.line, c.status, r.Text())
		}
	}
}

func TestDoctorNoNetworkIsNotReady(t *testing.T) {
	env := doctorEnv{
		lookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
		adc:      func(context.Context, bool) gcpauth.ADC { return gcpauth.ADC{Type: "authorized_user"} },
		gcloud:   func(context.Context, bool) gcpauth.CLI { return gcpauth.CLI{Account: "dev@example.com"} },
		stat:     func(string) (os.FileInfo, error) { return nil, nil },
		probes: fakeProbes(func(p *check.Probes) {
			p.DryRun = func(context.Context, string, string) error { t.Error("dry ran"); return nil }
		}),
	}
	r := runDoctorChecks(context.Background(), "proj", backend.Dataform, config.Loaded{}, true, env)
	if text := r.Text(); r.hasFailures() || strings.Contains(text, "ready") || !strings.Contains(text, "wasn't checked (--no-network)") {
		t.Errorf("text =\n%s", text)
	}
}
