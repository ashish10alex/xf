package impact

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestSwapTable(t *testing.T) {
	target := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	got, ok := swapTable("SELECT a FROM `p.marts.orders` o JOIN `p`.`marts`.`orders` b USING (a) JOIN `p.marts.orders_old` c USING (a)", target, "SELECT 1 AS a;\n")
	want := "SELECT a FROM (\nSELECT 1 AS a\n) o JOIN (\nSELECT 1 AS a\n) b USING (a) JOIN `p.marts.orders_old` c USING (a)"
	if !ok || got != want {
		t.Errorf("got %q, %v\nwant %q", got, ok, want)
	}
	if _, ok := swapTable("SELECT a FROM `p.marts.customers`", target, "SELECT 1"); ok {
		t.Error("swapped a table the SQL doesn't read")
	}
}

// A subquery has no implicit alias, so a reference without one gets the
// table's name.
func TestSwapTableKeepsTheImplicitAlias(t *testing.T) {
	target := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	for _, c := range []struct{ sql, want string }{
		{"SELECT orders.id FROM `p.marts.orders` WHERE orders.id > 0", "SELECT orders.id FROM (\nSELECT 1 AS id\n) AS `orders` WHERE orders.id > 0"},
		{"SELECT x.id FROM `p.marts.orders` AS x", "SELECT x.id FROM (\nSELECT 1 AS id\n) AS x"},
		{"SELECT * FROM `p.marts.orders`\nJOIN y USING (id)", "SELECT * FROM (\nSELECT 1 AS id\n) AS `orders`\nJOIN y USING (id)"},
	} {
		if got, ok := swapTable(c.sql, target, "SELECT 1 AS id"); !ok || got != c.want {
			t.Errorf("swapTable(%q) = %q, %v\nwant %q", c.sql, got, ok, c.want)
		}
	}
}

// A reference in a comment or a string isn't swapped, and while one written
// another way is left there is no telling.
func TestSwapTableSwapsCodeOnly(t *testing.T) {
	target := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	if got, ok := swapTable("/* `p.marts.orders` */ SELECT discount FROM p.marts.orders", target, "SELECT 1 AS a"); ok {
		t.Errorf("swapped %q: the table read is unquoted", got)
	}
	sql := "SELECT '`p.marts.orders`' AS t, discount FROM `p.marts.orders` o -- `p.marts.orders`"
	want := "SELECT '`p.marts.orders`' AS t, discount FROM (\nSELECT 1 AS a\n) o -- `p.marts.orders`"
	if got, ok := swapTable(sql, target, "SELECT 1 AS a"); !ok || got != want {
		t.Errorf("got %q, %v\nwant %q", got, ok, want)
	}
	if got, ok := swapTable("SELECT * FROM `p.marts.orders` a JOIN marts.orders b USING (id)", target, "SELECT 1 AS id"); ok {
		t.Errorf("swapped %q: marts.orders is still read", got)
	}
	in := "a -- b\nc /* d */ e 'f\\'g' \"\"\"h\"\"\" `i` # j"
	if got, want := codeOnly(in), "a     \nc"+strings.Repeat(" ", 9)+"e"+strings.Repeat(" ", 16)+"`i`"+strings.Repeat(" ", 4); got != want {
		t.Errorf("codeOnly = %q, want %q", got, want)
	}
}

// BigQuery doesn't check what follows a CALL in a script it dry runs, so a
// reader that CALLs a procedure first is dry run by its query alone.
func TestCheckReaderDryRunsTheQueryAloneAfterACall(t *testing.T) {
	g := graph(t, "SELECT order_id FROM src", "SELECT discount FROM `p.marts.orders`")
	daily := g.Actions["p.marts.daily"]
	for _, c := range []struct {
		preOps []string
		call   bool
	}{
		{[]string{"CALL `p.marts.refresh`()"}, true},
		{[]string{"DECLARE x INT64 DEFAULT 1", "-- CALL nothing"}, false},
	} {
		daily.PreOps = c.preOps
		var ran []string
		deps := Deps{DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			ran = append(ran, sql)
			return &warehouse.Check{}, nil
		}}
		if got := checkReader(context.Background(), "p.marts.daily", "discount", g.Actions["p.marts.orders"], g, nil, deps); got != CheckedClear {
			t.Errorf("%v: checked %q", c.preOps, got)
		}
		if len(ran) != 1 || strings.Contains(ran[0], c.preOps[0]) == c.call {
			t.Errorf("%v: dry ran %q, want the pre-operations in it %v", c.preOps, ran, !c.call)
		}
	}
}

// On a warehouse that bills its checks (Databricks), a changed model is
// checked by its query alone, without its hooks, and its readers aren't dry
// run; the report says which warehouse was used, and where readers came
// from.
func TestRunOnDemand(t *testing.T) {
	g := graph(t, "SELECT order_id, amount FROM src", "SELECT discount FROM `p.marts.orders`")
	g.Actions["p.marts.orders"].PreOps = []string{"SET spark.sql.ansi.enabled = true"}
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.daily", FileName: "definitions/daily.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonSQL}},
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	prod := map[string][]warehouse.Column{
		"p.marts.orders": {f("order_id", "bigint"), f("amount", "double"), f("discount", "decimal(10,2)")},
		"p.marts.daily":  {f("discount", "decimal(10,2)")},
	}
	var mu sync.Mutex
	var planned []string
	deps := Deps{
		OnDemand: true,
		Schema:   func(_ context.Context, table string) ([]warehouse.Column, error) { return prod[table], nil },
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			mu.Lock()
			planned = append(planned, sql)
			mu.Unlock()
			if strings.Contains(sql, "discount") {
				return &warehouse.Check{Schema: []warehouse.Column{f("discount", "decimal(10,2)")}}, nil
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "bigint"), f("amount", "double")}}, nil
		},
		Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
			"p.marts.orders#discount": {{Table: "p.marts.daily", Column: "discount", DependencyType: lineage.Other}},
		}},
	}
	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(planned) != 2 {
		t.Fatalf("planned %q, want the two changed models alone", planned)
	}
	for _, sql := range planned {
		if strings.Contains(sql, "SET ") {
			t.Errorf("planned a hook: %q", sql)
		}
	}
	if len(report.AtRisk) != 1 || report.AtRisk[0].Columns[0].Readers[0].Checked != "" {
		t.Fatalf("at risk %+v", report.AtRisk)
	}
	report.Warehouse = &WarehouseUse{Name: "Databricks SQL warehouse `Starter`", Started: true, Lineage: "Unity Catalog"}
	md := Markdown(report)
	if !strings.Contains(md, "checked on the Databricks SQL warehouse `Starter`, which this check started") || !strings.Contains(md, "Readers come from Unity Catalog lineage") {
		t.Errorf("markdown:\n%s", md)
	}
}

func TestMissingColumn(t *testing.T) {
	for msg, want := range map[string]bool{
		"Unrecognized name: discount at [3:5]":                 true,
		"Unrecognized name: `discount` at [3:5]":               true,
		"Unrecognized name: DISCOUNT; Did you mean amount?":    true,
		"Name discount not found inside o at [1:10]":           true,
		"Name `discount` not found inside o at [1:10]":         true,
		"Column discount in USING clause not found on left":    true,
		"Column `discount` in USING clause not found on right": true,
		"Unrecognized name: discount_rate at [3:5]":            false, // another column
		"Syntax error: Unexpected keyword FROM at [2:1]":       false,
		"Unrecognized name: amount at [3:5]":                   false,
		"Table p:marts.orders was not found in location EU":    false,
	} {
		if got := missingColumn(msg, "discount"); got != want {
			t.Errorf("missingColumn(%q) = %v, want %v", msg, got, want)
		}
	}
}

// A changed reader that still names a dropped column is dry run against the
// changed table as the branch builds it: an alias of a new column passes,
// a read of the dropped one doesn't.
func TestRunDryRunsReadersThatStillNameADroppedColumn(t *testing.T) {
	for _, tc := range []struct {
		name, dailySQL, dryRunErr, checked, note string
		sev                                      Severity
	}{
		{"alias", "SELECT amount AS discount FROM `p.marts.orders`", "", CheckedClear, "no longer reads it (dry run passes)", SeverityLow},
		{"read", "SELECT discount FROM `p.marts.orders`", "Unrecognized name: discount at [1:8]", CheckedReads, "changed here, still reads it (dry run fails)", SeverityCritical},
		{"other failure", "SELECT discount FROM `p.marts.orders`", "Access Denied: Table p:src.x", "", "changed here, still names it", SeverityCritical},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := graph(t, "SELECT order_id, amount FROM src", tc.dailySQL)
			res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
				Diff: changes.Diff{Changed: []changes.Changed{
					{ID: "p.marts.daily", FileName: "definitions/daily.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonSQL}},
					{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				}}}
			prod := map[string][]warehouse.Column{
				"p.marts.orders": {f("order_id", "INT64"), f("amount", "FLOAT"), f("discount", "NUMERIC")},
				"p.marts.daily":  {f("discount", "FLOAT")},
			}
			var swapped []string
			deps := Deps{
				Schema: func(_ context.Context, table string) ([]warehouse.Column, error) { return prod[table], nil },
				DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
					switch {
					case strings.Contains(sql, "FROM (\nSELECT order_id, amount FROM src\n)"):
						swapped = append(swapped, sql)
						if tc.dryRunErr != "" {
							return nil, &warehouse.APIError{Status: 400, Message: tc.dryRunErr}
						}
						return &warehouse.Check{Schema: []warehouse.Column{f("discount", "FLOAT")}}, nil
					case strings.Contains(sql, "p.marts.orders"):
						return &warehouse.Check{Schema: []warehouse.Column{f("discount", "FLOAT")}}, nil
					}
					return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INTEGER"), f("amount", "FLOAT")}}, nil
				},
				Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
					"p.marts.orders#discount": {{Table: "p.marts.daily", Column: "discount", DependencyType: lineage.Other}},
				}},
			}
			var phases []string
			report, err := Run(context.Background(), res, g, deps, func(p Progress) { phases = append(phases, p.Phase) })
			if err != nil {
				t.Fatal(err)
			}
			if len(swapped) != 1 {
				t.Fatalf("reader dry runs %q, want one with orders swapped for its query", swapped)
			}
			if !strings.Contains(strings.Join(phases, ","), "Dry running readers") {
				t.Errorf("phases %v", phases)
			}
			if len(report.AtRisk) != 1 || len(report.AtRisk[0].Columns) != 1 || len(report.AtRisk[0].Columns[0].Readers) != 1 {
				t.Fatalf("at risk %+v", report.AtRisk)
			}
			col := report.AtRisk[0].Columns[0]
			r := col.Readers[0]
			if r.Checked != tc.checked || ReaderNote(r) != tc.note {
				t.Errorf("reader %+v, note %q; want checked %q, note %q", r, ReaderNote(r), tc.checked, tc.note)
			}
			if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != tc.sev {
				t.Errorf("severity %v, want %v", sev, tc.sev)
			}
		})
	}
}

func TestReaderNoteOfARenamedReaderSaysWhatTheDryRunFound(t *testing.T) {
	r := Reader{Table: "p.inventory.new", RenamedFrom: "p.inventory.old", ChangedOnBranch: true, ProbablyUpdated: true, Checked: CheckedClear}
	if got := ReaderNote(r); got != "renamed here, no longer reads it (dry run passes)" {
		t.Error(got)
	}
}

// Read-only CI callers can't dry-run DML in pre_operations: impact.Run
// falls back to dry-running without those DML statements, just as cost.Run
// does.
func TestRunLeavesOutPreOperationsDMLWhenWriteDenied(t *testing.T) {
	g := graph(t, "SELECT order_id, amount FROM src", "SELECT 1")
	g.Actions["p.marts.orders"].PreOps = []string{
		"DECLARE d DATE DEFAULT current_date()",
		"DELETE FROM `p.marts.orders` WHERE day = d",
	}
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	deps := Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("amount", "FLOAT"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "DELETE FROM") {
				return nil, &warehouse.APIError{Status: 403, Message: "Access Denied: Table p:marts.orders: Permission bigquery.tables.updateData denied on table p:marts.orders"}
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64"), f("amount", "FLOAT")}}, nil
		},
		Readers: &fakeSource{},
	}
	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unchecked) != 0 || len(report.AtRisk) != 1 || report.AtRisk[0].Columns[0].Column != "discount" {
		t.Fatalf("got unchecked=%+v atRisk=%+v; want orders checked and discount dropped", report.Unchecked, report.AtRisk)
	}
	if report.Coverage == nil || report.Coverage.Lineage == nil || report.Coverage.Lineage.Source != "dataplex" || report.Coverage.Lineage.Status != "ok" {
		t.Fatalf("unexpected coverage: %+v", report.Coverage)
	}
	if report.Coverage.ProjectReaders == nil || report.Coverage.ProjectReaders.Candidates != 0 || report.Coverage.ProjectReaders.Verified != 0 {
		t.Fatalf("unexpected projectReaders coverage: %+v", report.Coverage.ProjectReaders)
	}
	if len(report.Coverage.NotChecked) != 0 {
		t.Fatalf("expected empty notChecked on clean run, got %v", report.Coverage.NotChecked)
	}
	if !strings.Contains(strings.Join(report.Coverage.Limits, "; "), "views without Dataplex lineage") {
		t.Fatalf("expected views caveat in limits: %v", report.Coverage.Limits)
	}
}

type partialLineageSource struct {
	fakeSource
	tableOnlyErr error
}

func (s *partialLineageSource) TableOnlyReaders(_ context.Context, _ string, _ map[string]bool) ([]lineage.ColumnLink, error) {
	return nil, s.tableOnlyErr
}

type stubSearch struct{}

func (stubSearch) SearchLinks(_ context.Context, _ lineage.SearchRequest) ([]lineage.Link, error) {
	return nil, nil
}

func TestRunCoverageStatuses(t *testing.T) {
	// 1. Safe branch (nothing at risk) -> lineage status is "skipped" and projects omitted.
	g := graph(t, "SELECT order_id, amount, discount FROM src", "SELECT 1")
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if report.Coverage == nil || report.Coverage.Lineage == nil || report.Coverage.Lineage.Status != "skipped" || len(report.Coverage.Lineage.Projects) != 0 {
		t.Fatalf("safe branch lineage coverage = %+v, want skipped with no projects", report.Coverage)
	}

	// 2. Lineage failure -> lineage status is "failed".
	gDrop := graph(t, "SELECT order_id FROM src", "SELECT 1")
	reportFail, err := Run(context.Background(), res, gDrop, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{failing: map[string]bool{"p.marts.orders": true}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if reportFail.Coverage == nil || reportFail.Coverage.Lineage == nil || reportFail.Coverage.Lineage.Status != "failed" {
		t.Fatalf("failed lineage coverage = %+v, want failed", reportFail.Coverage)
	}

	// 3. Partial lineage (ColumnLinks returns a reader, TableOnlyReaders errors) -> status is "partial".
	reportPartial, err := Run(context.Background(), res, gDrop, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &partialLineageSource{
			fakeSource: fakeSource{
				columnLinks: map[string][]lineage.ColumnLink{
					"p.marts.orders#discount": {{Table: "p.marts.daily", Column: "discount", DependencyType: lineage.ExactCopy}},
				},
			},
			tableOnlyErr: &warehouse.APIError{Status: 403, Message: "extra project denied"},
		},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if reportPartial.Coverage == nil || reportPartial.Coverage.Lineage == nil || reportPartial.Coverage.Lineage.Status != "partial" {
		t.Fatalf("partial lineage coverage = %+v, want partial", reportPartial.Coverage)
	}

	// 4. Real *lineage.Source with no job history -> queryHistory: off, named in notChecked, and no "other regions" limit.
	tables := lineage.NewTables(func(_ context.Context, _, _, _ string) (*warehouse.Table, error) {
		return &warehouse.Table{Location: "EU"}, nil
	})
	realSrc := lineage.NewSource(stubSearch{}, tables, gDrop, nil)
	reportOff, err := Run(context.Background(), res, gDrop, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: realSrc,
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if reportOff.Coverage == nil || reportOff.Coverage.QueryHistory == nil || reportOff.Coverage.QueryHistory.Status != "off" {
		t.Fatalf("off queryHistory coverage = %+v, want off", reportOff.Coverage)
	}
	if !strings.Contains(strings.Join(reportOff.Coverage.NotChecked, "; "), "queryHistoryProjects is not set") {
		t.Errorf("expected queryHistory off in notChecked: %v", reportOff.Coverage.NotChecked)
	}
	if strings.Contains(strings.Join(reportOff.Coverage.Limits, "; "), "other regions") {
		t.Errorf("did not expect other-regions limit when queryHistory is off: %v", reportOff.Coverage.Limits)
	}

	// 5. OnDemand Databricks -> unity_catalog source, projectReaders omitted, notChecked notes skipped dry-run verification.
	reportDBX, err := Run(context.Background(), res, gDrop, Deps{
		OnDemand:  true,
		Warehouse: project.Databricks,
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "bigint"), f("discount", "double")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "bigint")}}, nil
		},
		Readers: &fakeSource{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if reportDBX.Coverage == nil || reportDBX.Coverage.Lineage == nil || reportDBX.Coverage.Lineage.Source != "unity_catalog" {
		t.Fatalf("databricks coverage = %+v", reportDBX.Coverage)
	}
	if reportDBX.Coverage.ProjectReaders != nil {
		t.Errorf("onDemand projectReaders = %+v, want nil", reportDBX.Coverage.ProjectReaders)
	}
	if !strings.Contains(strings.Join(reportDBX.Coverage.NotChecked, "; "), "on-demand") {
		t.Errorf("expected on-demand skip note in notChecked: %v", reportDBX.Coverage.NotChecked)
	}
	if !strings.Contains(strings.Join(reportDBX.Coverage.Limits, "; "), "non-Databricks") {
		t.Errorf("expected non-Databricks in limits: %v", reportDBX.Coverage.Limits)
	}
}

func TestE2DirectMentionDropDiscoveryOnLineageFailure(t *testing.T) {
	// orders drops discount; Dataplex fails (403).
	// Two hop-1 KindTable dependents mention "discount":
	// - rpt.broken actually reads orders.discount -> dry run fails -> added with CheckedReads -> SeverityCritical.
	// - rpt.unrelated mentions discount from another table -> dry run passes -> NOT added.
	ordersTarget := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	g := project.NewGraph([]*project.Action{
		{
			ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
			Target: ordersTarget,
			Query:  "SELECT order_id FROM raw",
		},
		{
			ID: "p.rpt.broken", Kind: project.KindTable, FileName: "definitions/broken.sqlx",
			Target:            project.Target{Database: "p", Schema: "rpt", Name: "broken"},
			DependencyTargets: []project.Target{ordersTarget},
			Query:             "SELECT o.order_id, o.discount FROM `p.marts.orders` o",
		},
		{
			ID: "p.rpt.unrelated", Kind: project.KindTable, FileName: "definitions/unrelated.sqlx",
			Target:            project.Target{Database: "p", Schema: "rpt", Name: "unrelated"},
			DependencyTargets: []project.Target{ordersTarget},
			Query:             "SELECT o.order_id, c.discount FROM `p.marts.orders` o JOIN `p.marts.coupons` c USING (order_id)",
		},
	})
	g.DefaultDatabase, g.DefaultLocation = "p", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			if table == "p.marts.orders" {
				return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
			}
			return nil, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "o.discount") {
				return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: discount at [1:20]"}
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{failing: map[string]bool{"p.marts.orders": true}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AtRisk) != 1 || len(report.AtRisk[0].Columns) != 1 {
		t.Fatalf("atRisk = %+v", report.AtRisk)
	}
	col := report.AtRisk[0].Columns[0]
	if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityCritical {
		t.Fatalf("severity = %v, want SeverityCritical (readers=%+v)", sev, col.Readers)
	}
	if len(col.Readers) != 1 || col.Readers[0].Table != "p.rpt.broken" || col.Readers[0].Checked != CheckedReads {
		t.Fatalf("readers = %+v, want only p.rpt.broken with checked=reads", col.Readers)
	}
	if report.Coverage.ProjectReaders == nil || report.Coverage.ProjectReaders.Candidates != 2 || report.Coverage.ProjectReaders.Verified != 2 {
		t.Fatalf("projectReaders coverage = %+v, want 2/2", report.Coverage.ProjectReaders)
	}
}

func TestE2RetypeVerificationRulesAndGuards(t *testing.T) {
	makeGraph := func(readerKind project.ActionKind, readerSQL string) *project.Graph {
		ordersTarget := project.Target{Database: "p", Schema: "marts", Name: "orders"}
		g := project.NewGraph([]*project.Action{
			{
				ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
				Target: ordersTarget,
				Query:  "SELECT CAST(order_id AS STRING) AS order_id, CAST(total AS NUMERIC) AS total FROM raw",
			},
			{
				ID: "p.rpt.summary", Kind: readerKind, FileName: "definitions/summary.sqlx",
				Target:            project.Target{Database: "p", Schema: "rpt", Name: "summary"},
				DependencyTargets: []project.Target{ordersTarget},
				Query:             readerSQL,
			},
		})
		g.DefaultDatabase, g.DefaultLocation = "p", "EU"
		return g
	}
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}

	t.Run("signature error upgrades retype to critical", func(t *testing.T) {
		g := makeGraph(project.KindTable, "SELECT o.order_id FROM `p.marts.orders` o JOIN `p.marts.pay` pay ON o.order_id = pay.order_id")
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "INT64"), f("total", "NUMERIC")}, nil
				}
				return []warehouse.Column{f("order_id", "INT64")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "JOIN") {
					if strings.Contains(sql, "FROM (\n") {
						return nil, &warehouse.APIError{Status: 400, Message: "No matching signature for operator = for argument types: STRING, INT64"}
					}
					// Control dry run against existing INT64 table passes.
					return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#order_id": {{Table: "p.rpt.summary", Column: "order_id", DependencyType: lineage.ExactCopy}},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityCritical {
			t.Fatalf("severity = %v, want SeverityCritical", sev)
		}
		if col.Readers[0].Checked != CheckedBreaks || !strings.Contains(ReaderNote(col.Readers[0]), "breaks on retype") {
			t.Fatalf("reader = %+v, note = %q", col.Readers[0], ReaderNote(col.Readers[0]))
		}
	})

	t.Run("non-incremental propagated output stays warning with propagates", func(t *testing.T) {
		g := makeGraph(project.KindTable, "SELECT SUM(total) AS rev FROM `p.marts.orders`")
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
				}
				return []warehouse.Column{f("rev", "INT64")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "SUM(total)") {
					if strings.Contains(sql, "FROM (\n") {
						return &warehouse.Check{Schema: []warehouse.Column{f("rev", "NUMERIC")}}, nil
					}
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "INT64")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#total": {
					{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other},
					{Table: "ext.bi.dashboard_tbl", Column: "rev", DependencyType: lineage.Other},
				},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityWarning {
			t.Fatalf("severity = %v, want SeverityWarning", sev)
		}
		var inRepo, ext *Reader
		for i := range col.Readers {
			if col.Readers[i].Table == "p.rpt.summary" {
				inRepo = &col.Readers[i]
			} else if col.Readers[i].Table == "ext.bi.dashboard_tbl" {
				ext = &col.Readers[i]
			}
		}
		if inRepo == nil || inRepo.Checked != CheckedPropagates || len(inRepo.Propagates) != 1 || inRepo.Propagates[0].Column != "rev" || inRepo.Propagates[0].To != "NUMERIC" {
			t.Fatalf("inRepo = %+v", inRepo)
		}
		if ext == nil || ext.Checked != "" {
			t.Fatalf("external reader must never be verified/downgraded: %+v", ext)
		}
	})

	t.Run("incremental propagated output upgrades to critical when non-coercible", func(t *testing.T) {
		g := makeGraph(project.KindIncremental, "SELECT SUM(total) AS rev FROM `p.marts.orders`")
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
				}
				return []warehouse.Column{f("rev", "INT64")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "SUM(total)") {
					if strings.Contains(sql, "FROM (\n") {
						return &warehouse.Check{Schema: []warehouse.Column{f("rev", "NUMERIC")}}, nil
					}
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "INT64")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#total": {{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other}},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityCritical {
			t.Fatalf("incremental propagated retype severity = %v, want SeverityCritical", sev)
		}
		if col.Readers[0].Checked != CheckedBreaks || len(col.Readers[0].Propagates) != 1 || !strings.Contains(ReaderNote(col.Readers[0]), "rev (INT64 → NUMERIC)") {
			t.Fatalf("reader = %+v, note = %q", col.Readers[0], ReaderNote(col.Readers[0]))
		}
	})

	t.Run("incremental reader with unrelated existing drift does not become breaks", func(t *testing.T) {
		// Existing incremental table has drifted column `other_col` (STRING vs INT64 in SQL),
		// while `rev` does NOT change between control and swapped dry run.
		g := makeGraph(project.KindIncremental, "SELECT CAST(total AS FLOAT64) AS rev, 1 AS other_col FROM `p.marts.orders`")
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
				}
				return []warehouse.Column{f("rev", "FLOAT64"), f("other_col", "STRING")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "other_col") {
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "FLOAT64"), f("other_col", "INT64")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#total": {{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other}},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if col.Readers[0].Checked == CheckedBreaks || ImpactSeverity(col.Change, col.Readers, col.ReadersError) == SeverityCritical {
			t.Fatalf("unrelated drift must not cause critical break: reader=%+v sev=%v", col.Readers[0], ImpactSeverity(col.Change, col.Readers, col.ReadersError))
		}
	})

	t.Run("incremental coercible narrowing NUMERIC to INT64 stays propagates not breaks", func(t *testing.T) {
		g := makeGraph(project.KindIncremental, "SELECT SUM(total) AS rev FROM `p.marts.orders`")
		g.Actions["p.marts.orders"].Query = "SELECT order_id, CAST(total AS INT64) AS total FROM raw"
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}, nil
				}
				// Existing incremental table column is NUMERIC; INT64 coerces cleanly into NUMERIC.
				return []warehouse.Column{f("rev", "NUMERIC")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "SUM(total)") {
					if strings.Contains(sql, "FROM (\n") {
						return &warehouse.Check{Schema: []warehouse.Column{f("rev", "INT64")}}, nil
					}
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "NUMERIC")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#total": {{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other}},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if col.Readers[0].Checked != CheckedPropagates || ImpactSeverity(col.Change, col.Readers, col.ReadersError) != SeverityWarning {
			t.Fatalf("coercible narrowing NUMERIC->INT64 should be propagates/warning, got checked=%q sev=%v", col.Readers[0].Checked, ImpactSeverity(col.Change, col.Readers, col.ReadersError))
		}
	})

	t.Run("type error from another swapped branch table is not blamed on this column", func(t *testing.T) {
		ordersTarget := project.Target{Database: "p", Schema: "marts", Name: "orders"}
		otherTarget := project.Target{Database: "p", Schema: "marts", Name: "other"}
		g := project.NewGraph([]*project.Action{
			{
				ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
				Target: ordersTarget,
				Query:  "SELECT CAST(order_id AS STRING) AS order_id FROM raw",
			},
			{
				ID: "p.marts.other", Kind: project.KindTable, FileName: "definitions/other.sqlx",
				Target: otherTarget,
				Query:  "SELECT CAST(k AS BOOL) AS k FROM raw2",
			},
			{
				ID: "p.rpt.summary", Kind: project.KindTable, FileName: "definitions/summary.sqlx",
				Target:            project.Target{Database: "p", Schema: "rpt", Name: "summary"},
				DependencyTargets: []project.Target{ordersTarget, otherTarget},
				Query:             "SELECT o.order_id FROM `p.marts.orders` o JOIN `p.marts.other` x ON x.k = 1",
			},
		})
		g.DefaultDatabase, g.DefaultLocation = "p", "EU"
		resBoth := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
			Diff: changes.Diff{Changed: []changes.Changed{
				{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
				{ID: "p.marts.other", FileName: "definitions/other.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
			}}}
		report, err := Run(context.Background(), resBoth, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				switch table {
				case "p.marts.orders":
					return []warehouse.Column{f("order_id", "INT64")}, nil
				case "p.marts.other":
					return []warehouse.Column{f("k", "INT64")}, nil
				default:
					return []warehouse.Column{f("order_id", "INT64")}, nil
				}
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "JOIN") {
					// Whenever other is swapped in (both control and swapped for orders!),
					// x.k = 1 fails with BOOL vs INT64.
					if strings.Contains(sql, "CAST(k AS BOOL)") {
						return nil, &warehouse.APIError{Status: 400, Message: "No matching signature for operator = for argument types: BOOL, INT64"}
					}
					return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
				}
				if strings.Contains(sql, "CAST(k AS BOOL)") {
					return &warehouse.Check{Schema: []warehouse.Column{f("k", "BOOL")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#order_id": {{Table: "p.rpt.summary", Column: "order_id", DependencyType: lineage.ExactCopy}},
				"p.marts.other#k":         {{Table: "p.rpt.summary", Column: "order_id", DependencyType: lineage.Other}},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		var ordersCol, otherCol *Column
		for i := range report.AtRisk {
			if report.AtRisk[i].Table == "p.marts.orders" {
				ordersCol = &report.AtRisk[i].Columns[0]
			} else if report.AtRisk[i].Table == "p.marts.other" {
				otherCol = &report.AtRisk[i].Columns[0]
			}
		}
		if ordersCol == nil || otherCol == nil {
			t.Fatalf("missing tables in atRisk: %+v", report.AtRisk)
		}
		if ordersCol.Readers[0].Checked != "" || ImpactSeverity(ordersCol.Change, ordersCol.Readers, ordersCol.ReadersError) != SeverityWarning {
			t.Fatalf("orders must not be blamed for other's type error: reader=%+v", ordersCol.Readers[0])
		}
		if otherCol.Readers[0].Checked != CheckedBreaks || ImpactSeverity(otherCol.Change, otherCol.Readers, otherCol.ReadersError) != SeverityCritical {
			t.Fatalf("other should be blamed as critical break: reader=%+v", otherCol.Readers[0])
		}
	})

	t.Run("unchanged output settles non-incremental but not incremental", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			kind        project.ActionKind
			wantChecked string
			wantSev     Severity
		}{
			{"non-incremental clears", project.KindTable, CheckedClear, SeverityLow},
			{"incremental stays warning", project.KindIncremental, "", SeverityWarning},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := makeGraph(tc.kind, "SELECT CAST(total AS FLOAT64) AS rev FROM `p.marts.orders`")
				report, err := Run(context.Background(), res, g, Deps{
					Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
						if table == "p.marts.orders" {
							return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
						}
						return []warehouse.Column{f("rev", "FLOAT64")}, nil
					},
					DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
						if strings.Contains(sql, "CAST(total AS FLOAT64)") {
							return &warehouse.Check{Schema: []warehouse.Column{f("rev", "FLOAT64")}}, nil
						}
						return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
					},
					Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
						"p.marts.orders#total": {{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other}},
					}},
				}, func(Progress) {})
				if err != nil {
					t.Fatal(err)
				}
				col := report.AtRisk[0].Columns[0]
				if col.Readers[0].Checked != tc.wantChecked || ImpactSeverity(col.Change, col.Readers, col.ReadersError) != tc.wantSev {
					t.Fatalf("got checked=%q sev=%v; want checked=%q sev=%v", col.Readers[0].Checked, ImpactSeverity(col.Change, col.Readers, col.ReadersError), tc.wantChecked, tc.wantSev)
				}
			})
		}
	})

	t.Run("multi-row reader updates every column-link row with one dry run", func(t *testing.T) {
		g := makeGraph(project.KindTable, "SELECT CAST(total AS FLOAT64) AS rev, CAST(total AS FLOAT64) AS rev2 FROM `p.marts.orders`")
		var readerRuns int
		report, err := Run(context.Background(), res, g, Deps{
			Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
				if table == "p.marts.orders" {
					return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
				}
				return []warehouse.Column{f("rev", "FLOAT64"), f("rev2", "FLOAT64")}, nil
			},
			DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "rev2") {
					readerRuns++
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "FLOAT64"), f("rev2", "FLOAT64")}}, nil
				}
				return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
			},
			Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#total": {
					{Table: "p.rpt.summary", Column: "rev", DependencyType: lineage.Other},
					{Table: "p.rpt.summary", Column: "rev2", DependencyType: lineage.Other},
				},
			}},
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		col := report.AtRisk[0].Columns[0]
		if readerRuns != 2 {
			t.Fatalf("expected 2 dry runs (1 control + 1 swapped) for multi-row reader, got %d", readerRuns)
		}
		if len(col.Readers) != 2 || col.Readers[0].Checked != CheckedClear || col.Readers[1].Checked != CheckedClear {
			t.Fatalf("both rows should be CheckedClear: %+v", col.Readers)
		}
		if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityLow {
			t.Fatalf("severity = %v, want SeverityLow when all rows cleared", sev)
		}
	})

	t.Run("complexity error and EXECUTE IMMEDIATE stay inconclusive", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			sql  string
			err  error
		}{
			{"complexity limit", "SELECT total FROM `p.marts.orders`", &warehouse.APIError{Status: 400, Message: "Query is too complex"}},
			{"403 error", "SELECT total FROM `p.marts.orders`", &warehouse.APIError{Status: 403, Message: "Access Denied"}},
			{"EXECUTE IMMEDIATE", "EXECUTE IMMEDIATE 'SELECT total FROM `p.marts.orders`'", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := makeGraph(project.KindTable, tc.sql)
				report, err := Run(context.Background(), res, g, Deps{
					Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
						if table == "p.marts.orders" {
							return []warehouse.Column{f("order_id", "STRING"), f("total", "INT64")}, nil
						}
						return []warehouse.Column{f("total", "INT64")}, nil
					},
					DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
						if strings.Contains(sql, "SELECT CAST") && !strings.Contains(sql, "FROM (\n") {
							return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "STRING"), f("total", "NUMERIC")}}, nil
						}
						return nil, tc.err
					},
					Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
						"p.marts.orders#total": {{Table: "p.rpt.summary", Column: "total", DependencyType: lineage.ExactCopy}},
					}},
				}, func(Progress) {})
				if err != nil {
					t.Fatal(err)
				}
				col := report.AtRisk[0].Columns[0]
				if col.Readers[0].Checked != "" || ImpactSeverity(col.Change, col.Readers, col.ReadersError) != SeverityWarning {
					t.Fatalf("got checked=%q sev=%v; want inconclusive warning", col.Readers[0].Checked, ImpactSeverity(col.Change, col.Readers, col.ReadersError))
				}
			})
		}
	})
}

func TestE2VerifyCap50ReportsUnverifiedInCoverage(t *testing.T) {
	ordersTarget := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	actions := []*project.Action{
		{
			ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
			Target: ordersTarget,
			Query:  "SELECT order_id FROM raw",
		},
	}
	for i := range 55 {
		id := project.ActionID("p.rpt.m" + string(rune('a'+i/26)) + string(rune('a'+i%26)))
		actions = append(actions, &project.Action{
			ID: id, Kind: project.KindTable, FileName: "definitions/" + string(id) + ".sqlx",
			Target:            project.Target{Database: "p", Schema: "rpt", Name: strings.TrimPrefix(string(id), "p.rpt.")},
			DependencyTargets: []project.Target{ordersTarget},
			Query:             "SELECT order_id, discount FROM `p.marts.orders`",
		})
	}
	g := project.NewGraph(actions)
	g.DefaultDatabase, g.DefaultLocation = "p", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	var readerRuns int
	var mu sync.Mutex
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			if table == "p.marts.orders" {
				return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
			}
			return nil, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "discount") {
				mu.Lock()
				readerRuns++
				mu.Unlock()
				return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: discount"}
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if readerRuns != maxVerifyReaders {
		t.Fatalf("reader dry runs = %d, want cap %d", readerRuns, maxVerifyReaders)
	}
	pr := report.Coverage.ProjectReaders
	if pr == nil || pr.Candidates != 55 || pr.Verified != 50 {
		t.Fatalf("projectReaders = %+v, want 55/50", pr)
	}
	if !strings.Contains(strings.Join(report.Coverage.NotChecked, "; "), "5 in-repo reader check(s) skipped due to 50-run cap") {
		t.Fatalf("expected 5 capped checks in notChecked: %v", report.Coverage.NotChecked)
	}
}

func TestE2ProdTargetControlSQLDetectsPropagationWhenDevAlreadyUpdated(t *testing.T) {
	// Developer already ran the branch in dev (dev.marts.orders.total is NUMERIC),
	// while prod.marts.orders.total is still INT64. Control SQL must read prod
	// (INT64) rather than dev (NUMERIC), so swapped vs control reports propagates.
	ordersTarget := project.Target{Database: "dev", Schema: "marts", Name: "orders"}
	g := project.NewGraph([]*project.Action{
		{
			ID: "dev.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
			Target: ordersTarget,
			Query:  "SELECT CAST(total AS NUMERIC) AS total FROM raw",
		},
		{
			ID: "dev.rpt.summary", Kind: project.KindTable, FileName: "definitions/summary.sqlx",
			Target:            project.Target{Database: "dev", Schema: "rpt", Name: "summary"},
			DependencyTargets: []project.Target{ordersTarget},
			Query:             "SELECT SUM(total) AS rev FROM `dev.marts.orders`",
		},
	})
	g.DefaultDatabase, g.DefaultLocation = "dev", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	prodOf := map[string]string{
		"dev.marts.orders": "prod.marts.orders",
		"dev.rpt.summary":  "prod.rpt.summary",
	}
	report, err := Run(context.Background(), res, g, Deps{
		ProdTarget: func(table string) string { return prodOf[table] },
		ToProd: func(table string) string {
			if table == "prod.rpt.summary" {
				return "dev.rpt.summary"
			}
			return table
		},
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			switch table {
			case "prod.marts.orders":
				return []warehouse.Column{f("total", "INT64")}, nil
			case "prod.rpt.summary":
				return []warehouse.Column{f("rev", "INT64")}, nil
			}
			return nil, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "SUM(total)") {
				if strings.Contains(sql, "`prod.marts.orders`") {
					// Control reading prod (still INT64) outputs INT64.
					return &warehouse.Check{Schema: []warehouse.Column{f("rev", "INT64")}}, nil
				}
				// Swapped (or stale dev!) outputs NUMERIC.
				return &warehouse.Check{Schema: []warehouse.Column{f("rev", "NUMERIC")}}, nil
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("total", "NUMERIC")}}, nil
		},
		Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
			"prod.marts.orders#total": {{Table: "prod.rpt.summary", Column: "rev", DependencyType: lineage.Other}},
		}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	col := report.AtRisk[0].Columns[0]
	if len(col.Readers) != 1 || col.Readers[0].Checked != CheckedPropagates || len(col.Readers[0].Propagates) != 1 {
		t.Fatalf("expected CheckedPropagates using prod control SQL, got %+v", col.Readers)
	}
}

func TestE5GoneReadersExcludedFromSeverityAndLiveBeatsGone(t *testing.T) {
	ctx := readerContext(nil, nil)
	// External 404 reader gets Gone=true, excluded from severity and ranked last.
	goneExt := AnnotateReader(lineage.ColumnLink{Table: "999999.stale.tbl", Column: "x", DependencyType: lineage.ExactCopy, Gone: true}, "x", ctx)
	if !goneExt.Gone || !IsSettled(goneExt) || ReaderNote(goneExt) != "table no longer exists (404)" {
		t.Fatalf("goneExt = %+v, note = %q", goneExt, ReaderNote(goneExt))
	}
	if sev := ImpactSeverity(ColumnChange{Kind: Dropped}, []Reader{goneExt}, ""); sev != SeverityLow {
		t.Fatalf("severity with only gone reader = %v, want SeverityLow", sev)
	}

	// Live action in this project is NEVER marked Gone even if link.Gone was true.
	inRepo := AnnotateReader(lineage.ColumnLink{Table: "p.marts.revenue", Column: "x", DependencyType: lineage.ExactCopy, Gone: true}, "x", ctx)
	if inRepo.Gone || IsSettled(inRepo) {
		t.Fatalf("in-repo action must never be marked gone: %+v", inRepo)
	}

	// RankReaders: live link beats gone link on dedup, and gone readers sort after live readers.
	liveExt := Reader{Table: "ext.bi.live", Column: "x", DependencyType: lineage.ExactCopy}
	dupLive := Reader{Table: "999999.stale.tbl", Column: "x", DependencyType: lineage.ExactCopy, Gone: false}
	ranked := RankReaders([]Reader{goneExt, liveExt, dupLive})
	if len(ranked) != 2 || ranked[0].Gone || ranked[1].Gone {
		t.Fatalf("live link should beat gone link in RankReaders: %+v", ranked)
	}
	rankedOrder := RankReaders([]Reader{goneExt, liveExt})
	if rankedOrder[0].Table != "ext.bi.live" || !rankedOrder[1].Gone {
		t.Fatalf("gone reader should rank after live reader: %+v", rankedOrder)
	}

	// Live ExactCopy row replacing a Gone row preserves PassThrough and Via.
	goneWithMeta := Reader{Table: "p.int.v2", Column: "x", DependencyType: lineage.ExactCopy, Gone: true, PassThrough: true, Via: []string{"p.int.v1"}}
	liveNoMeta := Reader{Table: "p.int.v2", Column: "x", DependencyType: lineage.ExactCopy}
	merged := RankReaders([]Reader{goneWithMeta, liveNoMeta})
	if len(merged) != 1 || merged[0].Gone || !merged[0].PassThrough || strings.Join(merged[0].Via, ",") != "p.int.v1" {
		t.Fatalf("live-beats-gone should preserve PassThrough & Via: %+v", merged)
	}
}

func TestE6SelectStarPassThroughAndViaRemappedToProd(t *testing.T) {
	baseTarget := project.Target{Database: "dev", Schema: "int", Name: "base"}
	v1Target := project.Target{Database: "dev", Schema: "int", Name: "v1"}
	v2Target := project.Target{Database: "dev", Schema: "int", Name: "v2"}
	g := project.NewGraph([]*project.Action{
		{
			ID: "dev.int.base", Kind: project.KindView, FileName: "definitions/base.sqlx",
			Target: baseTarget, Query: "SELECT id FROM raw",
		},
		{
			ID: "dev.int.v1", Kind: project.KindView, FileName: "definitions/v1.sqlx",
			Target: v1Target, DependencyTargets: []project.Target{baseTarget},
			Query: "SELECT * FROM `dev.int.base`",
		},
		{
			ID: "dev.int.v2", Kind: project.KindView, FileName: "definitions/v2.sqlx",
			Target: v2Target, DependencyTargets: []project.Target{v1Target},
			Query: "SELECT * FROM `dev.int.v1`",
		},
		{
			ID: "dev.rpt.sla", Kind: project.KindTable, FileName: "definitions/sla.sqlx",
			Target: project.Target{Database: "dev", Schema: "rpt", Name: "sla"}, DependencyTargets: []project.Target{v2Target},
			Query: "SELECT id, status FROM `dev.int.v2`",
		},
	})
	g.DefaultDatabase, g.DefaultLocation = "dev", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "dev.int.base", FileName: "definitions/base.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	prodOf := map[string]string{
		"dev.int.base": "prod.int.base",
		"dev.int.v1":   "prod.int.v1",
		"dev.int.v2":   "prod.int.v2",
		"dev.rpt.sla":  "prod.rpt.sla",
	}
	devOf := map[string]string{
		"prod.int.v1": "dev.int.v1",
	}
	report, err := Run(context.Background(), res, g, Deps{
		ProdTarget: func(table string) string { return prodOf[table] },
		ToProd: func(table string) string {
			if d := devOf[table]; d != "" {
				return d
			}
			return table
		},
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			if table == "prod.int.base" {
				return []warehouse.Column{f("id", "INT64"), f("status", "STRING")}, nil
			}
			return nil, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("id", "INT64")}}, nil
		},
		// Dataplex already returns v1 (without PassThrough); StaticDAGReaders must enrich it!
		Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
			"prod.int.base#status": {{Table: "prod.int.v1", Column: "status", DependencyType: lineage.ExactCopy}},
		}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	col := report.AtRisk[0].Columns[0]
	if sev := ImpactSeverity(col.Change, col.Readers, col.ReadersError); sev != SeverityCritical {
		t.Fatalf("severity = %v, want SeverityCritical", sev)
	}
	byTable := map[string]Reader{}
	for _, r := range col.Readers {
		byTable[r.Table] = r
	}
	if r := byTable["prod.int.v1"]; !r.PassThrough || len(r.Via) != 0 {
		t.Errorf("prod.int.v1 should be enriched with PassThrough=true: %+v", r)
	}
	if r := byTable["prod.int.v2"]; !r.PassThrough || strings.Join(r.Via, ",") != "prod.int.v1" {
		t.Errorf("prod.int.v2 = %+v, want PassThrough=true, Via=[prod.int.v1]", r)
	}
	if r := byTable["prod.rpt.sla"]; r.PassThrough || strings.Join(r.Via, ",") != "prod.int.v1,prod.int.v2" {
		t.Errorf("prod.rpt.sla = %+v, want PassThrough=false, Via=[prod.int.v1 prod.int.v2]", r)
	}
}

type fakeViewsSource struct {
	fakeSource
	viewsCov *lineage.ViewsCoverageInfo
}

func (f *fakeViewsSource) ViewsCoverage() *lineage.ViewsCoverageInfo { return f.viewsCov }

func TestE4ViewsCoverageUpdatesLimitsAndNotChecked(t *testing.T) {
	g := graph(t, "SELECT order_id FROM src", "SELECT 1")
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}

	// 1. views status=ok removes "views without Dataplex lineage" from limits and adds scoped views limit.
	repOK, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeViewsSource{
			viewsCov: &lineage.ViewsCoverageInfo{Projects: []string{"p"}, BilledIn: []string{"dev"}, Status: "ok"},
		},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if repOK.Coverage == nil || repOK.Coverage.Views == nil || repOK.Coverage.Views.Status != "ok" {
		t.Fatalf("expected views coverage ok, got %+v", repOK.Coverage)
	}
	limitsStr := strings.Join(repOK.Coverage.Limits, "; ")
	if strings.Contains(limitsStr, "views without Dataplex lineage") {
		t.Errorf("should not list views without Dataplex lineage when views=ok: %v", repOK.Coverage.Limits)
	}
	if !strings.Contains(limitsStr, "outside views.projects") {
		t.Errorf("expected scoped views limit when views=ok: %v", repOK.Coverage.Limits)
	}
	if len(repOK.Coverage.NotChecked) != 0 {
		t.Errorf("expected empty notChecked when views=ok, got %v", repOK.Coverage.NotChecked)
	}

	// 2. views status=failed adds explicit entry to notChecked.
	repFail, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, _ string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(_ context.Context, _, _, _ string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeViewsSource{
			viewsCov: &lineage.ViewsCoverageInfo{Status: "failed"},
		},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(repFail.Coverage.NotChecked, "; "), "BigQuery view definitions without Dataplex lineage (failed") {
		t.Errorf("expected failed views in notChecked: %v", repFail.Coverage.NotChecked)
	}
}

// noLinks is Dataplex knowing of no reader.
type noLinks struct{}

func (noLinks) SearchLinks(context.Context, lineage.SearchRequest) ([]lineage.Link, error) {
	return nil, nil
}

// deniedQueries is a BigQuery where no query may run.
type deniedQueries struct{ lineage.QueryExecutor }

func (deniedQueries) DefaultProject() string { return "p" }
func (deniedQueries) StartQuery(context.Context, warehouse.QueryOptions) (warehouse.JobRef, error) {
	return warehouse.JobRef{}, &warehouse.APIError{Status: 403, Message: "Access Denied: INFORMATION_SCHEMA.VIEWS"}
}

// A view-definition scan that fails may have missed a reader, so a drop or
// deletion nobody else reads is unknown, never "Nothing to fix.".
func TestFailedViewScanIsUnknown(t *testing.T) {
	g := graph(t, "SELECT order_id FROM src", "SELECT 1")
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{
			Changed: []changes.Changed{{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}},
			Deleted: []changes.Deleted{{ID: "p.marts.old", FileName: "definitions/old.sqlx", Type: "table"}},
		}}
	tables := lineage.NewTables(func(context.Context, string, string, string) (*warehouse.Table, error) {
		return &warehouse.Table{Location: "EU"}, nil
	})
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(context.Context, string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: lineage.NewSource(noLinks{}, tables, nil, nil).WithViewDefinitions(deniedQueries{}, lineage.ViewReadersConfig{}, nil),
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AtRisk) != 2 {
		t.Fatalf("at risk = %+v, want the drop and the deletion", report.AtRisk)
	}
	for _, table := range report.AtRisk {
		if got := TableSeverity(table); got != SeverityUnknown {
			t.Errorf("%s: severity = %v, want unknown", table.Table, got)
		}
	}
	if worst, found := Worst(report); !found || worst != SeverityUnknown {
		t.Errorf("worst = %v %v, want unknown, which --fail-on unknown trips on", worst, found)
	}
	l := BuildLedger(report)
	if l.Summary != "The readers of 2 models couldn't be looked up." || ledgerVerdict(report, l) != "unknown" {
		t.Errorf("summary = %q, verdict %q", l.Summary, ledgerVerdict(report, l))
	}
	if cov := report.Coverage; cov.Lineage.Status != "ok" || cov.Views.Status != "failed" {
		t.Errorf("coverage: lineage %q, views %q, want ok and failed", cov.Lineage.Status, cov.Views.Status)
	}
}

func TestDatabricksMultiModelBranchSwapAndErrorMatchers(t *testing.T) {
	stgTarget := project.Target{Database: "main", Schema: "stg", Name: "orders"}
	fctTarget := project.Target{Database: "main", Schema: "marts", Name: "fct_orders"}
	g := project.NewGraph([]*project.Action{
		{
			ID: "main.stg.orders", Kind: project.KindTable, FileName: "models/stg_orders.sql",
			Target: stgTarget, Query: "SELECT order_id, new_col FROM main.raw.orders",
		},
		{
			ID: "main.marts.fct_orders", Kind: project.KindTable, FileName: "models/fct_orders.sql",
			Target: fctTarget, DependencyTargets: []project.Target{stgTarget},
			// Unquoted Databricks table reference
			Query: "SELECT order_id, new_col FROM main.stg.orders",
		},
	})
	g.Warehouse = project.Databricks
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "main.stg.orders", Type: "table", FileName: "models/stg_orders.sql"},
			{ID: "main.marts.fct_orders", Type: "table", FileName: "models/fct_orders.sql"},
		}},
	}
	var swappedSeen bool
	rep, err := Run(context.Background(), res, g, Deps{
		OnDemand:  true,
		Warehouse: project.Databricks,
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "BIGINT")}, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "FROM main.stg.orders") {
				return nil, &warehouse.APIError{Status: 400, Message: "[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column, variable, or function parameter with name `new_col` cannot be resolved."}
			}
			if strings.Contains(sql, "FROM main.raw.orders") && strings.Contains(sql, "AS `orders`") {
				swappedSeen = true
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "BIGINT"), f("new_col", "STRING")}}, nil
		},
		Readers: &fakeSource{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if !swappedSeen || len(rep.Unchecked) != 0 || len(rep.Safe) != 2 {
		t.Fatalf("swappedSeen=%v unchecked=%+v safe=%+v", swappedSeen, rep.Unchecked, rep.Safe)
	}

	// Spark/Databricks error matchers.
	if !missingColumn("[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column with name `discount` cannot be resolved.", "discount") {
		t.Error("missingColumn should match Databricks UNRESOLVED_COLUMN")
	}
	if !missingColumn("[FIELD_NOT_FOUND] No such struct field `zip` in `a`, `b`.", "user.zip") {
		t.Error("missingColumn should match Databricks FIELD_NOT_FOUND")
	}
	if !isTypeBreakError(&warehouse.APIError{Status: 400, Message: "[DATATYPE_MISMATCH.UNEXPECTED_INPUT_TYPE] Cannot resolve..."}) {
		t.Error("isTypeBreakError should match Databricks DATATYPE_MISMATCH")
	}
	if isTypeBreakError(&warehouse.APIError{Status: 400, Message: "[TABLE_OR_VIEW_NOT_FOUND] Table not found"}) {
		t.Error("isTypeBreakError must ignore TABLE_OR_VIEW_NOT_FOUND")
	}

	// Deleted-table entity reader stays SeverityCritical and renders DisplayName + EntityURL.
	delReport := &Report{
		Against: []string{"main"},
		AtRisk: []Table{{
			Table: "main.marts.fct_orders", Type: "table", Deleted: true,
			Readers: []Reader{{
				Table:          "dashboard:lv-2",
				DependencyType: lineage.TableOnly,
				DisplayName:    "Databricks Dashboard (Executive Revenue)",
				EntityURL:      "https://dbc-1.cloud.databricks.com/dashboardsv3/lv-2",
			}},
		}},
	}
	if sev := TableSeverity(delReport.AtRisk[0]); sev != SeverityCritical {
		t.Errorf("deleted table entity reader severity = %v, want Critical", sev)
	}
	md := Markdown(delReport)
	if !strings.Contains(md, "[Databricks Dashboard (Executive Revenue)](https://dbc-1.cloud.databricks.com/dashboardsv3/lv-2)") {
		t.Errorf("Markdown missing linked entity display name:\n%s", md)
	}

	// DisplayName with Markdown/HTML injection characters is sanitized.
	unsafeDel := &Report{
		Against: []string{"main"},
		AtRisk: []Table{{
			Table: "main.marts.fct_orders", Type: "table", Deleted: true,
			Readers: []Reader{{
				Table:          "dashboard:lv-3",
				DependencyType: lineage.TableOnly,
				DisplayName:    "Exec [Rev](https://evil.test) <img src=x>",
				EntityURL:      "https://dbc-1.cloud.databricks.com/dashboardsv3/lv-3",
			}},
		}},
	}
	unsafeMD := Markdown(unsafeDel)
	if strings.Contains(unsafeMD, "<img") || strings.Contains(unsafeMD, "](https://evil.test)") {
		t.Errorf("unsafe DisplayName not sanitized in Markdown:\n%s", unsafeMD)
	}

	// Snowflake swap uses double-quoted aliases and handles double-quoted refs + boundaries.
	sfTarget := project.Target{Database: "DB", Schema: "SCH", Name: "ORDERS"}
	gotSF, okSF := swapTableFor(project.Snowflake, `SELECT * FROM DB.SCH.ORDERS JOIN "DB"."SCH"."ORDERS" o2 ON 1=1`, sfTarget, "SELECT 1")
	if !okSF || !strings.Contains(gotSF, `AS "ORDERS"`) || strings.Contains(gotSF, "`ORDERS`") {
		t.Fatalf("Snowflake swap = %q, %v", gotSF, okSF)
	}
	if _, ok := swapTableFor(project.Databricks, "SELECT * FROM main.stg.orders_extra", stgTarget, "SELECT 1"); ok {
		t.Error("boundary check failed: matched orders_extra")
	}
	if _, ok := swapTableFor(project.Databricks, "SELECT * FROM x.main.stg.orders", stgTarget, "SELECT 1"); ok {
		t.Error("boundary check failed: matched x.main.stg.orders")
	}
}

func TestRunDisablePreOps(t *testing.T) {
	ordersTarget := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	g := project.NewGraph([]*project.Action{
		{
			ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx",
			Target: ordersTarget,
			PreOps: []string{"DELETE FROM `p.marts.orders` WHERE TRUE"},
			Query:  "SELECT order_id FROM raw",
		},
		{
			ID: "p.rpt.summary", Kind: project.KindTable, FileName: "definitions/summary.sqlx",
			Target:            project.Target{Database: "p", Schema: "rpt", Name: "summary"},
			DependencyTargets: []project.Target{ordersTarget},
			PreOps:            []string{"DELETE FROM `p.rpt.summary` WHERE TRUE"},
			Query:             "SELECT o.order_id, o.discount FROM `p.marts.orders` o",
		},
	})
	g.DefaultDatabase, g.DefaultLocation = "p", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	var seen []string
	var mu sync.Mutex
	report, err := Run(context.Background(), res, g, Deps{
		DisablePreOps: true,
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			if table == "p.marts.orders" {
				return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
			}
			return nil, nil
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			mu.Lock()
			seen = append(seen, sql)
			mu.Unlock()
			if strings.Contains(sql, "DELETE FROM") {
				return nil, &warehouse.APIError{Status: 400, Message: "unexpected pre_operations in dry run"}
			}
			if strings.Contains(sql, "o.discount") {
				return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: discount at [1:20]"}
			}
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{tableLinks: map[string][]lineage.ColumnLink{
			"p.marts.orders": {{Table: "p.rpt.summary", DependencyType: lineage.TableOnly}},
		}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Unchecked) != 0 || len(report.AtRisk) != 1 || report.AtRisk[0].Columns[0].Readers[0].Checked != CheckedReads {
		t.Fatalf("report = unchecked:%+v atRisk:%+v", report.Unchecked, report.AtRisk)
	}
	if len(seen) < 2 {
		t.Fatalf("expected candidate and reader dry runs, got %q", seen)
	}
	for _, sql := range seen {
		if strings.Contains(sql, "DELETE FROM") {
			t.Errorf("DisablePreOps dry run unexpectedly sent pre_operations: %q", sql)
		}
	}
}

// coverage.projectReaders says that the readers in the project were found by
// lineage, not that there are none, and a table that reads the column into
// two of its own counts once.
func TestProjectReadersCountsThoseFromLineage(t *testing.T) {
	orders := project.Target{Database: "p", Schema: "marts", Name: "orders"}
	g := project.NewGraph([]*project.Action{
		{ID: "p.marts.orders", Kind: project.KindTable, FileName: "definitions/orders.sqlx", Target: orders, Query: "SELECT order_id FROM raw"},
		{ID: "p.rpt.daily", Kind: project.KindTable, FileName: "definitions/daily.sqlx",
			Target:            project.Target{Database: "p", Schema: "rpt", Name: "daily"},
			DependencyTargets: []project.Target{orders},
			Query:             "SELECT SUM(discount) AS total, AVG(discount) AS mean FROM `p.marts.orders`"},
	})
	g.DefaultDatabase, g.DefaultLocation = "p", "EU"
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
		}}}
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(context.Context, string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("order_id", "INT64"), f("discount", "NUMERIC")}, nil
		},
		DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("order_id", "INT64")}}, nil
		},
		Readers: &fakeSource{columnLinks: map[string][]lineage.ColumnLink{"p.marts.orders#discount": {
			{Table: "p.rpt.daily", Column: "total", DependencyType: lineage.Other},
			{Table: "p.rpt.daily", Column: "mean", DependencyType: lineage.Other},
			{Table: "ext.bi.margin", Column: "discount", DependencyType: lineage.ExactCopy},
		}}},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := *report.Coverage.ProjectReaders, (ProjectReadersCoverage{FromLineage: 1}); got != want {
		t.Errorf("projectReaders = %+v, want %+v", got, want)
	}
	readers := report.AtRisk[0].Columns[0].Readers
	if len(readers) != 3 || OpenReaderTables(readers) != 2 {
		t.Errorf("%d readers in %d tables, want 3 in 2: %+v", len(readers), OpenReaderTables(readers), readers)
	}
}

// A reader is counted as taken from lineage or as a dry run, never as both.
func TestReadersTaken(t *testing.T) {
	const file = "definitions/a.sqlx"
	readers := []Reader{
		{Table: "p.a.linked", FilePath: file, DependencyType: lineage.Other},
		{Table: "p.a.may_read", FilePath: file, DependencyType: lineage.TableOnly},
		{Table: "p.a.dry_run", FilePath: file, DependencyType: lineage.Other, StillNamed: true},
		{Table: "p.a.settled", FilePath: file, DependencyType: lineage.Other, ProbablyUpdated: true},
		{Table: "ext.b.outside", DependencyType: lineage.Other},
	}
	dryRun := func(reader string) bool { return reader == "p.a.dry_run" }
	if got := readersTaken(readers, false, dryRun); got != 1 {
		t.Errorf("of a column: %d, want linked alone", got)
	}
	if got := readersTaken(readers, true, func(string) bool { return false }); got != 3 {
		t.Errorf("of a deleted table: %d, want the three open ones in the project", got)
	}
}
