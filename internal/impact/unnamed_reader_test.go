package impact

import (
	"context"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// changedReader runs a check of a branch that drops discount from orders and
// changes daily, which reads it. dryRun answers for daily's own SQL: swapped
// says orders is read as the branch builds it, else from its prod table.
func changedReader(t *testing.T, daily project.Action, reason changes.Reason, readers Readers, dryRun func(sql string, swapped bool) ([]warehouse.Column, error)) *Report {
	t.Helper()
	target := func(name string) project.Target {
		return project.Target{Database: "p", Schema: "marts", Name: name}
	}
	orders, customers := target("orders"), target("customers")
	const ordersSQL = "SELECT order_id, amount FROM src"
	daily.ID, daily.Target, daily.FileName = "p.marts.daily", target("daily"), "definitions/daily.sqlx"
	if daily.DependencyTargets == nil {
		daily.DependencyTargets = []project.Target{orders, customers}
	}
	g := project.NewGraph([]*project.Action{
		{ID: orders.ID(), Target: orders, Kind: project.KindTable, FileName: "definitions/orders.sqlx", Query: ordersSQL},
		{ID: customers.ID(), Target: customers, Kind: project.KindTable, FileName: "definitions/customers.sqlx", Query: "SELECT 1 AS customer_id"},
		&daily,
	})
	g.DefaultDatabase, g.Warehouse = "p", project.BigQuery
	branch := []warehouse.Column{f("order_id", "INT64"), f("amount", "FLOAT")}
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{
			{ID: orders.ID(), FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
			{ID: daily.ID, FileName: daily.FileName, Type: "view", Reasons: []changes.Reason{reason}},
		}}}
	report, err := Run(context.Background(), res, g, Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) {
			if table == "p.marts.orders" {
				return append([]warehouse.Column{f("discount", "NUMERIC")}, branch...), nil
			}
			return nil, nil // daily's own row isn't what these test
		},
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if sql == ordersSQL {
				return &warehouse.Check{Schema: branch}, nil
			}
			cols, err := dryRun(sql, strings.Contains(sql, ordersSQL))
			if err != nil {
				return nil, err
			}
			return &warehouse.Check{Schema: cols}, nil
		},
		Readers: readers,
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.AtRisk) != 1 || len(report.AtRisk[0].Columns) != 1 || report.AtRisk[0].Columns[0].Column != "discount" {
		t.Fatalf("at risk = %+v, want the drop of discount", report.AtRisk)
	}
	return report
}

// A reader the branch changes that doesn't name a dropped column may still
// take it, through a SELECT *: it is settled only when its output loses
// nothing.
func TestChangedReaderOfAnUnnamedColumn(t *testing.T) {
	kept := []warehouse.Column{f("order_id", "INT64"), f("amount", "FLOAT")}
	all := append([]warehouse.Column{f("discount", "NUMERIC")}, kept...)
	for _, tc := range []struct {
		name, sql       string
		reason          changes.Reason
		control, branch []warehouse.Column
		want            Severity
		checked, note   string
	}{
		{"SELECT *", "SELECT * FROM `p.marts.orders` WHERE amount > 0", changes.ReasonSQL, all, kept,
			SeverityCritical, "", "SELECT * pass-through, changed here"},
		{"SELECT * and another column", "SELECT *, 1 AS one FROM `p.marts.orders`", changes.ReasonSQL, all, kept,
			SeverityCritical, "", "SELECT * pass-through, changed here"},
		{"SELECT * and the column anew", "SELECT *, amount AS discount FROM `p.marts.orders`", changes.ReasonSQL, nil, all,
			SeverityLow, CheckedClear, "no longer reads it (dry run passes)"},
		{"SELECT * of a table xf doesn't know", "WITH o AS (SELECT order_id FROM `p.marts.orders`) SELECT discount AS d, x.* FROM `q.a.b` x JOIN o USING (order_id)", changes.ReasonSQL, kept, kept,
			SeverityLow, CheckedClear, "no longer reads it (dry run passes)"},
		// A new model never had the column
		{"new SELECT *", "SELECT * FROM `p.marts.orders`", changes.ReasonNew, all, kept, SeverityLow, "", "probably updated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := changedReader(t, project.Action{Kind: project.KindView, Query: tc.sql}, tc.reason, emptyReaders{}, func(_ string, swapped bool) ([]warehouse.Column, error) {
				if swapped {
					return tc.branch, nil
				}
				return tc.control, nil
			})
			col := report.AtRisk[0].Columns[0]
			if got := ImpactSeverity(col.Change, col.Readers, col.ReadersError); got != tc.want {
				t.Errorf("severity = %v, want %v\nreaders %+v", got, tc.want, col.Readers)
			}
			if len(col.Readers) == 1 && (col.Readers[0].Checked != tc.checked || ReaderNote(col.Readers[0]) != tc.note) {
				t.Errorf("checked %q, note %q, want %q, %q", col.Readers[0].Checked, ReaderNote(col.Readers[0]), tc.checked, tc.note)
			}
		})
	}
}

// The full rebuild of an incremental reader can pass while its incremental
// run still reads the dropped column.
func TestDroppedColumnReadOnlyByTheIncrementalRun(t *testing.T) {
	const (
		rebuild = "SELECT order_id, amount AS discount FROM `p.marts.orders`"
		self    = " WHERE order_id > (SELECT MAX(order_id) FROM `p.marts.daily`)"
	)
	unrecognized := &warehouse.APIError{Status: 400, Message: "Unrecognized name: discount at [1:8]"}
	notBuilt := &warehouse.APIError{Status: 404, Message: "Not found: Table p:marts.daily was not found in location EU"}
	for _, tc := range []struct {
		name, incremental string
		postOps           []string
		err               error // of the incremental run
		want              Severity
		checked           string
	}{
		{"reads it", "SELECT order_id, discount FROM `p.marts.orders`" + self, nil, unrecognized, SeverityCritical, CheckedReads},
		{"only names it", rebuild + self, nil, nil, SeverityLow, CheckedClear},
		{"only names it, own table not built", rebuild + self, nil, notBuilt, SeverityLow, CheckedClear},
		{"filters on it, own table not built", rebuild + " WHERE discount > (SELECT MAX(discount) FROM `p.marts.daily`)", nil, notBuilt, SeverityCritical, ""},
		{"reads it in a post_operation", rebuild + self, []string{"INSERT INTO log SELECT discount FROM `p.marts.orders`"}, nil, SeverityCritical, ""},
		{"names its own in a post_operation", rebuild + self, []string{"ALTER TABLE `p.marts.daily` ALTER COLUMN discount DROP NOT NULL"}, nil, SeverityLow, CheckedClear},
	} {
		t.Run(tc.name, func(t *testing.T) {
			daily := project.Action{Kind: project.KindIncremental, Query: rebuild, IncrementalQuery: tc.incremental, IncrementalPostOps: tc.postOps}
			readers := &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
				"p.marts.orders#discount": {{Table: "p.marts.daily", Column: "discount", DependencyType: lineage.Other}},
			}}
			report := changedReader(t, daily, changes.ReasonSQL, readers, func(sql string, swapped bool) ([]warehouse.Column, error) {
				if swapped && strings.Contains(sql, "p.marts.daily") && tc.err != nil {
					return nil, tc.err
				}
				return []warehouse.Column{f("order_id", "INT64"), f("discount", "FLOAT")}, nil
			})
			col := report.AtRisk[0].Columns[0]
			checked := ""
			if len(col.Readers) > 0 {
				checked = col.Readers[0].Checked
			}
			if got := ImpactSeverity(col.Change, col.Readers, col.ReadersError); got != tc.want || checked != tc.checked {
				t.Errorf("severity %v, checked %q, want %v, %q\nreaders %+v", got, checked, tc.want, tc.checked, col.Readers)
			}
		})
	}
}

func TestReadsWholeStruct(t *testing.T) {
	for sql, want := range map[string]bool{
		"SELECT address FROM o":                                 true,
		"SELECT o.address FROM o":                               true,
		"SELECT o.`Address` AS a FROM o":                        true,
		"SELECT address.* FROM o":                               true,
		"SELECT address.geo FROM o":                             true,
		"SELECT address.city FROM o":                            false,
		"SELECT address.geo.lat FROM o":                         false,
		"SELECT address.geo.zip FROM o":                         false, // named in full, which Mentions sees
		"SELECT * EXCEPT (address) FROM o":                      false,
		"SELECT STRUCT(city) AS address FROM o":                 false,
		"SELECT 'address' AS k, order_id FROM o -- the address": false,
	} {
		if got := readsWholeStruct(sql, "address.geo.zip"); got != want {
			t.Errorf("readsWholeStruct(%q) = %v, want %v", sql, got, want)
		}
	}
}

func TestHasColumns(t *testing.T) {
	address := func(fields ...warehouse.Column) []warehouse.Column {
		return []warehouse.Column{{Name: "address", Type: "RECORD", Fields: fields}}
	}
	whole, less := address(f("city", "STRING"), f("zip", "STRING")), address(f("City", "STRING"))
	if hasColumns(less, whole) || !hasColumns(whole, less) {
		t.Error("a STRUCT that loses a field loses a column")
	}
	if !hasColumn(whole, "address.zip") || hasColumn(less, "address.zip") {
		t.Error("hasColumn of a nested field")
	}
}

// Dynamic SQL is in a string, where a name counts.
func TestChangedReaderNamingAColumnInDynamicSQL(t *testing.T) {
	for sql, want := range map[string]bool{
		"EXECUTE IMMEDIATE 'SELECT discount FROM `p.marts.orders`'": true,
		"EXECUTE IMMEDIATE 'SELECT amount FROM `p.marts.orders`'":   false,
		"SELECT 'discount' AS kind FROM `p.marts.orders`":           false,
	} {
		if got := mentionsDynamic(sql, "discount"); got != want {
			t.Errorf("mentionsDynamic(%q) = %v, want %v", sql, got, want)
		}
	}
}
