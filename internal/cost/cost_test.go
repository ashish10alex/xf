package cost

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const (
	gib = int64(1) << 30
	tib = int64(1) << 40
)

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"100GB": 100 * gib, "100 GiB": 100 * gib, "100gb": 100 * gib, "100G": 100 * gib,
		"1.5TiB": tib + tib/2, "2048": 2048, "512B": 512, "10 MB": 10 << 20, "1KB": 1024, "2PB": 2 << 50,
	} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "GB", "-1GB", "ten GB", "1 XB", "1e3GB"} {
		if _, err := ParseSize(in); err == nil {
			t.Errorf("ParseSize(%q) didn't fail", in)
		}
	}
}

// fakeBQ answers dry runs by SQL and partition lookups by table.
type fakeBQ struct {
	mu         sync.Mutex
	dryRuns    map[string]*warehouse.Check
	failures   map[string]error
	partitions map[string]*warehouse.Partition
	unread     map[string]error // tables whose partitioning can't be read
	asked      []string         // SQL dry run, in order
	lookups    map[string]int
}

func (f *fakeBQ) dryRun(_ context.Context, proj, _ string, sql string) (*warehouse.Check, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, proj+": "+sql)
	if err := f.failures[sql]; err != nil {
		return nil, err
	}
	if d := f.dryRuns[sql]; d != nil {
		return d, nil
	}
	return nil, errors.New("unexpected dry run of " + sql)
}

// sql is asked so far: Run can answer while a dry run it began ahead goes on.
func (f *fakeBQ) sql() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func (f *fakeBQ) partition(_ context.Context, t warehouse.TableRef) (*warehouse.Partition, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookups == nil {
		f.lookups = map[string]int{}
	}
	f.lookups[t.Table]++
	return f.partitions[t.Table], f.unread[t.Table]
}

func precise(bytes int64, tables ...string) *warehouse.Check {
	d := &warehouse.Check{Bytes: bytes, Accuracy: warehouse.AccuracyPrecise, StatementType: "SELECT"}
	for _, t := range tables {
		d.Tables = append(d.Tables, warehouse.TableRef{Project: "acme", Dataset: "raw", Table: t})
	}
	return d
}

func action(name string, kind project.ActionKind, query string) *project.Action {
	t := project.Target{Database: "acme", Schema: "marts", Name: name}
	return &project.Action{ID: t.ID(), Target: t, CanonicalTarget: t, Kind: kind, FileName: "definitions/" + name + ".sqlx", Query: query}
}

func graph(actions ...*project.Action) *project.Graph {
	g := project.NewGraph(actions)
	g.DefaultDatabase, g.DefaultLocation = "acme", "EU"
	return g
}

func changed(reason changes.Reason, actions ...*project.Action) *changes.Result {
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234def", HeadRef: "feat/v2", Head: changes.HeadWorktree}
	for _, a := range actions {
		res.Changed = append(res.Changed, changes.Changed{ID: a.ID, Target: a.Target, FileName: a.FileName, Type: a.Kind.String(), Reasons: []changes.Reason{reason}})
	}
	return res
}

func find(t *testing.T, r *Report, name string) Action {
	t.Helper()
	for _, a := range r.Actions {
		if a.Name == "acme.marts."+name {
			return a
		}
	}
	t.Fatalf("no action %s in %+v", name, r.Actions)
	return Action{}
}

func TestRunEstimatesEveryChangedActionAndItsMergeBase(t *testing.T) {
	stg := action("stg_pageviews", project.KindView, "select * from raw.pageviews where day = current_date()")
	fct := action("fct_order_items", project.KindIncremental, "select * from raw.orders")
	fct.IncrementalQuery = "select * from raw.orders where ts > '2026-01-01'"
	check := action("fct_order_items_unique", project.KindAssertion, "select id from marts.fct_order_items group by 1 having count(*) > 1")
	added := action("dim_new", project.KindTable, "select 1")
	script := action("load", project.KindOperation, "")
	script.Queries = []string{"create temp table t as select 1", "select * from t"}
	head := graph(stg, fct, check, added, script)

	stgBase := action("stg_pageviews", project.KindView, "select * from raw.pageviews")
	fctBase := action("fct_order_items", project.KindIncremental, "select * from raw.orders")
	fctBase.IncrementalQuery = "select * from raw.orders where ts > '2025-01-01'"
	base := graph(stgBase, fctBase, check, script)

	scriptSQL := script.DryRunQueries()[0].SQL
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			stg.Query:                precise(400 << 20),
			stgBase.Query:            precise(2 * gib),
			fct.Query:                precise(4 * tib),
			fct.IncrementalQuery:     {Bytes: 3 * gib, Accuracy: warehouse.AccuracyUpperBound, StatementType: "SELECT"},
			fctBase.IncrementalQuery: precise(5 * gib),
			check.Query:              {Bytes: 10 << 20, Accuracy: warehouse.AccuracyLowerBound, StatementType: "SELECT"},
			added.Query:              precise(0),
			scriptSQL:                {StatementType: "SCRIPT", Accuracy: warehouse.AccuracyUnknown},
		},
	}
	res := changed(changes.ReasonSQL, stg, fct, check, script)
	res.Changed = append(res.Changed, changed(changes.ReasonNew, added).Changed...)
	res.Deleted = []changes.Deleted{{ID: "acme.marts.gone", Type: "table"}}

	var phases []string
	var partial *Report
	now := time.Date(2026, 10, 6, 9, 30, 0, 0, time.UTC)
	r, err := Run(context.Background(), res, Head{Graph: head}, Deps{
		DryRun: bq.dryRun,
		Base:   func(context.Context) (*project.Graph, error) { return base, nil },
		Now:    func() time.Time { return now },
	}, func(p Progress) {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
		if p.Partial != nil {
			partial = p.Partial
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	// Most bytes first; what couldn't be estimated last.
	var order []string
	for _, a := range r.Actions {
		order = append(order, strings.TrimPrefix(a.Name, "acme.marts."))
	}
	if got := strings.Join(order, " "); got != "fct_order_items stg_pageviews fct_order_items_unique dim_new load" {
		t.Errorf("order %s", got)
	}

	// An incremental table counts its incremental run, with its full
	// rebuild beside it, and is compared with the merge-base's.
	f := find(t, r, "fct_order_items")
	if f.Estimate == nil || f.Estimate.Bytes != 3*gib || f.Estimate.Accuracy != warehouse.AccuracyUpperBound || f.Full == nil || f.Full.Bytes != 4*tib {
		t.Errorf("incremental %+v full %+v", f.Estimate, f.Full)
	}
	if d, ok := f.Delta(); !ok || d != -2*gib {
		t.Errorf("incremental delta %d, %v", d, ok)
	}
	if d, ok := find(t, r, "stg_pageviews").Delta(); !ok || d != 400<<20-2*gib {
		t.Errorf("view delta %d, %v", d, ok)
	}
	// The same SQL on both sides: no change.
	if got := DeltaText(find(t, r, "fct_order_items_unique")); got != "no change" {
		t.Errorf("assertion change %q", got)
	}
	// A new action has no merge-base to compare with.
	if n := find(t, r, "dim_new"); !n.New || n.Base != nil || DeltaText(n) != "new" {
		t.Errorf("new action %+v", n)
	}
	// A script BigQuery gives no figure for is listed, and counts for
	// nothing.
	if s := find(t, r, "load"); s.Estimate != nil || s.Reason != "BigQuery gives no estimate for a script" {
		t.Errorf("script %+v", s)
	}
	if total, bound := r.Total(); total != 3*gib+400<<20+10<<20 || bound != "≥ " {
		t.Errorf("total %d %q", total, bound)
	}
	if r.Unestimated() != 1 || !r.CheckedAt.Equal(now) || r.BasePending || r.Comparison.HeadRef != "feat/v2" {
		t.Errorf("report %+v", r)
	}
	if !r.Exceeds(3*gib) || r.Exceeds(4*gib) || r.Exceeds(0) {
		t.Error("Exceeds")
	}

	// The branch's estimates are handed over before the merge-base's.
	if partial == nil || !partial.BasePending || len(partial.Actions) != 5 || find(t, partial, "fct_order_items").Base != nil {
		t.Errorf("partial %+v", partial)
	}
	if got := strings.Join(phases, " | "); got != "Dry running | Compiling the merge-base | Dry running the merge-base" {
		t.Errorf("phases %s", got)
	}
	for _, sql := range bq.sql() {
		if !strings.HasPrefix(sql, "acme: ") {
			t.Errorf("dry run in %s", sql)
		}
	}
}

func TestRunMarksReadsOfPartitionedTablesThatNeverNameTheColumn(t *testing.T) {
	unfiltered := action("unfiltered", project.KindTable, "select id from `acme.raw.events` -- where event_date = current_date()")
	filtered := action("filtered", project.KindTable, "select id from raw.events where EVENT_DATE >= '2026-01-01'")
	ingestion := action("ingestion", project.KindTable, "select id from raw.logs")
	pruned := action("pruned", project.KindTable, "select id from raw.logs where _PARTITIONDATE = current_date()")
	throughView := action("through_view", project.KindTable, "select id from raw.recent_events")
	plain := action("plain", project.KindTable, "select id from raw.customers")
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			unfiltered.Query:  precise(tib, "events"),
			filtered.Query:    precise(gib, "events"),
			ingestion.Query:   precise(gib, "logs"),
			pruned.Query:      precise(gib, "logs"),
			throughView.Query: precise(gib, "events"), // the view's table, which the SQL doesn't name
			plain.Query:       precise(gib, "customers"),
		},
		partitions: map[string]*warehouse.Partition{"events": {Column: "event_date"}, "logs": {}},
	}
	actions := []*project.Action{unfiltered, filtered, ingestion, pruned, throughView, plain}
	r, err := Run(context.Background(), changed(changes.ReasonNew, actions...), Head{Graph: graph(actions...)},
		Deps{DryRun: bq.dryRun, Partition: bq.partition}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]Unfiltered{
		"unfiltered": {{Table: "acme.raw.events", Column: "event_date"}},
		"ingestion":  {{Table: "acme.raw.logs", Column: "_PARTITIONTIME"}},
	}
	for _, a := range actions {
		got, w := find(t, r, a.Target.Name).Unfiltered, want[a.Target.Name]
		if len(got) != len(w) || len(w) == 1 && got[0] != w[0] {
			t.Errorf("%s: unfiltered %+v, want %+v", a.Target.Name, got, w)
		}
	}
	// Each table is looked up once, however many actions read it.
	if bq.lookups["events"] != 1 || bq.lookups["logs"] != 1 {
		t.Errorf("lookups %v", bq.lookups)
	}
}

func TestRunWithoutAMergeBase(t *testing.T) {
	a := action("orders", project.KindTable, "select 1")
	broken := action("broken", project.KindTable, "select nope")
	bq := &fakeBQ{
		dryRuns:  map[string]*warehouse.Check{a.Query: precise(gib)},
		failures: map[string]error{broken.Query: &warehouse.APIError{Status: 400, Message: "Unrecognized name: nope at [1:8]"}},
	}
	res := changed(changes.ReasonSQL, a, broken)
	r, err := Run(context.Background(), res, Head{Graph: graph(a, broken)}, Deps{
		DryRun: bq.dryRun,
		Base: func(context.Context) (*project.Graph, error) {
			return nil, errors.New("could not compile abc1234:\nboom")
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The branch is estimated all the same; only the change is missing.
	if o := find(t, r, "orders"); o.Estimate == nil || o.Base != nil || DeltaText(o) != "" {
		t.Errorf("orders %+v", o)
	}
	if r.BaseError != "could not compile abc1234:\nboom" || r.BasePending {
		t.Errorf("base error %q", r.BaseError)
	}
	if b := find(t, r, "broken"); b.Estimate != nil || b.Reason != "dry run failed: Unrecognized name: nope at [1:8]" {
		t.Errorf("broken %+v", b)
	}
}

func TestRunFailsWhenBigQueryRefusesEveryDryRun(t *testing.T) {
	a, b := action("a", project.KindTable, "select 1"), action("b", project.KindTable, "select 2")
	forbidden := &warehouse.APIError{Status: 403, Message: "Access Denied: User does not have bigquery.jobs.create permission"}
	bq := &fakeBQ{failures: map[string]error{a.Query: forbidden, b.Query: errors.Join(warehouse.ErrAuth, errors.New("token expired"))}}
	res := changed(changes.ReasonSQL, a, b)
	_, err := Run(context.Background(), res, Head{Graph: graph(a, b)}, Deps{DryRun: bq.dryRun}, nil)
	if !errors.Is(err, ErrRefused) || !warehouse.IsForbidden(err) || !strings.Contains(err.Error(), "BigQuery refused every dry run: Access Denied") {
		t.Fatalf("got %v", err)
	}
	// One that got through makes it a report: the refused action is listed.
	bq.failures = map[string]error{a.Query: forbidden}
	bq.dryRuns = map[string]*warehouse.Check{b.Query: precise(gib)}
	r, err := Run(context.Background(), res, Head{Graph: graph(a, b)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil || r.Unestimated() != 1 {
		t.Fatalf("got %+v, %v", r, err)
	}
}

func TestRunDryRunsAnotherCompileOfTheProject(t *testing.T) {
	a := action("orders", project.KindTable, "select * from dev.raw")
	lost := action("lost", project.KindTable, "select 2")
	prodTarget := project.Target{Database: "acme-prod", Schema: "marts", Name: "orders"}
	prod := &project.Action{ID: prodTarget.ID(), Target: prodTarget, Kind: project.KindTable, Query: "select * from prod.raw"}
	prodGraph := project.NewGraph([]*project.Action{prod})
	prodGraph.DefaultDatabase, prodGraph.DefaultLocation = "acme-prod", "EU"
	prodBase := &project.Action{ID: prodTarget.ID(), Target: prodTarget, Kind: project.KindTable, Query: "select id from prod.raw"}
	bq := &fakeBQ{dryRuns: map[string]*warehouse.Check{prod.Query: precise(8 * gib), prodBase.Query: precise(gib)}}
	head := Head{Graph: prodGraph, Compiled: "prodCompilerOptions", ID: func(id project.ActionID) project.ActionID {
		if id == a.ID {
			return prod.ID
		}
		return ""
	}}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, a, lost), head, Deps{
		DryRun: bq.dryRun,
		Base: func(context.Context) (*project.Graph, error) {
			return project.NewGraph([]*project.Action{prodBase}), nil
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Named as xf names it, estimated as prod compiles it, in prod's project.
	o := find(t, r, "orders")
	if d, ok := o.Delta(); o.Estimate == nil || o.Estimate.Bytes != 8*gib || !ok || d != 7*gib || o.DryRunAs != "acme-prod.marts.orders" {
		t.Errorf("orders %+v", o)
	}
	if bq.sql()[0] != "acme-prod: select * from prod.raw" {
		t.Errorf("asked %v", bq.sql())
	}
	if l := find(t, r, "lost"); l.Estimate != nil || l.Reason != "nothing in the compile with prodCompilerOptions matches it" {
		t.Errorf("lost %+v", l)
	}
	if r.Compiled != "prodCompilerOptions" || r.DryRunIn != "acme-prod" {
		t.Errorf("compiled %q, dry run in %q", r.Compiled, r.DryRunIn)
	}
}

func TestRunWithNothingToEstimate(t *testing.T) {
	r, err := Run(context.Background(), changed(changes.ReasonSQL), Head{Graph: graph()}, Deps{
		Base: func(context.Context) (*project.Graph, error) {
			t.Error("compiled a merge-base for nothing")
			return nil, nil
		},
	}, nil)
	if err != nil || len(r.Actions) != 0 || r.Actions == nil {
		t.Fatalf("got %+v, %v", r, err)
	}
	text := Text(r, Options{Threshold: gib})
	for _, want := range []string{"Query cost · feat/v2 → main\nNothing to estimate", "0 changed actions · working tree · base abc1234\n", "✓ Gate passed"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
}

func testReport() *Report {
	r := &Report{
		Actions: []Action{
			{Name: "acme.marts.fct_order_items", FileName: "definitions/fct_order_items.sqlx", Type: "incremental",
				Estimate: &Estimate{Bytes: 4*tib + tib/5, Accuracy: warehouse.AccuracyUpperBound}, Full: &Estimate{Bytes: 9 * tib},
				Base: &Estimate{Bytes: 3 * gib}, Unfiltered: []Unfiltered{{Table: "acme.raw.events", Column: "event_date"}}},
			{Name: "acme.marts.dim_customers", FileName: "definitions/dim_customers.sqlx", Type: "table", Estimate: &Estimate{Bytes: gib + gib*4/5}, New: true},
			{Name: "acme.marts.stg_pageviews", FileName: "definitions/stg_pageviews.sqlx", Type: "view", Estimate: &Estimate{Bytes: 420 << 20}, Base: &Estimate{Bytes: 420 << 20}},
			{Name: "acme.marts.load", Type: "operations", Reason: "BigQuery gives no estimate for a script"},
		},
		CheckedAt: time.Date(2026, 10, 6, 9, 30, 0, 0, time.UTC),
	}
	r.Comparison = changedComparison()
	return r
}

func TestText(t *testing.T) {
	got := Text(testReport(), Options{Threshold: 100 * gib})
	want := `Query cost · feat/v2 → main
≤ 4.20 TiB per run (≤ $26.26), 4.20 TiB more than main · 1 query missing a partition filter · 1 not estimated
4 changed actions · working tree · base abc1234

  marts.                   origin/main                feat/v2               change
⚠ fct_order_items     3.00 GiB  $0.018   ≤ 4.20 TiB    $26.25   +4.20 TiB  +$26.23
  ├─ missing partition filter: event_date on raw.events
  └─ full refresh 9.00 TiB · $56.25
✓ dim_customers              —             1.80 GiB    $0.011         new
✓ stg_pageviews     420.00 MiB  $0.003   420.00 MiB    $0.003         0 B       $0
──────────────────────────────────────────────────────────────────────────────────
  total               3.41 GiB  $0.021   ≤ 4.20 TiB  ≤ $26.26   +4.20 TiB  +$26.24

Not estimated, so not in the total: 1 action
? marts.load  BigQuery gives no estimate for a script

✗ Gate failed: 4.20 TiB exceeds the limit of 100.00 GiB
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Another price changes the dollars, never the gate.
	if cheap := Text(testReport(), Options{Threshold: 100 * gib, USDPerTiB: 1}); !strings.Contains(cheap, "≤ $4.20   +4.20 TiB  +$4.20\n") || !strings.Contains(cheap, "✗ Gate failed") {
		t.Errorf("at $1 per TiB:\n%s", cheap)
	}
	if strings.Contains(Text(testReport(), Options{}), "Gate") {
		t.Error("a gate line without a threshold")
	}
}

func TestReportsSayWhenTheDefaultTargetsWereDryRun(t *testing.T) {
	r := testReport()
	if md := Markdown(r, Options{}); strings.Contains(md, "default target") {
		t.Errorf("a hint though the setting is set:\n%s", md)
	}
	r.Unset = "prodCompilerOptions"
	hint := "Dry run against the project's default targets, which may be dev tables. Set `prodCompilerOptions` to dry run against prod."
	if md := Markdown(r, Options{}); !strings.HasSuffix(md, "<sub>"+hint+"</sub>\n") {
		t.Error(md)
	}
	if text := Text(r, Options{}); !strings.Contains(text, "\n⚠ "+strings.ReplaceAll(hint, "`", "")+"\n") {
		t.Error(text)
	}
	if data, err := JSON(r, Options{}); err != nil || !strings.Contains(string(data), `"unsetSetting": "prodCompilerOptions"`) {
		t.Errorf("%s, %v", data, err)
	}
	r.Unset = "dbtProdTarget"
	if got := UnsetHint(r); got != "Dry run against the default target of your dbt profile, which may be a dev target. Set `dbtProdTarget` to dry run against prod." {
		t.Error(got)
	}
}

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestTextInColor(t *testing.T) {
	plain := Text(testReport(), Options{Threshold: 100 * gib})
	got := Text(testReport(), Options{Threshold: 100 * gib, Color: true})
	// Colour changes nothing but the escapes: the columns still line up.
	if stripped := ansiRE.ReplaceAllString(got, ""); stripped != plain {
		t.Errorf("without its escapes:\n%s\nwant:\n%s", stripped, plain)
	}
	for _, want := range []string{
		"\x1b[33m⚠\x1b[0m fct_order_items", "\x1b[1;33m≤ 4.20 TiB\x1b[0m", "\x1b[31m+4.20 TiB\x1b[0m  \x1b[31m+$26.23\x1b[0m",
		"\x1b[33mmissing partition filter: event_date on raw.events\x1b[0m",
		"\x1b[32m✓\x1b[0m dim_customers", "\x1b[36mnew\x1b[0m",
		"\x1b[33m?\x1b[0m marts.load", "\x1b[2mBigQuery gives no estimate for a script\x1b[0m",
		"\x1b[2m3.00 GiB\x1b[0m  \x1b[2m$0.018\x1b[0m", "\x1b[1mtotal\x1b[0m",
		"\x1b[1;31m✗ Gate failed: 4.20 TiB exceeds the limit of 100.00 GiB\x1b[0m",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("coloured text missing %q:\n%q", want, got)
		}
	}
	if passed := Text(testReport(), Options{Threshold: 100 * tib, Color: true}); !strings.Contains(passed, "\x1b[32m✓ Gate passed") {
		t.Errorf("a passed gate:\n%q", passed)
	}
}

func TestMarkdown(t *testing.T) {
	r := testReport()
	r.BaseError = "could not compile abc1234:\nboom"
	got := Markdown(r, Options{Threshold: 100 * gib})
	for _, want := range []string{
		"### Query Cost of Branch Changes",
		"**Branch:** `feat/v2` vs `origin/main` @ `abc1234` | working tree",
		"**Total scanned:** ≤ 4.20 TiB | **Estimated cost:** ≤ $26.26 (3 of 4 actions estimated; on demand, at $6.25 per TiB)",
		"❌ Gate failed: 4.20 TiB exceeds the limit of 100.00 GiB",
		"| Action | Type | Full build (dry run) | Incremental (dry run) | Change | Notes |",
		"| `marts.fct_order_items` | incremental | 9.00 TiB · $56.25 | **≤ 4.20 TiB** · $26.25 | +4.20 TiB (+$26.23), was 3.00 GiB · $0.018 | ⚠️ no partition filter: `event_date` of `raw.events` · `definitions/fct_order_items.sqlx` |",
		"| `marts.stg_pageviews` | view | **420.00 MiB** · $0.003 | – | no change | `definitions/stg_pageviews.sqlx` |",
		"| `marts.dim_customers` | table | **1.80 GiB** · $0.011 | – | new | `definitions/dim_customers.sqlx` |",
		"Change is blank: the merge-base could not be compiled (could not compile abc1234:).",
		"**Not estimated (1)**, and not in the total:",
		"BigQuery gives no estimate for a script (1):\n\n- `marts.load`\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Markdown missing %q:\n%s", want, got)
		}
	}
	// The sentence the page shows under its dry-run line comes with the copy.
	if explain := Explanation(r); explain == "" || !strings.Contains(got, "| working tree\n\n"+explain+"\n") {
		t.Errorf("Markdown lacks the explanation %q under its branch line:\n%s", explain, got)
	}
	// So does the dry-run line, between them, and the text has it too.
	r.DryRunIn, r.Compiled = "acme-prod (EU)", "prodCompilerOptions"
	if got := Markdown(r, Options{}); !strings.Contains(got, "| working tree\n\nDry run in `acme-prod (EU)` · compiled with `prodCompilerOptions`\n\nThe actions came from") {
		t.Errorf("Markdown lacks the dry-run line under its branch line:\n%s", got)
	}
	if got := Text(r, Options{}); !strings.Contains(got, " · dry run in acme-prod (EU) · compiled with prodCompilerOptions\n") {
		t.Errorf("text lacks the dry-run line under its heading:\n%s", got)
	}
	r.DryRunIn, r.Compiled = "", ""
	if DryRunLine(r, func(s string) string { return s }) != "" || strings.Contains(Markdown(r, Options{}), "Dry run in") {
		t.Error("a dry-run line with nothing to say")
	}

	notFound := func(table string) string {
		return "dry run failed: Not found: Table acme:" + table + " was not found in location EU"
	}
	r2 := &Report{Actions: []Action{
		{Name: "acme.marts.a_new", Type: "table", New: true, Reason: "BigQuery gave no estimate"},
		{Name: "acme.marts.b_new", Type: "table", New: true, Reason: "BigQuery gave no estimate"},
		{Name: "acme.marts.child", Type: "table", Reason: notFound("marts.a_new")},
		{Name: "acme.checks.a1", Type: "assertion", Reason: notFound("marts.a_new")},
		{Name: "acme.checks.a2", Type: "assertion", Reason: notFound("marts.a_new")},
		{Name: "acme.checks.gone", Type: "assertion", Reason: notFound("raw.gone")},
	}}
	md2 := Markdown(r2, Options{})
	for _, want := range []string{
		"**Total scanned:** unknown *(none of 6 actions could be estimated)*",
		"⚠️ **Reads a missing table (1):**\n\n- `checks.gone` reads `raw.gone` *(not touched by this branch: check it)*",
		"**Waits on a new table added on this branch (3):**\n\n- Waiting on `marts.a_new`: `marts.child` + 2 assertions",
		"BigQuery gave no estimate (2):\n\n- `marts.a_new` *(new)*, `marts.b_new` *(new)*",
	} {
		if !strings.Contains(md2, want) {
			t.Errorf("Markdown root-cause grouping missing %q:\n%s", want, md2)
		}
	}
}

func TestJSON(t *testing.T) {
	data, err := JSON(testReport(), Options{Threshold: 100 * gib})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Version    int
		TotalBytes int64
		TotalBound string
		TotalUsd   float64
		UsdPerTib  float64
		Gate       struct {
			ThresholdBytes int64
			Exceeded       bool
		}
		Unestimated int
		Actions     []struct {
			Name, File, Type, Accuracy, Error string
			Bytes, DeltaBytes                 *int64
			Usd                               *float64
			New                               bool
			FullRefresh, Base                 *struct{ Bytes int64 }
			Warnings                          []struct{ Kind, Table, Column string }
		}
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.TotalBytes != 4*tib+tib/5+gib+gib*4/5+420<<20 || got.TotalBound != "upper" || got.UsdPerTib != 6.25 ||
		got.Gate.ThresholdBytes != 100*gib || !got.Gate.Exceeded || got.Unestimated != 1 || len(got.Actions) != 4 {
		t.Fatalf("document %+v", got)
	}
	f := got.Actions[0]
	if f.Name != "acme.marts.fct_order_items" || f.File != "definitions/fct_order_items.sqlx" || *f.Bytes != 4*tib+tib/5 || *f.DeltaBytes != 4*tib+tib/5-3*gib ||
		f.FullRefresh.Bytes != 9*tib || f.Base.Bytes != 3*gib || f.Accuracy != "UPPER_BOUND" ||
		len(f.Warnings) != 1 || f.Warnings[0].Kind != "missing_partition_filter" || f.Warnings[0].Column != "event_date" {
		t.Errorf("first action %+v", f)
	}
	if n := got.Actions[1]; !n.New || n.DeltaBytes != nil || n.Warnings == nil {
		t.Errorf("new action %+v", n)
	}
	if u := got.Actions[3]; u.Bytes != nil || u.Usd != nil || u.Error == "" {
		t.Errorf("unestimated action %+v", u)
	}
	// An action that wasn't estimated says so with nulls, not zeros.
	if !strings.Contains(string(data), `"bytes": null`) {
		t.Errorf("no null bytes in:\n%s", data)
	}
}

func TestJSONTotals(t *testing.T) {
	type doc struct {
		DryRunIn                        string
		BaseTotalBytes, DeltaTotalBytes *int64
		LaterBytes                      *int64
		LaterBound                      string
		LaterUsd                        *float64
		Actions                         []struct{ Name, DryRunAs string }
	}
	read := func(r *Report) doc {
		t.Helper()
		data, err := JSON(r, Options{})
		var d doc
		if err == nil {
			err = json.Unmarshal(data, &d)
		}
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	// The new action counts nothing at the merge-base, the unestimated one
	// is left out of both totals.
	r := testReport()
	r.DryRunIn = "acme-prod (EU)"
	r.Actions[0].DryRunAs = "acme-prod.marts.fct_order_items"
	d := read(r)
	total, _ := r.Total()
	if base := 3*gib + 420<<20; d.BaseTotalBytes == nil || *d.BaseTotalBytes != base || *d.DeltaTotalBytes != total-base {
		t.Errorf("base total %v, delta %v; want %d, %d", d.BaseTotalBytes, d.DeltaTotalBytes, base, total-base)
	}
	if d.DryRunIn != "acme-prod (EU)" || d.Actions[0].DryRunAs != "acme-prod.marts.fct_order_items" || d.Actions[1].DryRunAs != "" {
		t.Errorf("where the dry runs ran: %+v", d)
	}
	if d.LaterBytes != nil || d.LaterUsd != nil {
		t.Errorf("later runs without a first build: %+v", d)
	}

	// An estimated action with no base leaves the change unknown.
	r = testReport()
	r.Actions[2].Base = nil
	if d := read(r); d.BaseTotalBytes != nil || d.DeltaTotalBytes != nil {
		t.Errorf("a total change with a base missing: %+v", d)
	}
	r = testReport()
	r.BaseError = "compile failed"
	if d := read(r); d.BaseTotalBytes != nil || d.DeltaTotalBytes != nil {
		t.Errorf("a total change without the merge-base: %+v", d)
	}

	// A first build counts in full; each later run counts its incremental
	// run instead.
	r = testReport()
	r.Actions[0].FirstBuild, r.Actions[0].Full, r.Actions[0].Incremental = true, nil, &Estimate{Bytes: 2 * gib, Accuracy: warehouse.AccuracyLowerBound}
	d = read(r)
	if later := 2*gib + gib + gib*4/5 + 420<<20; d.LaterBytes == nil || *d.LaterBytes != later || d.LaterBound != "lower" || d.LaterUsd == nil {
		t.Errorf("later runs %v %q %v, want %d lower", d.LaterBytes, d.LaterBound, d.LaterUsd, later)
	}
}

func TestStripCommentsAndNames(t *testing.T) {
	sql := "select '--not a comment', `a-b.c.events` /* event_date */ from t # event_date\nwhere x = 1 -- event_date"
	code := strings.ToLower(project.StripComments(sql))
	if names(code, "event_date") {
		t.Errorf("a commented column counted: %q", code)
	}
	if !names(code, "events") || !names(code, "X") || names(code, "event") || names(code, "") {
		t.Errorf("names over %q", code)
	}
	if !strings.Contains(code, "--not a comment") {
		t.Errorf("a string was cut: %q", code)
	}
}

func changedComparison() *impact.Comparison {
	return &impact.Comparison{HeadRef: "feat/v2", BaseRef: "origin/main", MergeBase: "abc1234def", HeadLabel: "working tree"}
}

func TestRuns(t *testing.T) {
	inc, full, then := &Estimate{Bytes: 1}, &Estimate{Bytes: 2}, &Estimate{Bytes: 3}
	for _, c := range []struct {
		a                 Action
		full, incremental *Estimate
		counted           RunKind
	}{
		{Action{Type: "table", Estimate: full}, full, nil, RunFull},
		{Action{Type: "incremental", Estimate: inc, Full: full}, full, inc, RunIncremental},
		{Action{Type: "incremental", Estimate: full, FirstBuild: true, Incremental: then}, full, then, RunFull},
		{Action{Type: "table"}, nil, nil, ""},
	} {
		f, i, counted := c.a.Runs()
		if f != c.full || i != c.incremental || counted != c.counted {
			t.Errorf("%+v: Runs() = %v, %v, %q", c.a, f, i, counted)
		}
	}
}

func notFound(table string) error {
	return &warehouse.APIError{Status: 404, Message: "Not found: Table " + strings.Replace(table, ".", ":", 1) + " was not found in location EU"}
}

func TestRunPricesAnUnbuiltIncrementalAsItsFullBuild(t *testing.T) {
	snap := action("snapshot", project.KindIncremental, "select * from raw.orders")
	snap.IncrementalQuery = "select * from raw.orders where ts > (select max(ts) from `acme.marts.snapshot`)"
	bq := &fakeBQ{
		dryRuns:  map[string]*warehouse.Check{snap.Query: precise(2 * gib)},
		failures: map[string]error{snap.IncrementalQuery: notFound("acme.marts.snapshot")},
	}
	r, err := Run(context.Background(), changed(changes.ReasonNew, snap), Head{Graph: graph(snap)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := find(t, r, "snapshot")
	if a.Estimate == nil || a.Estimate.Bytes != 2*gib || !a.FirstBuild || a.Full != nil || a.Reason != "" || a.Incremental != nil {
		t.Fatalf("an incremental whose table isn't built is priced as its full build, with no full refresh beside it: %+v", a)
	}
	if _, _, ok := r.Later(); ok || LaterLine(r, Options{}) != "" {
		t.Error("later runs are known though dev has no copy")
	}

	// Dev has built it: later runs are its incremental run, on dev's copy.
	bq.dryRuns["select * from raw.orders where ts > (select max(ts) from `acme_dev.marts.snapshot`)"] = precise(gib / 4)
	inDev := func(context.Context, project.ActionID) (project.Target, time.Time, bool) {
		return project.Target{Database: "acme_dev", Schema: "marts", Name: "snapshot"}, time.Time{}, true
	}
	r, err = Run(context.Background(), changed(changes.ReasonNew, snap), Head{Graph: graph(snap)}, Deps{DryRun: bq.dryRun, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a = find(t, r, "snapshot")
	if a.Estimate == nil || a.Estimate.Bytes != 2*gib || a.Incremental == nil || a.Incremental.Bytes != gib/4 || len(a.FromDev) != 0 {
		t.Fatalf("later runs are priced on dev's copy, and the first build reads nothing from dev: %+v", a)
	}
	if got := LaterLine(r, Options{}); got != "Each run after the first: 256.00 MiB | $0.002" {
		t.Errorf("LaterLine = %q", got)
	}
	if got := FirstBuildNote(a, Options{}); got != "first run: full build; then 256.00 MiB · $0.002 a run, sized on dev's copy" {
		t.Errorf("FirstBuildNote = %q", got)
	}

	// Another table missing isn't the incremental's own: no estimate.
	other := action("other", project.KindIncremental, "select * from raw.orders")
	other.IncrementalQuery = "select * from `acme.marts.gone`"
	bq.failures[other.IncrementalQuery] = notFound("acme.marts.gone")
	r, err = Run(context.Background(), changed(changes.ReasonSQL, other), Head{Graph: graph(other)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := find(t, r, "other"); a.Estimate != nil || a.FirstBuild {
		t.Fatalf("a missing upstream table is not a first build: %+v", a)
	}
}

func TestRunReadsATableTheBranchAddsFromDev(t *testing.T) {
	added := action("agg", project.KindTable, "select * from raw.orders")
	added2 := action("agg2", project.KindTable, "select 2")
	report := action("report", project.KindTable, "select * from `acme.marts.agg` join `acme.marts.agg2` using (id)")
	partly := "select * from `acme_dev.marts.agg` join `acme.marts.agg2` using (id)"
	devSQL := "select * from `acme_dev.marts.agg` join `acme_dev.marts.agg2` using (id)"
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{added.Query: precise(gib), added2.Query: precise(1), devSQL: precise(3 << 20)},
		failures: map[string]error{
			report.Query: notFound("acme.marts.agg"),
			partly:       notFound("acme.marts.agg2"),
		},
	}
	built := time.Date(2026, 10, 27, 11, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var asked []project.ActionID
	inDev := func(_ context.Context, id project.ActionID) (project.Target, time.Time, bool) {
		mu.Lock()
		asked = append(asked, id)
		mu.Unlock()
		parts := strings.Split(string(id), ".")
		return project.Target{Database: "acme_dev", Schema: parts[1], Name: parts[2]}, built, true
	}
	res := changed(changes.ReasonNew, added, added2)
	res.Changed = append(res.Changed, changed(changes.ReasonSQL, report).Changed...)
	g := graph(added, added2, report)

	r, err := Run(context.Background(), res, Head{Graph: g}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := find(t, r, "report"); a.Estimate != nil || len(a.FromDev) > 0 {
		t.Fatalf("without InDev nothing is read from dev: %+v", a)
	}

	r, err = Run(context.Background(), res, Head{Graph: g}, Deps{DryRun: bq.dryRun, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := find(t, r, "report")
	want := []DevRead{
		{Table: "acme.marts.agg", Dev: "acme_dev.marts.agg", BuiltAt: built, Kind: MissingNew, FileName: "definitions/agg.sqlx"},
		{Table: "acme.marts.agg2", Dev: "acme_dev.marts.agg2", BuiltAt: built, Kind: MissingNew, FileName: "definitions/agg2.sqlx"},
	}
	if a.Estimate == nil || a.Estimate.Bytes != 3<<20 || len(a.FromDev) != 2 || a.FromDev[0] != want[0] || a.FromDev[1] != want[1] {
		t.Fatalf("both tables the branch adds are read from dev: %+v", a)
	}

	// A table in a dataset the branch adds too: BigQuery names the dataset.
	inNew := action("fresh", project.KindTable, "select 3")
	inNew.Target.Schema, inNew.ID = "newds", "acme.newds.fresh"
	reader := action("reader", project.KindTable, "select * from `acme.newds.fresh`")
	bq.dryRuns[inNew.Query] = precise(1)
	bq.failures[reader.Query] = &warehouse.APIError{Status: 404, Message: "Not found: Dataset acme:newds was not found in location EU"}
	bq.dryRuns["select * from `acme_dev.newds.fresh`"] = precise(5)
	res = changed(changes.ReasonNew, inNew)
	res.Changed = append(res.Changed, changed(changes.ReasonSQL, reader).Changed...)
	r, err = Run(context.Background(), res, Head{Graph: graph(inNew, reader)}, Deps{DryRun: bq.dryRun, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := find(t, r, "reader"); a.Estimate == nil || a.Estimate.Bytes != 5 || len(a.FromDev) != 1 || a.FromDev[0].Dev != "acme_dev.newds.fresh" {
		t.Fatalf("a table in a new dataset is read from dev: %+v", a)
	}

	// A missing table the branch doesn't add is never looked for in dev.
	gone := action("gone_reader", project.KindTable, "select * from `acme.marts.gone`")
	bq.failures[gone.Query] = notFound("acme.marts.gone")
	asked = nil
	r, err = Run(context.Background(), changed(changes.ReasonSQL, gone), Head{Graph: graph(gone)}, Deps{DryRun: bq.dryRun, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := find(t, r, "gone_reader"); a.Estimate != nil || len(asked) > 0 {
		t.Fatalf("a table not on the branch isn't looked for in dev: %+v, asked %v", a, asked)
	}
}

// BigQuery names only the first table it doesn't find: the others the
// branch adds are each dry run alone.
func TestRunListsEveryNewTableADryRunWaitsOn(t *testing.T) {
	a := action("a_new", project.KindTable, "select 1")
	b := action("b_new", project.KindTable, "select 2")
	c := action("c_new", project.KindTable, "select 3")
	out := action("out", project.KindTable, "select * from `acme.marts.b_new` join `acme.marts.a_new` using (id) join `acme.marts.c_new` using (id)")
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{a.Query: precise(1), b.Query: precise(1), c.Query: precise(1),
			"SELECT 1 FROM `acme.marts.c_new` WHERE FALSE": precise(0)},
		failures: map[string]error{
			out.Query: notFound("acme.marts.b_new"),
			"SELECT 1 FROM `acme.marts.a_new` WHERE FALSE": notFound("acme.marts.a_new"),
		},
	}
	res := changed(changes.ReasonNew, a, b, c, out)
	r, err := Run(context.Background(), res, Head{Graph: graph(a, b, c, out)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := find(t, r, "out")
	if want := []string{"acme.marts.a_new", "acme.marts.b_new"}; !slices.Equal(got.Waits, want) {
		t.Fatalf("Waits = %v, want %v: c_new is built already", got.Waits, want)
	}
	s := SkippedActions(r)
	if len(s) != 1 || !slices.Equal(s[0].Waits, []string{"acme.marts.b_new", "acme.marts.a_new"}) {
		t.Fatalf("skipped %+v: the table BigQuery named first, then the others", s)
	}
	text := Text(r, Options{})
	if !strings.Contains(text, "? a_new  blocks 1 action\n  └─ out\n") ||
		!strings.Contains(text, "? b_new  blocks 1 action\n  └─ out\n") {
		t.Errorf("Text:\n%s", text)
	}
	data, err := JSON(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"waitsOn": [
        "acme.marts.b_new",
        "acme.marts.a_new"
      ]`) {
		t.Errorf("JSON:\n%s", data)
	}

	// A missing table the branch doesn't add waits on nothing.
	gone := action("gone_reader", project.KindTable, "select * from `acme.marts.gone` join `acme.marts.a_new` using (id)")
	bq.failures[gone.Query] = notFound("acme.marts.gone")
	res = changed(changes.ReasonNew, a)
	res.Changed = append(res.Changed, changed(changes.ReasonSQL, gone).Changed...)
	r, err = Run(context.Background(), res, Head{Graph: graph(a, gone)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := find(t, r, "gone_reader"); got.Waits != nil {
		t.Fatalf("Waits = %v for a table not on the branch", got.Waits)
	}
}

func TestExplanation(t *testing.T) {
	r := testReport()
	r.DryRunIn = "acme-prod (EU)"
	if got, want := Explanation(r), "The actions came from `feat/v2` diffed against `main`, and their queries, on the branch and at the merge-base, were dry run against the live tables in `acme-prod` (EU); nothing was run."; got != want {
		t.Errorf("Explanation:\n got %s\nwant %s", got, want)
	}

	// No merge-base, the defaults, a pushed branch, and no one project.
	r.BaseError, r.Unset, r.DryRunIn = "boom", "prodCompilerOptions", ""
	r.Comparison.HeadLabel = "pushed commit abc1234"
	if got, want := Explanation(r), "The actions came from the pushed `feat/v2` diffed against `main`, and their queries were dry run against the default target tables in BigQuery; nothing was run."; got != want {
		t.Errorf("Explanation:\n got %s\nwant %s", got, want)
	}

	r.Actions = []Action{{Name: "acme.marts.load", Reason: "BigQuery gives no estimate for a script"}}
	if got := Explanation(r); got != "" {
		t.Errorf("Explanation with nothing estimated = %q, want \"\"", got)
	}
	r.Comparison = nil
	if got := Explanation(r); got != "" {
		t.Errorf("Explanation without a comparison = %q, want \"\"", got)
	}
}

// With Attention, only the actions that need a look are listed: one not
// estimated, one missing a partition filter, or one scanning GrowthOver
// more than at the merge-base (all of it, when new). The total still
// counts every action.
func TestAttentionListsOnlyWhatNeedsALook(t *testing.T) {
	got := Text(testReport(), Options{Attention: true})
	want := `Query cost · feat/v2 → main
≤ 4.20 TiB per run (≤ $26.26), 4.20 TiB more than main · 1 query missing a partition filter · 1 not estimated
4 changed actions · working tree · base abc1234

  marts.                 origin/main                feat/v2               change
⚠ fct_order_items   3.00 GiB  $0.018   ≤ 4.20 TiB    $26.25   +4.20 TiB  +$26.23
  ├─ missing partition filter: event_date on raw.events
  └─ full refresh 9.00 TiB · $56.25
✓ dim_customers            —             1.80 GiB    $0.011         new
────────────────────────────────────────────────────────────────────────────────
  total             3.41 GiB  $0.021   ≤ 4.20 TiB  ≤ $26.26   +4.20 TiB  +$26.24

Not shown: 1 more action, estimated with partition filters and scanning less than 1.00 GiB more than at the merge-base; the total counts it.

Not estimated, so not in the total: 1 action
? marts.load  BigQuery gives no estimate for a script
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	o := Options{Attention: true, GrowthOver: 2 * gib}
	md := Markdown(testReport(), o)
	if strings.Contains(md, "dim_customers") || strings.Contains(md, "stg_pageviews") || !strings.Contains(md, "fct_order_items") ||
		!strings.Contains(md, "Not shown: 2 more actions, estimated with partition filters and scanning less than 2.00 GiB") || !strings.Contains(md, "load") {
		t.Errorf("Markdown with attention over 2 GiB:\n%s", md)
	}
	if full := Markdown(testReport(), Options{}); !strings.Contains(full, "stg_pageviews") || strings.Contains(full, "Not shown") {
		t.Errorf("Markdown without attention:\n%s", full)
	}
}

// A dry run that fails on a column a changed action it reads makes on
// this branch waits on a run to build it: known by that action's schema,
// or, when its own dry run failed too, by its SQL naming the column; a
// SELECT * passes it on unnamed, so the search goes on up.
func TestRunTellsADryRunWaitingOnAColumnTheBranchAdds(t *testing.T) {
	combined := action("combined", project.KindTable, "select id, week2, date2 from raw.orders")
	dates := action("dates", project.KindTable, "select *, week2 + 7 as next_week from `acme.marts.combined`")
	final := action("final", project.KindTable, "select id, date2 from `acme.marts.dates`")
	typo := action("typo", project.KindTable, "select id, wek2 from `acme.marts.combined`")
	for _, a := range []*project.Action{dates, typo} {
		a.DependencyTargets = []project.Target{combined.Target}
	}
	final.DependencyTargets = []project.Target{dates.Target}
	withSchema := precise(gib)
	withSchema.Schema = []warehouse.Column{{Name: "id", Type: "INT64"}, {Name: "WEEK2", Type: "DATE"}, {Name: "date2", Type: "DATE"}}
	unrecognized := func(name string) error {
		return &warehouse.APIError{Status: 400, Message: "Unrecognized name: " + name + "; Did you mean " + name[:len(name)-1] + "1? at [1:12]"}
	}
	bq := &fakeBQ{
		dryRuns:  map[string]*warehouse.Check{combined.Query: withSchema},
		failures: map[string]error{dates.Query: unrecognized("week2"), final.Query: unrecognized("date2"), typo.Query: unrecognized("wek2")},
	}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, combined, dates, final, typo), Head{Graph: graph(combined, dates, final, typo)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]*AddedColumn{
		"dates": {Table: "acme.marts.combined", Column: "week2"},
		"final": {Table: "acme.marts.combined", Column: "date2"},
		"typo":  nil,
	} {
		if got := find(t, r, name).AddedColumn; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: AddedColumn = %+v, want %+v", name, got, want)
		}
	}
	text := Text(r, Options{})
	for _, want := range []string{
		"Waits on a column this branch adds, which no run has built yet (2):\n  marts.  column  of\n? dates   week2   combined\n? final   date2   combined\n",
		"Other reasons (1):\n? marts.typo  dry run failed: Unrecognized name: wek2",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in Text:\n%s", want, text)
		}
	}
	md := Markdown(r, Options{})
	if !strings.Contains(md, "**Waits on a new column added on this branch (2):**\n\n- `marts.dates` reads `week2` of `marts.combined`\n- `marts.final` reads `date2` of `marts.combined`\n\n<sub>"+ColumnHint+"</sub>") {
		t.Errorf("Markdown:\n%s", md)
	}
	data, err := JSON(r, Options{})
	if err != nil || !strings.Contains(string(data), `"waitsOnColumn": {`) {
		t.Errorf("JSON %v:\n%s", err, data)
	}
}

// BigQuery checks that the caller may write to the table a DML statement
// writes to even when it only plans it: refused that for the DML in an
// action's pre_operations, the action is dry run without it, and says so.
// Refused for any other statement, the reason names the write.
func TestRunLeavesOutPreOperationsDMLItMayNotWrite(t *testing.T) {
	refused := func(table string) error {
		return &warehouse.APIError{Status: 403, Message: "Access Denied: Table acme:marts." + table + ": Permission bigquery.tables.updateData denied on table acme:marts." + table + " (or it may not exist)."}
	}
	snap := action("snap", project.KindIncremental, "select * from raw.stock")
	snap.IncrementalPreOps = []string{"\n  -- keep one a day\n  DELETE FROM `acme.marts.snap` WHERE day = current_date()"}
	snap.IncrementalQuery = "select * from raw.stock where 1 = 1"
	declared := action("declared", project.KindTable, "select * from raw.stock where day = d")
	declared.PreOps = []string{"DECLARE d DATE DEFAULT current_date()", "INSERT INTO `acme.marts.log` VALUES (d)"}
	op := action("purge", project.KindOperation, "")
	op.Queries = []string{"DELETE FROM `acme.marts.snap` WHERE true"}
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			snap.Query: precise(3 * gib), snap.IncrementalQuery: precise(gib),
			"DECLARE d DATE DEFAULT current_date();\nselect * from raw.stock where day = d;": {Bytes: 2 * gib, Accuracy: warehouse.AccuracyPrecise, StatementType: "SCRIPT"},
		},
		failures: map[string]error{
			"-- keep one a day\n  DELETE FROM `acme.marts.snap` WHERE day = current_date();\nselect * from raw.stock where 1 = 1;":     refused("snap"),
			"DECLARE d DATE DEFAULT current_date();\nINSERT INTO `acme.marts.log` VALUES (d);\nselect * from raw.stock where day = d;": refused("log"),
			op.Queries[0]: refused("snap"),
		},
	}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, snap, declared, op), Head{Graph: graph(snap, declared, op)}, Deps{
		DryRun: bq.dryRun,
		Base:   func(context.Context) (*project.Graph, error) { return graph(snap, declared, op), nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := find(t, r, "snap")
	if s.Estimate == nil || s.Estimate.Bytes != gib || s.Full == nil || s.Full.Bytes != 3*gib || s.Reason != "" {
		t.Errorf("snap %+v: its incremental run without the DELETE", s)
	}
	if want := (&Write{Table: "acme.marts.snap", Permission: "bigquery.tables.updateData"}); !reflect.DeepEqual(s.LeftOutDML, want) {
		t.Errorf("snap left out %+v, want %+v", s.LeftOutDML, want)
	}
	if d, ok := s.Delta(); !ok || d != 0 {
		t.Errorf("snap's merge-base dry run left out the DML too: delta %d, %v", d, ok)
	}
	if got := LeftOutNote(s); got != "DML in pre_operations left out: dry running it needs bigquery.tables.updateData on its own table" {
		t.Errorf("note %q", got)
	}
	// A DECLARE the query needs stays.
	if d := find(t, r, "declared"); d.Estimate == nil || d.Estimate.Bytes != 2*gib || LeftOutNote(d) != "DML in pre_operations left out: dry running it needs bigquery.tables.updateData on marts.log" {
		t.Errorf("declared %+v", d)
	}
	// An operation's DML is what it runs: nothing to leave out.
	if p := find(t, r, "purge"); p.Estimate != nil || p.Reason != "dry run failed: it writes to marts.snap, and BigQuery checks bigquery.tables.updateData on it even in a dry run" {
		t.Errorf("purge %+v", p)
	}
	text := Text(r, Options{})
	for _, want := range []string{
		"✓ declared ¹   ≥ 2.00 GiB", "✓ snap ²       ≥ 1.00 GiB",
		"\n¹ DML in pre_operations left out: dry running it needs bigquery.tables.updateData on marts.log\n² DML in pre_operations left out: dry running it needs bigquery.tables.updateData on its own table\n",
		"? marts.purge  dry run failed: it writes to marts.snap, and BigQuery checks bigquery.tables.updateData on it even in a dry run",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in Text:\n%s", want, text)
		}
	}
	if md := Markdown(r, Options{}); !strings.Contains(md, "DML in pre_operations left out: dry running it needs bigquery.tables.updateData on its own table") {
		t.Errorf("Markdown:\n%s", md)
	}
	data, err := JSON(r, Options{})
	if err != nil || !strings.Contains(string(data), `"leftOutDML": {
        "table": "acme.marts.snap",
        "permission": "bigquery.tables.updateData"
      }`) {
		t.Errorf("JSON %v:\n%s", err, data)
	}
}

// An estimate without an action's DML is a lower bound: a size limit it is
// within says so, and FailOnUnestimated fails on it.
func TestLeftOutDMLIsNotAWholeEstimate(t *testing.T) {
	snap := action("snap", project.KindTable, "select 1")
	snap.PreOps = []string{"DELETE FROM `acme.marts.snap` WHERE true"}
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{snap.Query: precise(gib)},
		failures: map[string]error{"DELETE FROM `acme.marts.snap` WHERE true;\nselect 1;": &warehouse.APIError{Status: 403,
			Message: "Access Denied: Table acme:marts.snap: Permission bigquery.tables.updateData denied on table acme:marts.snap (or it may not exist)."}},
	}
	r, err := Run(context.Background(), changed(changes.ReasonNew, snap), Head{Graph: graph(snap)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := find(t, r, "snap"); a.LeftOutDML == nil || a.Estimate == nil || a.Estimate.Accuracy != warehouse.AccuracyLowerBound {
		t.Fatalf("snap %+v, want a lower bound without its DML", a)
	}
	size := Options{Threshold: 2 * gib}
	if got := GateLine(r, size); r.GateTripped(size) || got != "Gate passed: 1.00 GiB is within the limit of 2.00 GiB (1 action only partly estimated)" {
		t.Errorf("size gate: %q", got)
	}
	whole := Options{FailOnUnestimated: true}
	if got := GateLine(r, whole); !r.GateTripped(whole) || got != "Gate failed: 1 action only partly estimated" {
		t.Errorf("unestimated gate: %q", got)
	}
}

// A table whose partitioning can't be read isn't taken as unpartitioned: the
// action says it wasn't checked, and FailOnUnfiltered fails on it.
func TestUnreadPartitioningIsNotUnpartitioned(t *testing.T) {
	reads := action("reads", project.KindTable, "select id from `acme.raw.events`")
	plain := action("plain", project.KindTable, "select id from raw.customers")
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{reads.Query: precise(gib, "events"), plain.Query: precise(gib, "customers")},
		unread:  map[string]error{"events": &warehouse.APIError{Status: 403, Message: "Access Denied: Table acme:raw.events"}},
	}
	r, err := Run(context.Background(), changed(changes.ReasonNew, reads, plain), Head{Graph: graph(reads, plain)},
		Deps{DryRun: bq.dryRun, Partition: bq.partition}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []PartitionUnread{{Table: "acme.raw.events", Error: "Access Denied: Table acme:raw.events"}}
	if a := find(t, r, "reads"); !reflect.DeepEqual(a.PartitionsUnread, want) || len(a.Unfiltered) != 0 || !a.NeedsAttention(Options{GrowthOver: tib}) {
		t.Errorf("reads %+v, want %+v", a, want)
	}
	if a := find(t, r, "plain"); len(a.PartitionsUnread) != 0 {
		t.Errorf("plain %+v", a)
	}
	o := Options{FailOnUnfiltered: true}
	if got := GateLine(r, o); !r.GateTripped(o) || got != "Gate failed: 1 query not checked for a partition filter" {
		t.Errorf("gate: %q", got)
	}
	note := "partition filter not checked: couldn't read the partitioning of raw.events (Access Denied: Table acme:raw.events)"
	if text := Text(r, Options{}); !strings.Contains(text, note) {
		t.Errorf("Text:\n%s", text)
	}
	if md := Markdown(r, Options{}); !strings.Contains(md, "⚠️ "+note) {
		t.Errorf("Markdown:\n%s", md)
	}
	if data, err := JSON(r, o); err != nil || !strings.Contains(string(data), `"kind": "partition_filter_not_checked"`) || !strings.Contains(string(data), `"unfilteredExceeded": true`) {
		t.Errorf("JSON %v:\n%s", err, data)
	}
}

// The text table says a dataset every action is in once, over their
// names; a note too long for a row once, under the table, each row naming
// it by number; and a full refresh only when it scans other than the run.
func TestTextTableNotes(t *testing.T) {
	own := func(name string) Action {
		return Action{Name: "acme.ops." + name, Type: "incremental", Estimate: &Estimate{Bytes: gib}, Full: &Estimate{Bytes: gib}, Base: &Estimate{Bytes: gib},
			LeftOutDML: &Write{Table: "acme.ops." + name, Permission: "bigquery.tables.updateData"}}
	}
	r := &Report{Comparison: changedComparison(), Actions: []Action{own("a_snap"), own("b_snap")}}
	got := Text(r, Options{})
	want := `Query cost · feat/v2 → main
2.00 GiB per run ($0.012), the same as main
2 changed actions · working tree · base abc1234

  ops.            origin/main            feat/v2    change
✓ a_snap ¹   1.00 GiB  $0.006   1.00 GiB  $0.006   0 B  $0
✓ b_snap ¹   1.00 GiB  $0.006   1.00 GiB  $0.006   0 B  $0
────────────────────────────────────────────────────────────
  total      2.00 GiB  $0.012   2.00 GiB  $0.012   0 B  $0

¹ DML in pre_operations left out: dry running it needs bigquery.tables.updateData on its own table
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Actions in more than one dataset are named whole.
	r.Actions[1].Name = "acme.marts.b_snap"
	r.Actions[1].LeftOutDML.Table = "acme.marts.b_snap"
	if got := Text(r, Options{}); !strings.Contains(got, "\n  action ") || !strings.Contains(got, "\n✓ ops.a_snap ¹ ") || !strings.Contains(got, "\n✓ marts.b_snap ¹ ") {
		t.Errorf("two datasets:\n%s", got)
	}
}

func TestRunPairsRenamedActionWithMergeBase(t *testing.T) {
	newAct := action("orders_v2", project.KindTable, "select * from raw.orders where day >= '2026-01-01'")
	oldAct := action("orders", project.KindTable, "select * from raw.orders where day >= '2025-01-01'")
	res := changed(changes.ReasonNew, newAct)
	res.Changed[0].RenamedFrom = oldAct.ID
	res.Deleted = []changes.Deleted{{ID: oldAct.ID, Type: "table", RenamedTo: newAct.ID}}
	bq := &fakeBQ{dryRuns: map[string]*warehouse.Check{
		newAct.Query: precise(2 * gib),
		oldAct.Query: precise(2 * gib),
	}}
	r, err := Run(context.Background(), res, Head{Graph: graph(newAct)}, Deps{
		DryRun: bq.dryRun,
		Base:   func(context.Context) (*project.Graph, error) { return graph(oldAct), nil },
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := find(t, r, "orders_v2")
	if a.New || a.RenamedFrom != string(oldAct.ID) {
		t.Errorf("renamed action flags: New=%v RenamedFrom=%q", a.New, a.RenamedFrom)
	}
	if d, ok := a.Delta(); !ok || d != 0 {
		t.Errorf("renamed delta = %d, %v; want 0, true", d, ok)
	}
	if r.Growth() != 0 {
		t.Errorf("Growth() = %d, want 0", r.Growth())
	}
}

func TestRunMatchesDbtBigQueryQuotingAndDeduplicatesIsBuilt(t *testing.T) {
	upstream := action("new_upstream", project.KindTable, "select 1 as id")
	other := action("other_upstream", project.KindTable, "select 1 as id")
	a1 := action("down1", project.KindTable, "select * from `acme`.`marts`.`new_upstream` join `acme`.`marts`.`other_upstream` using (id)")
	a2 := action("down2", project.KindTable, "select * from `acme`.`marts`.`new_upstream` join `acme`.`marts`.`other_upstream` using (id) where 1=1")
	notFound := func(tbl string) error {
		return &warehouse.APIError{Status: 404, Message: "Not found: Table acme:marts." + tbl + " was not found in location EU"}
	}
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{upstream.Query: precise(gib), other.Query: precise(gib)},
		failures: map[string]error{
			a1.Query: notFound("new_upstream"),
			a2.Query: notFound("new_upstream"),
			"SELECT 1 FROM `acme.marts.other_upstream` WHERE FALSE": notFound("other_upstream"),
		},
	}
	res := changed(changes.ReasonNew, upstream, other, a1, a2)
	r, err := Run(context.Background(), res, Head{Graph: graph(upstream, other, a1, a2)}, Deps{DryRun: bq.dryRun}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantWaits := []string{"acme.marts.new_upstream", "acme.marts.other_upstream"}
	for _, name := range []string{"down1", "down2"} {
		if got := find(t, r, name).Waits; !slices.Equal(got, wantWaits) {
			t.Errorf("%s Waits = %v, want %v", name, got, wantWaits)
		}
	}
	probes := 0
	for _, s := range bq.sql() {
		if strings.Contains(s, "SELECT 1 FROM `acme.marts.other_upstream`") {
			probes++
		}
	}
	if probes != 1 {
		t.Errorf("isBuilt probed other_upstream %d times, want 1", probes)
	}
}

func TestRunUnfilteredUsesPostStripSQLAndIgnoresStringLiterals(t *testing.T) {
	refused := &warehouse.APIError{Status: 403, Message: "Access Denied: Table acme:marts.snap: Permission bigquery.tables.updateData denied on table acme:marts.snap"}
	snap := action("snap", project.KindTable, "select 'event_date' as label, id from `acme.raw.events`")
	snap.PreOps = []string{"DELETE FROM `acme.marts.snap` WHERE event_date = current_date()"}
	bq := &fakeBQ{
		dryRuns:    map[string]*warehouse.Check{snap.Query: precise(tib, "events")},
		failures:   map[string]error{snap.PreOps[0] + ";\n" + snap.Query + ";": refused},
		partitions: map[string]*warehouse.Partition{"events": {Column: "event_date"}},
	}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, snap), Head{Graph: graph(snap)}, Deps{
		DryRun:    bq.dryRun,
		Partition: bq.partition,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := find(t, r, "snap").Unfiltered
	want := []Unfiltered{{Table: "acme.raw.events", Column: "event_date"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Unfiltered = %+v, want %+v", got, want)
	}
}

func TestCostGatesAndJSONDeltaUSD(t *testing.T) {
	r := &Report{
		Actions: []Action{
			{
				Name:       "acme.marts.orders",
				FileName:   "definitions/orders.sqlx",
				Type:       "table",
				Estimate:   &Estimate{Bytes: 10 * gib},
				Base:       &Estimate{Bytes: 2 * gib},
				Unfiltered: []Unfiltered{{Table: "acme.raw.events", Column: "event_date"}},
			},
			{
				Name:     "acme.marts.skipped",
				FileName: "definitions/skipped.sqlx",
				Type:     "table",
				Reason:   "dry run failed",
			},
		},
	}

	if !r.ExceedsDelta(5 * gib) {
		t.Error("expected ExceedsDelta(5 GiB) to be true for +8 GiB growth")
	}
	if r.ExceedsDelta(10 * gib) {
		t.Error("expected ExceedsDelta(10 GiB) to be false for +8 GiB growth")
	}
	if got := r.UnfilteredCount(); got != 1 {
		t.Errorf("UnfilteredCount() = %d, want 1", got)
	}

	// Threshold-only preserves legacy GateLine wording.
	if got := GateLine(r, Options{Threshold: 5 * gib}); got != "Gate failed: 10.00 GiB exceeds the limit of 5.00 GiB" {
		t.Errorf("threshold-only GateLine = %q", got)
	}
	if got := GateLine(r, Options{Threshold: 20 * gib}); got != "Gate passed: 10.00 GiB is within the limit of 20.00 GiB (1 action not estimated, not counted)" {
		t.Errorf("threshold-only pass GateLine = %q", got)
	}

	// Delta, unfiltered, and unestimated gates.
	o := Options{USDPerTiB: 10, DeltaThreshold: 5 * gib, FailOnUnfiltered: true, FailOnUnestimated: true}
	if !r.GateTripped(o) {
		t.Fatal("expected GateTripped to be true")
	}
	line := GateLine(r, o)
	for _, want := range []string{"Gate failed:", "growth of 8.00 GiB exceeds the delta limit of 5.00 GiB", "1 query missing a partition filter", "1 action could not be estimated"} {
		if !strings.Contains(line, want) {
			t.Errorf("GateLine = %q, missing %q", line, want)
		}
	}
	if md := Markdown(r, o); !strings.Contains(md, "❌ Gate failed:") {
		t.Errorf("Markdown missing failed gate marker:\n%s", md)
	}
	if txt := Text(r, o); !strings.Contains(txt, "✗ Gate failed:") {
		t.Errorf("Text missing failed gate marker:\n%s", txt)
	}

	// No merge-base: GateLine explicitly says total is counted against the delta limit.
	noBase := &Report{
		BaseError: "compile failed",
		Actions:   []Action{{Name: "acme.marts.orders", Type: "table", Estimate: &Estimate{Bytes: 70 * gib}}},
	}
	if got := GateLine(noBase, Options{DeltaThreshold: 50 * gib}); got != "Gate failed: no merge-base: total of 70.00 GiB exceeds the delta limit of 50.00 GiB" {
		t.Errorf("no-base delta GateLine = %q", got)
	}

	// PastRuns reports do not apply byte/estimate gates, while FailOnUnfiltered
	// gates on static partition/clustering warnings.
	past := &Report{PastRuns: &PastRuns{Runs: []PastRun{{Name: "cat.sch.orders", Ran: true, ReadBytes: 100 * gib}}}}
	estOnly := Options{DeltaThreshold: 5 * gib, FailOnUnestimated: true}
	if past.GateTripped(estOnly) {
		t.Error("PastRuns report should not trip byte/estimate cost gates")
	}
	if got := GateLine(past, estOnly); !strings.Contains(got, "Gate not applied") {
		t.Errorf("PastRuns estimate-only GateLine = %q", got)
	}
	if past.GateTripped(o) {
		t.Error("PastRuns report with no unfiltered queries should not trip FailOnUnfiltered")
	}
	if got := GateLine(past, o); !strings.Contains(got, "Gate passed: no missing partition/cluster filters") {
		t.Errorf("PastRuns FailOnUnfiltered GateLine = %q", got)
	}

	// JSON exposes deltaTotalUsd, deltaUsd (or null when unknown), and keeps gate.exceeded
	// strictly for ThresholdBytes while gate.failed reflects any tripped gate.
	oBoth := Options{USDPerTiB: 10, Threshold: 100 * gib, DeltaThreshold: 5 * gib, FailOnUnfiltered: true, FailOnUnestimated: true}
	data, err := JSON(r, oBoth)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if !strings.Contains(string(data), `"deltaUsd": null`) {
		t.Errorf("expected unestimated action to serialize deltaUsd as null:\n%s", data)
	}
	var doc struct {
		DeltaTotalBytes *int64   `json:"deltaTotalBytes"`
		DeltaTotalUSD   *float64 `json:"deltaTotalUsd"`
		Gate            *struct {
			ThresholdBytes      int64 `json:"thresholdBytes"`
			Exceeded            bool  `json:"exceeded"`
			Failed              bool  `json:"failed"`
			DeltaThresholdBytes int64 `json:"deltaThresholdBytes"`
			DeltaExceeded       bool  `json:"deltaExceeded"`
			FailOnUnfiltered    bool  `json:"failOnUnfiltered"`
			UnfilteredExceeded  bool  `json:"unfilteredExceeded"`
			FailOnUnestimated   bool  `json:"failOnUnestimated"`
			UnestimatedExceeded bool  `json:"unestimatedExceeded"`
		} `json:"gate"`
		Actions []struct {
			Name       string   `json:"name"`
			DeltaBytes *int64   `json:"deltaBytes"`
			DeltaUSD   *float64 `json:"deltaUsd"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("Unmarshal JSON: %v", err)
	}
	if doc.DeltaTotalBytes == nil || *doc.DeltaTotalBytes != 8*gib {
		t.Fatalf("deltaTotalBytes = %v, want %d", doc.DeltaTotalBytes, 8*gib)
	}
	wantDeltaUSD := oBoth.USD(8 * gib)
	if doc.DeltaTotalUSD == nil || *doc.DeltaTotalUSD != wantDeltaUSD {
		t.Errorf("deltaTotalUsd = %v, want %v", doc.DeltaTotalUSD, wantDeltaUSD)
	}
	if doc.Gate == nil || doc.Gate.Exceeded || !doc.Gate.Failed || !doc.Gate.DeltaExceeded || doc.Gate.DeltaThresholdBytes != 5*gib || !doc.Gate.UnfilteredExceeded || !doc.Gate.UnestimatedExceeded {
		t.Errorf("gate = %+v (want exceeded=false, failed=true)", doc.Gate)
	}
	if len(doc.Actions) == 0 || doc.Actions[0].DeltaUSD == nil || *doc.Actions[0].DeltaUSD != wantDeltaUSD {
		t.Errorf("action[0].deltaUsd = %+v, want %v", doc.Actions[0].DeltaUSD, wantDeltaUSD)
	}
}

// Mirrors the real-world opstrat_automation scenario:
//   - OPSTRAT_EXCEL_INPUT is a retargeted declaration in sources.js (not in prod)
//   - 0200_OPSTRAT & 0250_OPSTRAT existed on base (changed, never built in prod)
//   - 0300_OPSTRAT & 0500_OPSTRAT read 0200_OPSTRAT (and 0500 also reads 0300)
//   - 0100_SUPPLIER_CALL ALREADY exists in prod (tag supplier_call vs opstrat)
//     and reads a partitioned prod table (DPR) without its partition filter.
func TestRunSafetyPrerequisitesRootsAndDevStandIns(t *testing.T) {
	mk := func(schema, name, query string, tags []string, deps ...project.Target) *project.Action {
		tgt := project.Target{Database: "prod", Schema: schema, Name: name}
		return &project.Action{
			ID:                tgt.ID(),
			Target:            tgt,
			CanonicalTarget:   tgt,
			Kind:              project.KindTable,
			FileName:          "definitions/" + name + ".sqlx",
			Query:             query,
			Tags:              tags,
			DependencyTargets: deps,
		}
	}
	srcT := project.Target{Database: "prod", Schema: "order_processing_source", Name: "OPSTRAT_EXCEL_INPUT"}
	t0200 := project.Target{Database: "prod", Schema: "opstrat", Name: "0200_OPSTRAT"}
	t0300 := project.Target{Database: "prod", Schema: "opstrat", Name: "0300_OPSTRAT"}

	srcDecl := &project.Action{ID: srcT.ID(), Target: srcT, CanonicalTarget: srcT, Kind: project.KindDeclaration, FileName: "definitions/sources/sources.js"}
	a0200 := mk("opstrat", "0200_OPSTRAT", "select * from `prod.order_processing_source.OPSTRAT_EXCEL_INPUT`", []string{"opstrat"}, srcT)
	a0250 := mk("opstrat", "0250_OPSTRAT", "select * from `prod.order_processing_source.OPSTRAT_EXCEL_INPUT`", []string{"opstrat"}, srcT)
	a0300 := mk("opstrat", "0300_OPSTRAT", "select * from `prod.opstrat.0200_OPSTRAT`", []string{"opstrat"}, t0200)
	a0500 := mk("opstrat", "0500_OPSTRAT", "select * from `prod.opstrat.0200_OPSTRAT` join `prod.opstrat.0300_OPSTRAT` using (id)", []string{"opstrat"}, t0200, t0300)
	a0100 := mk("allocation_build_plan", "0100_SUPPLIER_CALL", "select * from `prod.dpr.0500_DPR` join `prod.opstrat.0200_OPSTRAT` using (id)", []string{"supplier_call"}, t0200)

	g := project.NewGraph([]*project.Action{srcDecl, a0200, a0250, a0300, a0500, a0100})
	g.DefaultDatabase, g.DefaultLocation = "prod", "EU"

	res := &changes.Result{
		BaseRef: "origin/develop", MergeBase: "e8c58f15", HeadRef: "opstrat_automation", Head: changes.HeadWorktree,
		Diff: changes.Diff{
			Changed: []changes.Changed{
				{ID: a0100.ID, Target: a0100.Target, FileName: a0100.FileName, Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				{ID: a0200.ID, Target: a0200.Target, FileName: a0200.FileName, Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				{ID: a0250.ID, Target: a0250.Target, FileName: a0250.FileName, Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				{ID: a0300.ID, Target: a0300.Target, FileName: a0300.FileName, Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				{ID: a0500.ID, Target: a0500.Target, FileName: a0500.FileName, Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
			},
			Declared: []changes.DeclChange{{
				ID: srcT.ID(), Target: srcT, FileName: "definitions/sources/sources.js",
				Kind: changes.DeclRetargeted, From: "prod.opstrat.0100_OPSTRAT",
			}},
		},
	}

	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			// 0100_SUPPLIER_CALL already exists in prod.
			"SELECT 1 FROM `prod.allocation_build_plan.0100_SUPPLIER_CALL` WHERE FALSE": precise(0),
			// Dev-stand-in queries succeed: 0100 keeps prod.dpr.0500_DPR!
			"select * from `dev.order_processing_source.OPSTRAT_EXCEL_INPUT`":                     {Bytes: 92800, Accuracy: warehouse.AccuracyPrecise, Tables: []warehouse.TableRef{{Project: "dev", Dataset: "order_processing_source", Table: "OPSTRAT_EXCEL_INPUT"}}},
			"select * from `dev.opstrat.0200_OPSTRAT`":                                            {Bytes: 29044, Accuracy: warehouse.AccuracyPrecise, Tables: []warehouse.TableRef{{Project: "dev", Dataset: "opstrat", Table: "0200_OPSTRAT"}}},
			"select * from `dev.opstrat.0200_OPSTRAT` join `dev.opstrat.0300_OPSTRAT` using (id)": {Bytes: 61982, Accuracy: warehouse.AccuracyPrecise, Tables: []warehouse.TableRef{{Project: "dev", Dataset: "opstrat", Table: "0200_OPSTRAT"}, {Project: "dev", Dataset: "opstrat", Table: "0300_OPSTRAT"}}},
			"select * from `prod.dpr.0500_DPR` join `dev.opstrat.0200_OPSTRAT` using (id)": {
				Bytes: 500 << 20, Accuracy: warehouse.AccuracyPrecise,
				Tables: []warehouse.TableRef{
					{Project: "prod", Dataset: "dpr", Table: "0500_DPR"},
					{Project: "dev", Dataset: "opstrat", Table: "0200_OPSTRAT"},
				},
			},
		},
		failures: map[string]error{
			a0200.Query: notFound("prod.order_processing_source.OPSTRAT_EXCEL_INPUT"),
			a0250.Query: notFound("prod.order_processing_source.OPSTRAT_EXCEL_INPUT"),
			a0300.Query: notFound("prod.opstrat.0200_OPSTRAT"),
			a0500.Query: notFound("prod.opstrat.0200_OPSTRAT"),
			"select * from `dev.opstrat.0200_OPSTRAT` join `prod.opstrat.0300_OPSTRAT` using (id)": notFound("prod.opstrat.0300_OPSTRAT"),
			a0100.Query: notFound("prod.opstrat.0200_OPSTRAT"),
			"SELECT 1 FROM `prod.opstrat.0200_OPSTRAT` WHERE FALSE": notFound("prod.opstrat.0200_OPSTRAT"),
			"SELECT 1 FROM `prod.opstrat.0250_OPSTRAT` WHERE FALSE": notFound("prod.opstrat.0250_OPSTRAT"),
			"SELECT 1 FROM `prod.opstrat.0300_OPSTRAT` WHERE FALSE": notFound("prod.opstrat.0300_OPSTRAT"),
			"SELECT 1 FROM `prod.opstrat.0500_OPSTRAT` WHERE FALSE": notFound("prod.opstrat.0500_OPSTRAT"),
		},
		partitions: map[string]*warehouse.Partition{
			"0500_DPR": {Column: "REPORT_DATE"},
		},
	}

	// 1. Prod-only mode (InDev == nil): honest unknown total, root-cause tree, prerequisite & prod risk.
	rProd, err := Run(context.Background(), res, Head{Graph: g, Compiled: "prodCompilerOptions"}, Deps{DryRun: bq.dryRun, Partition: bq.partition}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rProd.Estimated() != 0 || rProd.Unestimated() != 5 {
		t.Fatalf("prod-only counts: est=%d unest=%d", rProd.Estimated(), rProd.Unestimated())
	}
	if got, verdict := Summary(rProd, Options{}); got != "Cost unknown: 5 changed actions could not be estimated." || verdict != VerdictReview {
		t.Errorf("Summary = %q, %q", got, verdict)
	}
	if got := GateLine(rProd, Options{Threshold: 100 * gib, FailOnUnfiltered: true}); !strings.Contains(got, "5 actions not estimated, not counted") || !strings.Contains(got, "no missing partition filters among 0 estimated; 5 not checked") {
		t.Errorf("GateLine = %q", got)
	}
	if len(rProd.ProdRisks) != 1 || rProd.ProdRisks[0].Action != string(a0100.ID) || rProd.ProdRisks[0].Missing != string(t0200.ID()) || !rProd.ProdRisks[0].NoSharedTag {
		t.Errorf("ProdRisks = %+v", rProd.ProdRisks)
	}
	if len(rProd.Prerequisites) != 1 || rProd.Prerequisites[0].Table != string(srcT.ID()) || rProd.Prerequisites[0].From != "prod.opstrat.0100_OPSTRAT" || rProd.Prerequisites[0].SizedFromDev {
		t.Errorf("Prerequisites = %+v", rProd.Prerequisites)
	}
	if len(rProd.BlockingRoots) != 1 || rProd.BlockingRoots[0].Table != string(srcT.ID()) || rProd.BlockingRoots[0].Kind != MissingPrereq || rProd.BlockingRoots[0].BlockedCount() != 5 {
		t.Errorf("BlockingRoots = %+v", rProd.BlockingRoots)
	}
	mdProd := Markdown(rProd, Options{})
	for _, want := range []string{
		"🚨 **Prod breakage risk:**",
		"⚠️ **Missing external prerequisite:**",
		"**Total scanned:** unknown *(none of 5 actions could be estimated)*",
		"**Blocked by 1 missing table (5 actions):**",
	} {
		if !strings.Contains(mdProd, want) {
			t.Errorf("prod Markdown missing %q:\n%s", want, mdProd)
		}
	}

	// 2. Dev stand-ins mode (InDev != nil): all 5 estimated, hidden REPORT_DATE warning surfaced,
	//    AND safety findings (ProdRisks + Prerequisites with SizedFromDev=true) stay visible!
	inDev := func(_ context.Context, id project.ActionID) (project.Target, time.Time, bool) {
		parts := strings.Split(string(id), ".")
		return project.Target{Database: "dev", Schema: parts[1], Name: parts[2]}, time.Time{}, true
	}
	rDev, err := Run(context.Background(), res, Head{Graph: g, Compiled: "prodCompilerOptions"}, Deps{DryRun: bq.dryRun, Partition: bq.partition, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rDev.Estimated() != 5 || rDev.Unestimated() != 0 || !rDev.StandIns {
		t.Fatalf("stand-ins counts: est=%d unest=%d standIns=%v actions=%+v", rDev.Estimated(), rDev.Unestimated(), rDev.StandIns, rDev.Actions)
	}
	if len(rDev.ProdRisks) != 1 || !rDev.ProdRisks[0].NoSharedTag {
		t.Errorf("ProdRisks must remain visible with stand-ins: %+v", rDev.ProdRisks)
	}
	if len(rDev.Prerequisites) != 1 || !rDev.Prerequisites[0].SizedFromDev {
		t.Errorf("Prerequisites must remain visible with SizedFromDev=true: %+v", rDev.Prerequisites)
	}
	if rDev.ProdUnbuiltNote != "" {
		t.Errorf("ProdUnbuiltNote should not fire when prod DPR table and prod 0100 exist: %q", rDev.ProdUnbuiltNote)
	}
	var got0100 Action
	for _, a := range rDev.Actions {
		if a.Name == string(a0100.ID) {
			got0100 = a
		}
	}
	if len(got0100.Unfiltered) != 1 || got0100.Unfiltered[0].Column != "REPORT_DATE" {
		t.Errorf("0100_SUPPLIER_CALL must surface REPORT_DATE partition warning: %+v", got0100.Unfiltered)
	}
	if len(got0100.FromDev) != 1 || got0100.FromDev[0].Kind != MissingNeverBuilt {
		t.Errorf("0100_SUPPLIER_CALL FromDev = %+v", got0100.FromDev)
	}

	// JSON exposes estimatedActions, changedActions, standIns, prodRisks, prerequisites.
	data, err := JSON(rDev, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"estimatedActions": 5`, `"changedActions": 5`, `"standIns": true`, `"prodRisks":`, `"prerequisites":`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON missing %s:\n%s", want, data)
		}
	}
}

func TestRunProdUnbuiltGuardNote(t *testing.T) {
	a := action("a", project.KindTable, "select * from `acme.marts.b` join `acme.marts.c` using (id)")
	b := action("b", project.KindTable, "select 1")
	c := action("c", project.KindTable, "select 2")
	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			b.Query: {Bytes: 1, Accuracy: warehouse.AccuracyPrecise},
			c.Query: {Bytes: 1, Accuracy: warehouse.AccuracyPrecise},
			"select * from `dev.marts.b` join `dev.marts.c` using (id)": {
				Bytes: 10, Accuracy: warehouse.AccuracyPrecise,
				Tables: []warehouse.TableRef{{Project: "dev", Dataset: "marts", Table: "b"}, {Project: "dev", Dataset: "marts", Table: "c"}},
			},
		},
		failures: map[string]error{
			a.Query: notFound("acme.marts.b"),
			"select * from `dev.marts.b` join `acme.marts.c` using (id)": notFound("acme.marts.c"),
			"SELECT 1 FROM `acme.marts.a` WHERE FALSE":                   notFound("acme.marts.a"),
		},
	}
	inDev := func(_ context.Context, id project.ActionID) (project.Target, time.Time, bool) {
		parts := strings.Split(string(id), ".")
		return project.Target{Database: "dev", Schema: parts[1], Name: parts[2]}, time.Time{}, true
	}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, a, b, c), Head{Graph: graph(a, b, c), Compiled: "prodCompilerOptions"}, Deps{DryRun: bq.dryRun, InDev: inDev}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.ProdUnbuiltNote, "check prodCompilerOptions") {
		t.Errorf("ProdUnbuiltNote = %q, want guard note when >=2 changed tables missing and no prod table seen", r.ProdUnbuiltNote)
	}
}

// Text sorts the actions without an estimate into a section per cause:
// the unbuilt tables blocking them, each a tree of what it blocks; the
// columns the branch adds; the access the dry run lacks; and the rest.
// Each names the dataset most of its tables are in once.
func TestTextSortsWhatIsNotEstimatedByCause(t *testing.T) {
	missing := func(table string) string {
		return "dry run failed: Not found: Table " + strings.Replace(table, ".", ":", 1) + " was not found in location EU"
	}
	r := &Report{
		Actions: []Action{
			{Name: "acme.marts.weekly_clean", New: true, Reason: missing("acme.marts.raw_weekly")},
			{Name: "acme.marts.weekly_dates", Reason: missing("acme.marts.weekly_clean")},
			{Name: "acme.marts.weekly_all", Reason: missing("acme.marts.weekly_dates")},
			{Name: "acme.share.weekly_out", Reason: missing("acme.marts.weekly_all")},
			{Name: "acme.marts.stops", Reason: missing("acme.marts.raw_stops")},
			{Name: "acme.marts.slotted", AddedColumn: &AddedColumn{Table: "acme.marts.raw_slotted", Column: "report_week"}},
			{Name: "acme.marts.bp_volatility", AddedColumn: &AddedColumn{Table: "acme.marts.raw_bp", Column: "report_week"}},
			{Name: "acme.marts.headcount", Reason: "dry run failed: Access Denied: Table fin:ledger.costs: User does not have permission to query table fin:ledger.costs. (needs roles/bigquery.dataViewer on the dataset fin.ledger)"},
			{Name: "acme.share.monthly", Reason: "dry run failed: Access Denied: Dataset acme:share: Permission bigquery.tables.create denied on dataset acme:share (or it may not exist). (needs roles/bigquery.dataEditor on the dataset acme.share)"},
			{Name: "acme.kpi.otd", Reason: "dry run failed: it writes to its own table"},
		},
		BlockingRoots: []BlockingRoot{
			{Table: "acme.marts.raw_weekly", Kind: MissingNew, Direct: []string{"acme.marts.weekly_clean"},
				Via: []BlockingVia{
					{Table: "acme.marts.weekly_all", Actions: []string{"acme.share.weekly_out"}},
					{Table: "acme.marts.weekly_clean", Actions: []string{"acme.marts.weekly_dates"}},
					{Table: "acme.marts.weekly_dates", Actions: []string{"acme.marts.weekly_all"}},
				}},
			{Table: "acme.marts.raw_stops", Kind: MissingNew, Direct: []string{"acme.marts.stops"}},
		},
	}
	want := `Query cost
Cost unknown: 10 changed actions could not be estimated.
10 changed actions

Not estimated, so not in the total: 10 actions

Blocked by 2 tables this branch adds, which no run has built yet (5 actions):
  marts.
? raw_weekly  blocks 4 actions
  └─ weekly_clean
     └─ weekly_dates
        └─ weekly_all
           └─ share.weekly_out
? raw_stops  blocks 1 action
  └─ stops

Waits on a column this branch adds, which no run has built yet (2):
  marts.         column       of
? slotted        report_week  raw_slotted
? bp_volatility  report_week  raw_bp

No access to what the dry run reads (2):
                   needs                      on
? marts.headcount  roles/bigquery.dataViewer  fin.ledger
? share.monthly    roles/bigquery.dataEditor  acme.share

Other reasons (1):
? kpi.otd  dry run failed: it writes to its own table
`
	if got := Text(r, Options{}); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRunDisablePreOps(t *testing.T) {
	headAct := action("snap", project.KindIncremental, "SELECT * FROM `acme.raw.events`")
	headAct.PreOps = []string{"DELETE FROM `acme.marts.snap` WHERE TRUE"}
	headAct.IncrementalPreOps = []string{"DELETE FROM `acme.marts.snap` WHERE day = CURRENT_DATE()"}
	headAct.IncrementalQuery = "SELECT * FROM `acme.raw.events` WHERE day = CURRENT_DATE()"

	baseAct := action("snap", project.KindIncremental, "SELECT id FROM `acme.raw.events`")
	baseAct.PreOps = []string{"DELETE FROM `acme.marts.snap` WHERE TRUE"}
	baseAct.IncrementalPreOps = []string{"DELETE FROM `acme.marts.snap` WHERE day = CURRENT_DATE()"}
	baseAct.IncrementalQuery = "SELECT id FROM `acme.raw.events` WHERE day = CURRENT_DATE()"

	bq := &fakeBQ{
		dryRuns: map[string]*warehouse.Check{
			headAct.Query:            precise(10 * gib),
			headAct.IncrementalQuery: precise(2 * gib),
			baseAct.IncrementalQuery: precise(1 * gib),
		},
	}
	r, err := Run(context.Background(), changed(changes.ReasonSQL, headAct), Head{Graph: graph(headAct)}, Deps{
		DryRun:        bq.dryRun,
		Base:          func(context.Context) (*project.Graph, error) { return graph(baseAct), nil },
		DisablePreOps: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := find(t, r, "snap")
	if got.Estimate == nil || got.Estimate.Bytes != 2*gib || got.Full == nil || got.Full.Bytes != 10*gib || got.Base == nil || got.Base.Bytes != 1*gib {
		t.Fatalf("snap = %+v, want inc=2GiB full=10GiB base=1GiB", got)
	}
	for _, sql := range bq.sql() {
		if strings.Contains(sql, "DELETE FROM") {
			t.Errorf("DisablePreOps dry run unexpectedly sent pre_operations: %q", sql)
		}
	}
}

// A narrow terminal gets short labels, then each name over its figures;
// reasons and notes wrap between words.
func TestTextFitsTheTerminal(t *testing.T) {
	r := testReport()
	r.Comparison.HeadRef = "feature/a-long-branch-name-for-the-orders"
	r.Actions[3].Reason = "dry run failed: it writes to its own table, which BigQuery checks even in a dry run, so there is no estimate"
	for _, width := range []int{70, 90, 120} {
		text := Text(r, Options{Threshold: 100 * gib, Color: true, Width: width})
		for line := range strings.SplitSeq(ansiRE.ReplaceAllString(text, ""), "\n") {
			if n := utf8.RuneCountInString(line); n > width {
				t.Errorf("width %d: a line of %d: %q", width, n, line)
			}
		}
	}
	if text := Text(r, Options{Width: 90}); strings.Contains(text, "feature/a-long-branch-name-for-the-orders  ") || !strings.Contains(text, " branch  ") {
		t.Errorf("no short labels:\n%s", text)
	}
	if text := Text(r, Options{Width: 70}); !strings.Contains(text, "\n✓ dim_customers\n") {
		t.Errorf("not stacked:\n%s", text)
	}
}
