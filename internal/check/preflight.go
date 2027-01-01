package check

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/ashish10alex/xf/internal/ansi"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// The preflight is the one set of setup checks (ADR 0041): xf check runs it
// before every check, xf doctor in a Dataform project, and xf cost and xf
// impact once their setup has stopped them.

// Status is how one preflight line came out.
type Status string

// A Fail stops xf check: only what makes a check impossible fails (ADR
// 0041). What a check survives, as ❔ in its report, is a Warn.
const (
	Pass Status = "ok"
	Warn Status = "warning"
	Fail Status = "failed"
	Skip Status = "skipped"
)

// Line is one probe's result.
type Line struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	// Fix says what to do about a Warn or a Fail.
	Fix string `json:"fix,omitempty"`
}

// Preflight is what xf check probed before compiling: one Line a probe.
type Preflight struct {
	Lines []Line `json:"lines"`
	// ImpactIn and CostIn are the projects column impact dry runs the
	// branch in and query cost dry runs in, "" when they are known only
	// after the compile.
	ImpactIn string `json:"impactDryRunsIn,omitempty"`
	CostIn   string `json:"costDryRunsIn,omitempty"`
}

// Stops says a line failed, so neither check can be made.
func (p *Preflight) Stops() bool {
	return p != nil && slices.ContainsFunc(p.Lines, func(l Line) bool { return l.Status == Fail })
}

// Reason is why the preflight stopped xf check, in a sentence.
func (p *Preflight) Reason() string {
	var failed []string
	for _, l := range p.Lines {
		if l.Status == Fail {
			what, _, _ := strings.Cut(l.Detail, ": ")
			what, _, _ = strings.Cut(what, " (")
			failed = append(failed, l.Name+" "+what)
		}
	}
	return "the preflight found what stops both checks, as its checklist says: " + strings.Join(failed, "; ")
}

var textMarks = map[Status]string{Pass: "ok  ", Warn: "warn", Fail: "FAIL", Skip: "skip"}

// Text is the checklist for the terminal, a fix under each line that
// needs one.
func (p *Preflight) Text() string { return p.FormatText(false, 0) }

// FormatText is Text, its marks coloured with color, wrapped to width
// columns when that isn't 0.
func (p *Preflight) FormatText(color bool, width int) string {
	return p.format("xf check: preflight", color, width)
}

// SetupText is the checklist for a command its setup stopped: how many
// things there are to fix, the lines, and web, the command that opens xf web
// to fix them in, "" for none (in CI).
func (p *Preflight) SetupText(color bool, width int, web string) string {
	n := 0
	for _, l := range p.Lines {
		if l.Status == Fail {
			n++
		}
	}
	title := fmt.Sprintf("Setup isn't finished: %d things to fix", n)
	if n == 1 {
		title = "Setup isn't finished: 1 thing to fix"
	}
	out := p.format(title+"\n", color, width)
	if web != "" {
		out += "\nOr fix these in your browser: " + web + "\n"
	}
	return out
}

func (p *Preflight) format(title string, color bool, width int) string {
	paint := func(s, style string) string {
		if !color || style == "" {
			return s
		}
		return "\x1b[" + style + "m" + s + "\x1b[0m"
	}
	styles := map[Status]string{Pass: "32", Warn: "33", Fail: "1;31", Skip: "2"}
	nameW := 0
	for _, l := range p.Lines {
		nameW = max(nameW, len(l.Name))
	}
	indent := strings.Repeat(" ", 2+4+2+nameW+2)
	if width > 0 {
		width = max(min(width, ansi.ProseWidth), len(indent)+30)
	}
	var b strings.Builder
	b.WriteString(paint(title, "1") + "\n")
	for _, l := range p.Lines {
		fmt.Fprintf(&b, "  %s  %-*s  %s\n", paint(textMarks[l.Status], styles[l.Status]), nameW, l.Name, ansi.Wrap(l.Detail, width, len(indent), indent))
		if l.Fix != "" && (l.Status == Warn || l.Status == Fail) {
			b.WriteString(indent + "→ " + ansi.Wrap(l.Fix, width, len(indent)+2, indent+"  ") + "\n")
		}
	}
	return b.String()
}

var mdMarks = map[Status]string{Pass: "✅", Warn: "⚠️", Fail: "❌", Skip: "➖"}

// Markdown is the checklist as a table, for the comment and --output.
func (p *Preflight) Markdown() string {
	lines := []string{"| | Preflight | |", "|---|---|---|"}
	for _, l := range p.Lines {
		detail := cell(l.Detail)
		if l.Fix != "" && (l.Status == Warn || l.Status == Fail) {
			detail += "<br>→ " + cell(l.Fix)
		}
		lines = append(lines, "| "+mdMarks[l.Status]+" | "+cell(l.Name)+" | "+detail+" |")
	}
	return strings.Join(lines, "\n")
}

func cell(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ") }

// Prod is the setting that picks prod's tables: prodCompilerOptions, or
// dbtProdTarget.
type Prod struct {
	Key string
	// Set says it is set, Value to what, Source where: a file as xf shows
	// it, or a flag.
	Set           bool
	Value, Source string
	// Untracked says Source is a file git doesn't track, so CI won't see it,
	// and Personal that it is the user's own config, outside the project.
	Untracked, Personal bool
}

// Probes are what Run asks, filled in by the command that runs it.
type Probes struct {
	// Dbt says the project is dbt's: its projects come from the profile,
	// so access isn't probed.
	Dbt bool
	// Bin is the Dataform CLI or dbt; BinErr why it wasn't found.
	Bin    string
	BinErr error
	// Version, when set, is asked the version of Bin. xf check leaves it
	// out: starting the CLI takes a second.
	Version func(ctx context.Context, bin string) (string, error)
	// NpmMissing is true when npm is not on PATH (so `npm i -g @dataform/cli`
	// needs Node.js first).
	NpmMissing bool
	// GcloudMissing is true when gcloud is not on PATH (so local ADC login
	// needs the Google Cloud CLI installed first).
	GcloudMissing bool
	// Core is @dataform/core: CoreNeeded says package.json lists it,
	// CoreVersion the version node_modules has, "" for none.
	CoreNeeded  bool
	CoreVersion string
	// Base is the branch compared with, "origin/main". Git runs git in the
	// project.
	Base string
	Git  func(args ...string) (string, error)
	// LocalBase takes the local branch where Base isn't there, as xf cost
	// and xf impact do.
	LocalBase bool
	Prod      Prod
	// DefaultProject is the project the default compile dry runs in, and
	// ProdProject the prod compile's; "" with a reason in DefaultUnknown or
	// ProdUnknown when only the compile says. Location is the default
	// location, "EU".
	DefaultProject, DefaultUnknown string
	ProdProject, ProdUnknown       string
	Location                       string
	ADC                            func(ctx context.Context) gcpauth.ADC
	// DryRun dry runs SELECT 1 in a project, which needs bigquery.jobs.create
	// there; Lineage searches Data Lineage in projects/<project>/locations/<location>.
	DryRun  func(ctx context.Context, project, location string) error
	Lineage func(ctx context.Context, project, location string) error
	// QueryHistoryProjects lists BigQuery projects to probe INFORMATION_SCHEMA.JOBS
	// access via a free dry run when configured ("auto", "org", or project IDs).
	QueryHistoryProjects []string
	// QueryHistoryExtra lists extra lineageProjects that "auto" also scans.
	QueryHistoryExtra []string
	// QueryHistoryProbe dry-runs a 0-row SELECT against INFORMATION_SCHEMA.JOBS
	// in billingProject/viewProject/location (orgView=true for JOBS_BY_ORGANIZATION).
	QueryHistoryProbe func(ctx context.Context, billingProject, viewProject, location string, orgView bool) error
	// Databricks, set for a dbt project that builds in Databricks (ADR
	// 0042), probes its workspace and SQL warehouse in place of Google and
	// BigQuery, starting nothing: its line says which warehouse the checks
	// will use and how it stands, warns when there is none (query cost
	// needs none), and fails without credentials.
	Databricks func(ctx context.Context) Line
	// Warehouse, set for any other non-BigQuery warehouse (such as Snowflake,
	// ADR 0044), probes its account and virtual warehouse in place of Google
	// and BigQuery, starting nothing.
	Warehouse func(ctx context.Context) Line
	// NoAccess leaves the access probes out (xf check init, which runs as
	// you); NoNetwork lists them as skipped (xf doctor --no-network).
	NoAccess, NoNetwork bool
	// AsYou says the probes run outside CI, as you: the fixes are then for
	// your computer, else for the CI job.
	AsYou bool
	// Comment says --comment is set: PR and PRErr are FindPR's, and
	// Comments the PR's, to probe the token with.
	Comment  bool
	PR       *PR
	PRErr    error
	Comments *forge.Comments
	Now      func() time.Time
}

// expiresSoon is how close to its expiry a token is warned about.
const expiresSoon = 14 * 24 * time.Hour

// Run probes what the checks need, in seconds, without a compile.
func Run(ctx context.Context, p Probes) *Preflight {
	out := &Preflight{}
	add := func(l Line) { out.Lines = append(out.Lines, l) }
	tools(ctx, p, add)
	gitLines(p, add)
	prodLine(p, add)

	if probe := p.Warehouse; probe != nil || p.Databricks != nil {
		if probe == nil {
			probe = p.Databricks
		}
		if !p.NoAccess {
			add(probe(ctx))
		}
		if p.Comment {
			tokenLines(ctx, p, add)
		}
		return out
	}

	signedIn := false
	if p.ADC != nil {
		a := p.ADC(ctx)
		who := gcpauth.TypeText(a.Type)
		if a.Account != "" {
			who += ", as " + a.Account
		}
		if a.SourceFrom != "" {
			who += " (from " + a.SourceFrom + ")"
		}
		switch {
		case a.Error != "" && a.Type == "":
			add(Line{Name: "Google", Status: Fail, Detail: "not signed in: " + a.Error, Fix: googleFix(p)})
		case a.Error != "":
			fix := googleFix(p)
			if p.AsYou && !a.IsUserCredential() { // signing in with gcloud doesn't mend a key file
				fix = "check " + cmp.Or(a.SourceFrom, a.Source, "your credentials file")
			}
			add(Line{Name: "Google", Status: Fail, Detail: who + ": " + a.Error, Fix: fix})
		default:
			signedIn = true
			add(Line{Name: "Google", Status: Pass, Detail: who})
		}
	}

	if !p.Dbt {
		out.ImpactIn = p.DefaultProject
		out.CostIn = p.DefaultProject
		if p.Prod.Set && p.Prod.Value != "" {
			out.CostIn = p.ProdProject
		}
	}
	switch {
	case p.NoAccess:
	case p.Dbt:
		add(Line{Name: "BigQuery", Status: Skip, Detail: "dbt: the projects come from the profile, known after the compile"})
	case p.NoNetwork:
		add(Line{Name: "BigQuery", Status: Skip, Detail: "skipped (--no-network)"})
		add(Line{Name: "Data Lineage", Status: Skip, Detail: "skipped (--no-network)"})
	case !signedIn:
		add(Line{Name: "BigQuery", Status: Skip, Detail: "not probed without Google credentials"})
	default:
		access(ctx, p, out, add)
	}
	if p.Comment {
		tokenLines(ctx, p, add)
	}
	return out
}

func googleFix(p Probes) string {
	if p.AsYou {
		return gcpauth.AuthHintFor(!p.GcloudMissing)
	}
	return "export " + gcpauth.EnvFile + " before xf runs: a service account key, or a workload identity federation config"
}

func tools(ctx context.Context, p Probes, add func(Line)) {
	name := "Dataform CLI"
	if p.Dbt {
		name = "dbt"
	}
	switch {
	case p.BinErr != nil:
		detail, fix := p.BinErr.Error(), dataform.InstallCommand+", or set dataformBin"
		if errors.Is(p.BinErr, dataform.ErrNotOnPath) {
			detail = "not found on PATH"
		} else if p.AsYou && !p.NpmMissing { // a path that was set, and is wrong
			fix = "correct dataformBin, --dataform-bin or $" + dataform.BinEnv
		}
		if p.NpmMissing {
			fix = dataform.NodeInstallHint() + ", then " + dataform.InstallCommand + ", or set dataformBin"
		}
		if p.Dbt {
			fix = "install dbt and its adapter, or set dbtBin"
		}
		add(Line{Name: name, Status: Fail, Detail: detail, Fix: fix})
	case p.Bin != "":
		detail := p.Bin
		if p.Version != nil {
			if v, err := p.Version(ctx, p.Bin); err == nil && v != "" {
				detail += " (" + v + ")"
			}
		}
		add(Line{Name: name, Status: Pass, Detail: detail})
	}
	if p.Dbt || !p.CoreNeeded {
		return
	}
	if p.CoreVersion == "" {
		fix := "run npm ci before xf runs (XF_NPM_CI / npm-ci does, unless it is false)"
		if p.AsYou {
			fix = "run `dataform install` in the project (or `npm ci`)"
		}
		add(Line{Name: "@dataform/core", Status: Fail, Detail: "package.json lists it, and node_modules doesn't have it, so nothing compiles", Fix: fix})
		return
	}
	add(Line{Name: "@dataform/core", Status: Pass, Detail: p.CoreVersion + " in node_modules"})
}

// baseName is the line of the branch compared with.
const baseName = "Base branch"

func gitLines(p Probes, add func(Line)) {
	if p.Git == nil {
		return
	}
	has := func(ref string) bool {
		_, err := p.Git("rev-parse", "--verify", "--quiet", ref+"^{commit}")
		return err == nil
	}
	base, branch, note := p.Base, strings.TrimPrefix(p.Base, "origin/"), ""
	if !has(base) {
		if !p.LocalBase || !has(branch) {
			add(noBase(p, branch))
			return
		}
		base, note = branch, "; there is no "+p.Base+" here"
	}
	mb, err := p.Git("merge-base", "HEAD", base)
	if mb = strings.TrimSpace(mb); err != nil || mb == "" {
		fix := "fetch more history of the branch and " + base
		if shallow, _ := p.Git("rev-parse", "--is-shallow-repository"); strings.TrimSpace(shallow) == "true" {
			fix = "the clone is shallow: fetch the whole history: fetch-depth: 0 on actions/checkout, GIT_DEPTH: \"0\" on GitLab"
			if p.AsYou {
				fix = "the clone is shallow: git fetch --unshallow origin"
			}
		}
		add(Line{Name: baseName, Status: Fail, Detail: "HEAD and " + base + " have no common commit here", Fix: fix})
		return
	}
	add(Line{Name: baseName, Status: Pass, Detail: base + " (merge-base " + short(mb) + note + ")"})
}

// noBase says why there is no base to compare with: no git, no repository,
// or a branch that was never fetched.
func noBase(p Probes, branch string) Line {
	l := Line{Name: baseName, Status: Fail}
	if _, err := p.Git("rev-parse", "--is-inside-work-tree"); err != nil {
		exit, _ := errors.AsType[*exec.ExitError](err)
		switch {
		case errors.Is(err, exec.ErrNotFound):
			l.Detail, l.Fix = "git isn't on PATH", "install Git (https://git-scm.com/downloads)"
			return l
		case exit != nil && strings.Contains(string(exit.Stderr), "not a git repository"):
			l.Detail, l.Fix = "the project isn't in a Git repository", "run xf in a Git clone of the project: it compares your branch with "+p.Base
			return l
		case exit != nil && len(exit.Stderr) > 0: // such as a folder another user owns
			said, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
			l.Detail, l.Fix = "git refused: "+said, "run `git status` in the project: git says what to do"
			return l
		}
	}
	l.Detail = "no " + p.Base + ": xf never fetches"
	if p.AsYou {
		l.Fix = "git fetch origin " + branch + "; if your default branch isn't " + branch + ", set defaultBranch"
		if _, err := p.Git("remote", "get-url", "origin"); err != nil {
			l.Detail = "no " + p.Base + ": the repository has no origin remote"
			l.Fix = "git remote add origin <url>, then git fetch origin " + branch
		}
		return l
	}
	l.Fix = "git fetch origin " + branch + " before xf runs, or set defaultBranch (--default-branch) if the default branch isn't " + branch
	return l
}

func prodLine(p Probes, add func(Line)) {
	pr := p.Prod
	if pr.Key == "" {
		return
	}
	// A Dataform project's setting is compile flags: the line says what they
	// are for, and its detail their name.
	name, value := pr.Key, quoteValue(pr.Value)
	if !p.Dbt {
		name, value = "Prod project", pr.Key+" "+quoteValue(pr.Value)
	}
	switch {
	case !pr.Set:
		fix := "set " + pr.Key + " in a committed .xf/config.json, or pass --prod-compiler-options in XF_ARGS; \"\" says the default targets are prod"
		if p.AsYou {
			fix = "run `xf init`, which finds or asks for it, or set " + pr.Key + " in .xf/config.json, such as \"--default-database=my-prod-project\"; \"\" says the default targets are prod"
		}
		if p.Dbt {
			fix = "set dbtProdTarget in a committed .xf/config.json, or pass --dbt-prod-target in XF_ARGS"
		}
		add(Line{Name: name, Status: Warn, Detail: "not set: the checks compare with the default targets, which may be dev tables", Fix: fix})
	case pr.Personal:
		add(Line{Name: name, Status: Warn, Detail: value + " from " + pr.Source + ", your own config, so CI won't see it",
			Fix: "set it in a committed .xf/config.json, or pass it in the job's XF_ARGS"})
	case pr.Untracked:
		add(Line{Name: name, Status: Warn, Detail: value + " from " + pr.Source + ", which git doesn't track, so CI won't see it",
			Fix: "commit " + pr.Source + ", or pass it in the job's XF_ARGS"})
	case pr.Value == "":
		add(Line{Name: name, Status: Pass, Detail: `"" (the default targets are prod), from ` + pr.Source})
	default:
		add(Line{Name: name, Status: Pass, Detail: value + ", from " + pr.Source})
	}
}

func quoteValue(v string) string { return "`" + v + "`" }

func access(ctx context.Context, p Probes, out *Preflight, add func(Line)) {
	type use struct {
		project, why string
	}
	var uses []use
	if out.ImpactIn == "" {
		add(Line{Name: "BigQuery", Status: Skip, Detail: "column impact's project is known only after the compile: " + p.DefaultUnknown})
	}
	if out.CostIn == "" {
		add(Line{Name: "BigQuery", Status: Skip, Detail: "query cost's project is known only after the compile: " + p.ProdUnknown})
	}
	switch {
	case out.ImpactIn != "" && out.ImpactIn == out.CostIn:
		uses = append(uses, use{out.ImpactIn, "both checks dry run here"})
	default:
		if out.ImpactIn != "" {
			uses = append(uses, use{out.ImpactIn, "column impact dry runs the branch here"})
		}
		if out.CostIn != "" {
			uses = append(uses, use{out.CostIn, "query cost dry runs here, on prod's tables"})
		}
	}
	asYou := ""
	if p.AsYou {
		asYou = ", as you, not CI's identity"
	}
	for _, u := range uses {
		err := p.DryRun(ctx, u.project, p.Location)
		if err == nil {
			add(Line{Name: "BigQuery", Status: Pass, Detail: "jobs in " + u.project + " (" + u.why + asYou + ")"})
			continue
		}
		fix := "grant roles/bigquery.jobUser on " + u.project + " to the identity xf runs as"
		if strings.Contains(errText(err), "(needs roles/") {
			fix = "grant it to the identity xf runs as"
		}
		if p.AsYou {
			fix = "ask for roles/bigquery.jobUser on " + u.project + " for your account"
		}
		if errors.Is(err, warehouse.ErrAuth) {
			fix = googleFix(p)
		}
		add(Line{Name: "BigQuery", Status: Fail, Detail: "jobs in " + u.project + " (" + u.why + asYou + "): " + oneLine(errText(err)), Fix: fix})
	}

	lineageIn := cmp.Or(out.CostIn, out.ImpactIn)
	if lineageIn == "" || p.Lineage == nil {
		return
	}
	location := strings.ToLower(p.Location)
	if location == "" {
		add(Line{Name: "Data Lineage", Status: Skip, Detail: "no defaultLocation to search in"})
		return
	}
	if err := p.Lineage(ctx, lineageIn, location); err != nil {
		add(Line{Name: "Data Lineage", Status: Warn, Detail: lineageIn + " (" + location + asYou + "): " + oneLine(errText(err)),
			Fix: "grant roles/datalineage.viewer on " + lineageIn + ", with the Data Lineage API enabled; until then column impact marks readers ❔"})
	} else {
		add(Line{Name: "Data Lineage", Status: Pass, Detail: lineageIn + " (" + location + asYou + ")"})
	}
	queryHistoryPreflight(ctx, p, lineageIn, location, asYou, add)
}

func queryHistoryPreflight(ctx context.Context, p Probes, lineageIn, location, asYou string, add func(Line)) {
	if len(p.QueryHistoryProjects) == 0 || p.QueryHistoryProbe == nil || location == "" {
		return
	}
	type target struct {
		billing, view, label string
		orgView              bool
	}
	var targets []target
	seen := map[string]bool{}
	for _, entry := range p.QueryHistoryProjects {
		if strings.EqualFold(entry, "org") {
			targets = []target{{billing: lineageIn, label: "organization (" + location + ")", orgView: true}}
			break
		}
		if strings.EqualFold(entry, "auto") {
			for _, ep := range append([]string{lineageIn}, p.QueryHistoryExtra...) {
				if ep != "" && !seen[ep] {
					seen[ep] = true
					targets = append(targets, target{billing: ep, view: ep, label: ep + " (" + location + ")"})
				}
			}
			continue
		}
		if !seen[entry] {
			seen[entry] = true
			targets = append(targets, target{billing: entry, view: entry, label: entry + " (" + location + ")"})
		}
	}
	for _, t := range targets {
		err := p.QueryHistoryProbe(ctx, t.billing, t.view, p.Location, t.orgView)
		if err == nil {
			add(Line{Name: "Query History", Status: Pass, Detail: t.label + asYou})
			continue
		}
		role := "roles/bigquery.resourceViewer on " + t.view
		if t.orgView {
			role = "roles/bigquery.resourceViewer at the organization level"
		}
		add(Line{Name: "Query History", Status: Warn, Detail: t.label + asYou + ": " + oneLine(errText(err)),
			Fix: "grant " + role + "; until then external SELECT readers are skipped"})
	}
}

// errText is a BigQuery error's message, without the "(HTTP 403)".
func errText(err error) string {
	if e, ok := errors.AsType[*warehouse.APIError](err); ok {
		return e.Message
	}
	return err.Error()
}

func tokenLines(ctx context.Context, p Probes, add func(Line)) {
	switch {
	case errors.Is(p.PRErr, ErrNoPR):
		add(Line{Name: "token", Status: Skip, Detail: "this job isn't for a pull request or merge request, so it doesn't comment"})
		return
	case p.PRErr != nil:
		add(Line{Name: "token", Status: Warn, Detail: p.PRErr.Error(), Fix: "the checks run, then xf check exits 2"})
		return
	case p.Comments == nil:
		return
	}
	what := "pull request #" + fmt.Sprint(p.PR.Number)
	if p.PR.Repo.Kind == forge.GitLab {
		what = "merge request !" + fmt.Sprint(p.PR.Number)
	}
	var notes []string
	tok, err := p.Comments.Token(ctx)
	switch {
	case errors.Is(err, forge.ErrToken):
		add(Line{Name: "token", Status: Warn, Detail: p.PR.Repo.Host + " refused XF_FORGE_TOKEN: it may have expired or been revoked",
			Fix: "make a new project access token (api scope, Reporter role) and update the variable"})
		return
	case err == nil:
		if !slices.Contains(tok.Scopes, "api") {
			add(Line{Name: "token", Status: Warn, Detail: "its scopes are " + strings.Join(tok.Scopes, ", ") + ", without api, which posting a note needs",
				Fix: "make a new token with the api scope"})
			return
		}
		notes = append(notes, "api scope")
		if tok.ExpiresAt != "" {
			now := time.Now
			if p.Now != nil {
				now = p.Now
			}
			if t, err := time.Parse(time.DateOnly, tok.ExpiresAt); err == nil && t.Sub(now()) < expiresSoon {
				add(Line{Name: "token", Status: Warn, Detail: "it expires on " + tok.ExpiresAt + "; posting fails after that",
					Fix: "rotate it, and update the XF_FORGE_TOKEN variable"})
				return
			}
			notes = append(notes, "expires "+tok.ExpiresAt)
		}
	}
	if err := p.Comments.Read(ctx); err != nil {
		add(Line{Name: "token", Status: Warn, Detail: "couldn't read " + what + ": " + err.Error(),
			Fix: "give the token access to this project (the Reporter role or more)"})
		return
	}
	add(Line{Name: "token", Status: Pass, Detail: strings.Join(append(notes, "reads "+what), "; ")})
}
