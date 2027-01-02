package impact

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func incrementalFallbackGraph(ordersQuery, readerQuery string) *project.Graph {
	ordersTarget := project.Target{Database: "dev", Schema: "marts", Name: "daily_orders"}
	readerTarget := project.Target{Database: "dev", Schema: "marts", Name: "order_summary"}
	g := project.NewGraph([]*project.Action{
		{
			ID:       ordersTarget.ID(),
			Kind:     project.KindIncremental,
			FileName: "definitions/daily_orders.sqlx",
			Target:   ordersTarget,
			Query:    ordersQuery,
		},
		{
			ID:                readerTarget.ID(),
			Kind:              project.KindIncremental,
			FileName:          "definitions/order_summary.sqlx",
			Target:            readerTarget,
			DependencyTargets: []project.Target{ordersTarget},
			Query:             readerQuery,
		},
	})
	g.DefaultDatabase = "dev"
	g.Warehouse = project.BigQuery
	return g
}

func TestAccessDeniedFallbackCatchesIncrementalDropAndStubVerifiesReader(t *testing.T) {
	ordersQuery := `
WITH base AS (
  SELECT * FROM ` + "`src-proj.restricted_ds.raw_orders_v`" + `
),
agg AS (
  SELECT COUNT(DISTINCT order_id) AS order_cnt, region, age_days, run_ts
  FROM base
  GROUP BY ALL
)
SELECT order_cnt, region, age_days, run_ts FROM agg
`
	readerQuery := "SELECT region FROM `dev.marts.other` WHERE id IN (SELECT DISTINCT order_id FROM `dev.marts.daily_orders`)"
	g := incrementalFallbackGraph(ordersQuery, readerQuery)
	res := &changes.Result{
		BaseRef: "origin/develop", MergeBase: "abc1234def", HeadRef: "feat/agg", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "incremental", Reasons: []changes.Reason{changes.ReasonSQL}},
		}},
	}
	prod := map[string][]warehouse.Column{
		"prod.marts.daily_orders": {
			f("order_id", "INT64"),
			f("region", "STRING"),
			f("age_days", "INT64"),
			f("is_priority", "BOOL"),
			f("run_ts", "TIMESTAMP"),
		},
	}
	deniedErr := &warehouse.APIError{
		Status:  403,
		Message: "Access Denied: Table src-proj:restricted_ds.raw_orders_v: User does not have permission to query table src-proj:restricted_ds.raw_orders_v",
	}
	var stubSeen bool
	deps := Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			return prod[table], nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "src-proj.restricted_ds.raw_orders_v") {
				return nil, deniedErr
			}
			if strings.Contains(sql, "SELECT * EXCEPT(`order_id`) FROM `prod.marts.daily_orders`") {
				stubSeen = true
				return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: order_id at [1:67]"}
			}
			t.Errorf("unexpected dry-run SQL:\n%s", sql)
			return nil, deniedErr
		},
		Readers: &fakeSource{}, // empty Dataplex so Priority 3 DirectMentionCandidates + stub retry must prove order_summary
		ProdTarget: func(table string) string {
			if strings.HasPrefix(table, "dev.") {
				return "prod." + strings.TrimPrefix(table, "dev.")
			}
			return table
		},
		AuthAccount: func(context.Context) string { return "dev@example.com" },
	}

	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if !stubSeen {
		t.Fatalf("expected checkDroppedReader to retry with per-column SELECT * EXCEPT stub")
	}
	if len(report.Unchecked) != 0 {
		t.Fatalf("unexpected unchecked: %+v", report.Unchecked)
	}
	if len(report.AtRisk) != 1 {
		t.Fatalf("expected 1 AtRisk table, got %+v", report.AtRisk)
	}
	tbl := report.AtRisk[0]
	if tbl.SchemaFrom != SchemaFromSQL {
		t.Errorf("SchemaFrom = %q, want %q", tbl.SchemaFrom, SchemaFromSQL)
	}
	if sev := TableSeverity(tbl); sev != SeverityCritical {
		t.Errorf("TableSeverity = %v, want Critical", sev)
	}
	if len(tbl.Columns) != 2 {
		t.Fatalf("dropped columns = %+v, want 2 (order_id, is_priority)", tbl.Columns)
	}
	var sawOrderID, sawPriority bool
	for _, c := range tbl.Columns {
		if c.Change.Kind != Dropped || c.Change.BreaksRun != BreaksRunTable {
			t.Errorf("column %s: change = %+v, want Dropped + BreaksRunTable", c.Column, c.Change)
		}
		if c.Column == "order_id" {
			sawOrderID = true
			if len(c.Readers) != 1 || c.Readers[0].Table != "prod.marts.order_summary" || c.Readers[0].Checked != CheckedReads {
				t.Errorf("order_id readers = %+v, want prod.marts.order_summary with CheckedReads", c.Readers)
			}
		}
		if c.Column == "is_priority" {
			sawPriority = true
		}
	}
	if !sawOrderID || !sawPriority {
		t.Errorf("missing expected dropped columns: order_id=%v is_priority=%v", sawOrderID, sawPriority)
	}

	// Verify JSON emits additive schemaFrom.
	raw, err := JSON(report)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	atRisk := doc["atRisk"].([]any)
	first := atRisk[0].(map[string]any)
	if first["schemaFrom"] != SchemaFromSQL {
		t.Errorf("JSON schemaFrom = %v, want %q", first["schemaFrom"], SchemaFromSQL)
	}

	// Verify ledger row, coverage, and access-denied note.
	md := Markdown(report)
	for _, want := range []string{
		"**1 to fix before merging.** 1 model compared with prod tables in `prod`",
		"from the SQL's SELECT list (BigQuery denied the dry run); types not checked",
		"its own incremental run · fails: Dataform's MERGE or INSERT names `is_priority`, `order_id`",
		"`order_summary`",
		"BigQuery denied access to `src-proj.restricted_ds.raw_orders_v` as `dev@example.com`",
		"--impersonate-service-account=...",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in Markdown:\n%s", want, md)
		}
	}
	if report.Coverage == nil || !strings.Contains(strings.Join(report.Coverage.NotChecked, "\n"), "column types for marts.daily_orders") {
		t.Errorf("coverage.NotChecked = %v, want column types caveat", report.Coverage)
	}
}

// B1: a static SQL fallback that finds a dropped column nobody reads has Low
// severity, yet its types were never checked — it must never be reported as
// "Nothing to fix." or web verdict "ok", and PartiallyChecked must surface it
// for --fail-on-unchecked.
func TestStaticDropWithNoReadersIsNeverClean(t *testing.T) {
	ordersQuery := "SELECT region, age_days FROM `src-proj.restricted_ds.raw_orders_v`"
	g := incrementalFallbackGraph(ordersQuery, "SELECT region FROM `dev.marts.daily_orders`")
	g.Actions["dev.marts.daily_orders"].Kind = project.KindTable // non-incremental so drop with no readers is Low
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat/drop", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}},
	}
	prod := []warehouse.Column{f("unused_col", "STRING"), f("region", "STRING"), f("age_days", "INT64")}
	deniedErr := &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_orders_v"}
	report, err := Run(context.Background(), res, g, Deps{
		Schema:  func(context.Context, string) ([]warehouse.Column, error) { return prod, nil },
		DryRun:  func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, deniedErr },
		Readers: &fakeSource{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(PartiallyChecked(report)) != 1 {
		t.Fatalf("PartiallyChecked = %+v, want 1", PartiallyChecked(report))
	}
	l := BuildLedger(report)
	wantSummary := "Nothing to fix in checked columns; types of 1 model couldn't be checked."
	if l.Summary != wantSummary {
		t.Errorf("Summary = %q, want %q", l.Summary, wantSummary)
	}
	if d := pageData(report); d.Verdict != "unknown" {
		t.Errorf("web Verdict = %q, want %q", d.Verdict, "unknown")
	}
	if text := Text(report, true, false); !strings.Contains(text, "\x1b[1;33m"+wantSummary) {
		t.Errorf("expected yellow summary for partially checked report:\n%q", text)
	}
}

func TestAccessDeniedStaticFallbackNeverMarksModelSafe(t *testing.T) {
	ordersQuery := "SELECT order_id, region, age_days FROM `src-proj.restricted_ds.raw_orders_v`"
	g := incrementalFallbackGraph(ordersQuery, "SELECT order_id FROM `dev.marts.daily_orders`")
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234def", HeadRef: "feat/filter", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "incremental", Reasons: []changes.Reason{changes.ReasonSQL}},
		}},
	}
	prod := []warehouse.Column{f("order_id", "INT64"), f("region", "STRING"), f("age_days", "INT64")}
	deniedErr := &warehouse.APIError{
		Status:  403,
		Message: "Access Denied: Table src-proj:restricted_ds.raw_orders_v: User does not have permission to query table src-proj:restricted_ds.raw_orders_v",
	}
	deps := Deps{
		Schema:      func(context.Context, string) ([]warehouse.Column, error) { return prod, nil },
		DryRun:      func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, deniedErr },
		Readers:     &fakeSource{},
		AuthAccount: func(context.Context) string { return "dev@example.com" },
	}
	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Safe) != 0 || len(report.AtRisk) != 0 || len(report.Unchecked) != 1 {
		t.Fatalf("escalate-only violated: Safe=%d AtRisk=%d Unchecked=%+v", len(report.Safe), len(report.AtRisk), report.Unchecked)
	}
	wantReason := "dry run denied on `src-proj.restricted_ds.raw_orders_v`; by name its SQL keeps every prod column; types not checked"
	if report.Unchecked[0].Reason != wantReason {
		t.Errorf("reason = %q, want %q", report.Unchecked[0].Reason, wantReason)
	}
	if len(UncheckedFailures(report)) != 1 {
		t.Errorf("expected static-no-drops unchecked model to count in UncheckedFailures")
	}
	l := BuildLedger(report)
	if l.Summary != "Couldn't check 1 changed model." {
		t.Errorf("summary = %q, want %q", l.Summary, "Couldn't check 1 changed model.")
	}
	if !strings.HasPrefix(l.Context, "1 model not checked") {
		t.Errorf("context = %q, want prefix %q", l.Context, "1 model not checked")
	}
	if d := pageData(report); d.Verdict != "unknown" {
		t.Errorf("web Verdict = %q, want %q", d.Verdict, "unknown")
	}
}

func TestStaticFallbackSkipsNonPermissionErrorsAndNonBigQueryAndUnparseableSQL(t *testing.T) {
	prod := []warehouse.Column{f("order_id", "INT64"), f("region", "STRING")}
	for _, tc := range []struct {
		name      string
		warehouse string
		query     string
		dryRunErr error
	}{
		{
			name:      "400 syntax error never falls back",
			warehouse: project.BigQuery,
			query:     "SELECT region FROM `src.raw`",
			dryRunErr: &warehouse.APIError{Status: 400, Message: "Syntax error: Unexpected keyword"},
		},
		{
			name:      "400 unrecognized name never falls back",
			warehouse: project.BigQuery,
			query:     "SELECT region FROM `src.raw`",
			dryRunErr: &warehouse.APIError{Status: 400, Message: "Unrecognized name: missing_col"},
		},
		{
			name:      "SELECT star on 403 stays unchecked",
			warehouse: project.BigQuery,
			query:     "SELECT * FROM `src-proj.restricted_ds.raw_v`",
			dryRunErr: &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_v"},
		},
		{
			name:      "zero overlap with prod fails sanity guard",
			warehouse: project.BigQuery,
			query:     "SELECT totally_other_col FROM `src-proj.restricted_ds.raw_v`",
			dryRunErr: &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_v"},
		},
		{
			name:      "Snowflake 403 does not run BigQuery static fallback",
			warehouse: project.Snowflake,
			query:     "SELECT region FROM raw_v",
			dryRunErr: &warehouse.APIError{Status: 403, Message: "Access Denied"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := incrementalFallbackGraph(tc.query, "SELECT order_id FROM `dev.marts.daily_orders`")
			g.Warehouse = tc.warehouse
			res := &changes.Result{
				BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
				Diff: changes.Diff{Changed: []changes.Changed{
					{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "incremental", Reasons: []changes.Reason{changes.ReasonSQL}},
				}},
			}
			report, err := Run(context.Background(), res, g, Deps{
				Warehouse: tc.warehouse,
				Schema:    func(context.Context, string) ([]warehouse.Column, error) { return prod, nil },
				DryRun:    func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, tc.dryRunErr },
				Readers:   &fakeSource{},
			}, func(Progress) {})
			if err != nil {
				t.Fatal(err)
			}
			if len(report.AtRisk) != 0 || len(report.Unchecked) != 1 {
				t.Fatalf("expected unchecked only, got AtRisk=%+v Unchecked=%+v", report.AtRisk, report.Unchecked)
			}
			if !strings.HasPrefix(report.Unchecked[0].Reason, "dry run failed: ") {
				t.Errorf("reason = %q, want prefix %q", report.Unchecked[0].Reason, "dry run failed: ")
			}
			if tc.warehouse == project.Snowflake && len(report.DeniedTables) != 0 {
				t.Errorf("Snowflake should not populate BigQuery DeniedTables: %v", report.DeniedTables)
			}
		})
	}
}

func TestAccessDeniedStaticFallbackDetectsOnBase(t *testing.T) {
	// Both merge-base and head drop old_col; only head drops extra_col.
	headQuery := "SELECT id FROM `src-proj.restricted_ds.raw_v`"
	baseQuery := "SELECT id, extra_col FROM `src-proj.restricted_ds.raw_v`"
	g := incrementalFallbackGraph(headQuery, "SELECT id FROM `dev.marts.daily_orders`")
	baseG := incrementalFallbackGraph(baseQuery, "SELECT id FROM `dev.marts.daily_orders`")
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "incremental", Reasons: []changes.Reason{changes.ReasonSQL}},
		}},
	}
	prod := []warehouse.Column{f("id", "INT64"), f("old_col", "STRING"), f("extra_col", "STRING")}
	deniedErr := &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_v"}
	report, err := Run(context.Background(), res, g, Deps{
		Schema:  func(context.Context, string) ([]warehouse.Column, error) { return prod, nil },
		DryRun:  func(context.Context, string, string, string) (*warehouse.Check, error) { return nil, deniedErr },
		Readers: &fakeSource{},
		Base:    func(context.Context) (*project.Graph, error) { return baseG, nil },
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AtRisk) != 1 || len(report.AtRisk[0].Columns) != 2 {
		t.Fatalf("AtRisk = %+v", report.AtRisk)
	}
	byCol := map[string]ColumnChange{}
	for _, c := range report.AtRisk[0].Columns {
		byCol[c.Column] = c.Change
	}
	if !byCol["old_col"].OnBase {
		t.Errorf("old_col should be OnBase=true: %+v", byCol["old_col"])
	}
	if byCol["extra_col"].OnBase {
		t.Errorf("extra_col should be OnBase=false: %+v", byCol["extra_col"])
	}
}

func TestAccessDeniedStubRetryProvesChangedReaderClear(t *testing.T) {
	ordersQuery := "SELECT region, age_days FROM `src-proj.restricted_ds.raw_orders_v`"
	readerQuery := "SELECT region, age_days AS order_id FROM `dev.marts.daily_orders`"
	g := incrementalFallbackGraph(ordersQuery, readerQuery)
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.daily_orders", FileName: "definitions/daily_orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
			{ID: "dev.marts.order_summary", FileName: "definitions/order_summary.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonSQL}},
		}},
	}
	g.Actions["dev.marts.daily_orders"].Kind = project.KindTable
	g.Actions["dev.marts.order_summary"].Kind = project.KindView
	prod := map[string][]warehouse.Column{
		"dev.marts.daily_orders":  {f("order_id", "INT64"), f("region", "STRING"), f("age_days", "INT64")},
		"dev.marts.order_summary": {f("region", "STRING"), f("order_id", "INT64")},
	}
	deniedErr := &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_orders_v"}
	deps := Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) { return prod[table], nil },
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "src-proj.restricted_ds.raw_orders_v") {
				return nil, deniedErr
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("region", "STRING"), f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
			"dev.marts.daily_orders#order_id": {{Table: "dev.marts.order_summary", Column: "order_id", DependencyType: lineage.Other}},
		}},
	}
	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AtRisk) != 1 || len(report.AtRisk[0].Columns) != 1 || len(report.AtRisk[0].Columns[0].Readers) != 1 {
		t.Fatalf("AtRisk = %+v", report.AtRisk)
	}
	r := report.AtRisk[0].Columns[0].Readers[0]
	if r.Checked != CheckedClear || !r.ProbablyUpdated || r.StillNamed {
		t.Errorf("reader = %+v, want CheckedClear + ProbablyUpdated", r)
	}
}

func TestAccessDeniedStubRetryUsesOldProdTableForRenamedModel(t *testing.T) {
	newTarget := project.Target{Database: "dev", Schema: "marts", Name: "orders_v2"}
	readerTarget := project.Target{Database: "dev", Schema: "marts", Name: "order_summary"}
	g := project.NewGraph([]*project.Action{
		{
			ID:       newTarget.ID(),
			Kind:     project.KindTable,
			FileName: "definitions/orders_v2.sqlx",
			Target:   newTarget,
			Query:    "SELECT region FROM `src-proj.restricted_ds.raw_orders_v`",
		},
		{
			ID:                readerTarget.ID(),
			Kind:              project.KindTable,
			FileName:          "definitions/order_summary.sqlx",
			Target:            readerTarget,
			DependencyTargets: []project.Target{newTarget},
			Query:             "SELECT order_id, region FROM `dev.marts.orders_v2`",
		},
	})
	g.DefaultDatabase = "dev"
	g.Warehouse = project.BigQuery

	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat/rename", Head: changes.HeadWorktree,
		Diff: changes.Diff{
			Changed: []changes.Changed{
				{ID: "dev.marts.orders_v2", FileName: "definitions/orders_v2.sqlx", Type: "table", RenamedFrom: "dev.marts.orders_v1", Reasons: []changes.Reason{changes.ReasonNew}},
			},
			Deleted: []changes.Deleted{
				{ID: "dev.marts.orders_v1", FileName: "definitions/orders_v1.sqlx", Type: "table", RenamedTo: "dev.marts.orders_v2"},
			},
		},
	}
	prod := map[string][]warehouse.Column{
		"prod.marts.orders_v1": {f("order_id", "INT64"), f("region", "STRING")},
	}
	deniedErr := &warehouse.APIError{Status: 403, Message: "Access Denied: Table src-proj:restricted_ds.raw_orders_v"}
	var stubSQL string
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) { return prod[table], nil },
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "src-proj.restricted_ds.raw_orders_v") {
				return nil, deniedErr
			}
			stubSQL = sql
			if strings.Contains(sql, "FROM `prod.marts.orders_v1`") {
				return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: order_id"}
			}
			return nil, &warehouse.APIError{Status: 404, Message: "Not found: Table prod:marts.orders_v2"}
		},
		Readers: &fakeSource{},
		ProdTarget: func(table string) string {
			if strings.HasPrefix(table, "dev.") {
				return "prod." + strings.TrimPrefix(table, "dev.")
			}
			return table
		},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stubSQL, "SELECT * EXCEPT(`order_id`) FROM `prod.marts.orders_v1`") {
		t.Fatalf("expected stub to read old prod table prod.marts.orders_v1, got:\n%s", stubSQL)
	}
	var checked string
	for _, tbl := range report.AtRisk {
		if tbl.Table == "prod.marts.orders_v2" {
			for _, col := range tbl.Columns {
				if col.Column == "order_id" && len(col.Readers) == 1 {
					checked = col.Readers[0].Checked
				}
			}
		}
	}
	if checked != CheckedReads {
		t.Errorf("renamed FromOld reader checked = %q, want %q", checked, CheckedReads)
	}
}

func TestIsAccessDenied(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"403 table access denied", &warehouse.APIError{Status: 403, Message: "Access Denied: Table p:d.t: User does not have permission to query table p:d.t"}, true},
		{"403 jobs.create denied", &warehouse.APIError{Status: 403, Message: "Access Denied: Project p: User does not have bigquery.jobs.create permission in project p."}, true},
		{"403 quota exceeded returns false", &warehouse.APIError{Status: 403, Message: "Quota exceeded: Your project exceeded quota for free query bytes scanned."}, false},
		{"403 rateLimitExceeded returns false", &warehouse.APIError{Status: 403, Message: "Exceeded rate limits: too many API requests per user."}, false},
		{"400 error returns false even if text mentions Access Denied", &warehouse.APIError{Status: 400, Message: "Access Denied: Table p:d.t"}, false},
		{"non-APIError permission denied", errors.New("Permission bigquery.tables.getData denied on table p:d.t"), true},
		{"non-APIError syntax error", errors.New("Syntax error near SELECT"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAccessDenied(tc.err); got != tc.want {
				t.Errorf("isAccessDenied(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestLedgerSummaryForUncheckedFailuresAndPermanentReasons(t *testing.T) {
	for _, tc := range []struct {
		name        string
		report      *Report
		wantSummary string
		wantContext string
		wantVerdict string
		wantNoNote  bool
	}{
		{
			name: "all failed unchecked",
			report: &Report{
				Against:   []string{"prod"},
				Unchecked: []Unchecked{{Table: "prod.marts.a", Reason: "dry run failed: Access Denied: Table src:ds.t"}},
			},
			wantSummary: "Couldn't check 1 changed model.",
			wantContext: "1 model not checked",
			wantVerdict: "unknown",
		},
		{
			name: "mixed checked and failed unchecked",
			report: &Report{
				Against: []string{"prod"},
				Safe: []Table{
					{Table: "prod.marts.a", Type: "table"},
					{Table: "prod.marts.b", Type: "table"},
				},
				Unchecked: []Unchecked{{Table: "prod.marts.c", Reason: "dry run failed: timeout"}},
			},
			wantSummary: "Nothing to fix in 2 checked models; 1 couldn't be checked.",
			wantContext: "2 models compared with prod tables in `prod` · 1 not checked",
			wantVerdict: "unknown",
		},
		{
			name: "Low AtRisk row plus failed unchecked still gets web unknown verdict",
			report: &Report{
				Against: []string{"prod"},
				AtRisk: []Table{{
					Table:   "prod.marts.a",
					Type:    "table",
					Columns: []Column{{Column: "unused", Change: ColumnChange{Kind: Dropped}}},
				}},
				Unchecked: []Unchecked{{Table: "prod.marts.b", Reason: "dry run failed: timeout"}},
			},
			wantSummary: "Nothing to fix in 1 checked model; 1 couldn't be checked.",
			wantContext: "1 model compared with prod tables in `prod` · 1 not checked",
			wantVerdict: "unknown",
		},
		{
			name: "renamed unchecked model is not counted as checked",
			report: &Report{
				Against:   []string{"prod"},
				New:       []Table{{Table: "prod.marts.orders_v2", Type: "table", New: true, RenamedFrom: "prod.marts.orders_v1"}},
				Unchecked: []Unchecked{{Table: "prod.marts.orders_v1", RenamedTo: "prod.marts.orders_v2", Reason: "could not be read: denied"}},
			},
			wantSummary: "Couldn't check 1 changed model.",
			wantContext: "1 model not checked",
			wantVerdict: "unknown",
		},
		{
			name: "only models that can't be checked is no pass",
			report: &Report{
				Against:   []string{"prod"},
				Unchecked: []Unchecked{{Table: "prod.marts.ops", Reason: "operation: a dry run of a script has no schema"}},
			},
			wantSummary: "Nothing was checked: 1 changed model can't be compared with a table.",
			wantContext: "1 model not checked",
			wantVerdict: "unknown",
		},
		{
			name: "a model that can't be checked next to a checked one",
			report: &Report{
				Against:   []string{"prod"},
				Safe:      []Table{{Table: "prod.marts.a", Type: "table"}},
				Unchecked: []Unchecked{{Table: "prod.marts.ops", Reason: "operation: a dry run of a script has no schema"}},
			},
			wantSummary: "Nothing to fix.",
			wantContext: "1 model compared with prod tables in `prod` · 1 not checked",
			wantVerdict: "ok",
		},
		{
			name: "python model unchecked is not falsely ok",
			report: &Report{
				Against:   []string{"prod"},
				Unchecked: []Unchecked{{Table: "prod.marts.py_model", Reason: "python model: a dry run of Python code has no SQL schema"}},
			},
			wantSummary: "Couldn't check 1 changed model.",
			wantContext: "1 model not checked",
			wantVerdict: "unknown",
		},
		{
			name: "non-BigQuery warehouse suppresses BigQuery access-denied note",
			report: &Report{
				Against:   []string{"prod"},
				Warehouse: &WarehouseUse{Name: "Snowflake warehouse `WH`", Lineage: "Snowflake"},
				Unchecked: []Unchecked{{Table: "prod.marts.a", Reason: "dry run failed: Access Denied"}},
			},
			wantSummary: "Couldn't check 1 changed model.",
			wantContext: "1 model not checked",
			wantVerdict: "unknown",
			wantNoNote:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := BuildLedger(tc.report)
			if l.Summary != tc.wantSummary {
				t.Errorf("Summary = %q, want %q", l.Summary, tc.wantSummary)
			}
			if !strings.HasPrefix(l.Context, tc.wantContext) {
				t.Errorf("Context = %q, want prefix %q", l.Context, tc.wantContext)
			}
			if d := pageData(tc.report); d.Verdict != tc.wantVerdict {
				t.Errorf("web Verdict = %q, want %q", d.Verdict, tc.wantVerdict)
			}
			if tc.wantNoNote && strings.Contains(strings.Join(l.Notes, "\n"), "BigQuery") {
				t.Errorf("unexpected BigQuery note on non-BigQuery report: %v", l.Notes)
			}
		})
	}
}
