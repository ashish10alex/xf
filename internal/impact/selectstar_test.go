package impact

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// starGraph is p.stg.orders, whose status column is in question, another
// table, and p.marts.child, a kind that reads both with sql.
func starGraph(kind project.ActionKind, sql string) *project.Graph {
	target := func(schema, name string) project.Target {
		return project.Target{Database: "p", Schema: schema, Name: name}
	}
	orders, customers := target("stg", "orders"), target("stg", "customers")
	return project.NewGraph([]*project.Action{
		{ID: "p.stg.orders", Target: orders, Kind: project.KindTable, FileName: "orders.sql", Query: "select order_id, order_date from `p.raw.orders`"},
		{ID: "p.stg.customers", Target: customers, Kind: project.KindTable, FileName: "customers.sql", Query: "select customer_id from `p.raw.customers`"},
		{ID: "p.marts.child", Target: target("marts", "child"), Kind: kind, FileName: "child.sql",
			DependencyTargets: []project.Target{orders, customers}, Query: sql},
	})
}

// A SELECT * only reads a column its FROM hands it: through CTEs and
// subqueries down to the changed table, and not from a list that leaves the
// column out, or from another table.
func TestStaticDAGReadersFollowsSelectStarToItsSource(t *testing.T) {
	const none = lineage.DependencyType("")
	for _, c := range []struct {
		name, sql string
		want      lineage.DependencyType
	}{
		// The column isn't handed on, and nothing names it
		{"final CTE with a list", "with o as (select * from `p.stg.orders`), final as (select order_id from o) select * from final", none},
		{"dbt's ephemeral wrapper", "with __dbt__cte__x as (select 1 as a)\n--EPHEMERAL-SELECT-WRAPPER-START\nselect * from (\nselect order_id from `p.stg.orders`\n--EPHEMERAL-SELECT-WRAPPER-END\n)", none},
		{"alias.* of a final CTE", "with final as (select order_id from `p.stg.orders`) select f.* from final as f", none},
		{"star of another table", "select c.*, o.order_id from `p.stg.customers` c join `p.stg.orders` o on o.customer_id = c.customer_id", none},
		{"star of another table, parts quoted", "select c.*, o.order_id from `p`.`stg`.`customers` c join `p`.`stg`.`orders` o using (customer_id)", none},
		{"pivot of a list", "select * from (select customer_id, kind from `p.stg.orders`) pivot (count(*) for kind in ('a', 'b'))", none},
		{"nested WITH", "select * from (with x as (select order_id from `p.stg.orders`) select * from x)", none},
		{"union of lists", "with u as (select order_id from `p.stg.orders` union all select customer_id from `p.stg.customers`) select * from u", none},
		{"named only in a string", "with final as (select order_id, 'status' as k from `p.stg.orders`) select * from final", none},

		// Something names it, so it may be read: a dry run tells
		{"final CTE lists it", "with final as (select order_id, status from `p.stg.orders`) select * from final", lineage.TableOnly},
		{"final CTE renames it", "with final as (select order_id, status as s from `p.stg.orders`) select * from final", lineage.TableOnly},
		{"final CTE filters on it", "with final as (select order_id from `p.stg.orders` where status = 'x') select * from final", lineage.TableOnly},
		{"EXCEPT inside a CTE", "with o as (select * except (status) from `p.stg.orders`) select * from o", lineage.TableOnly},
		{"EXCEPT of another table's", "select c.* except (status), o.order_id from `p.stg.customers` c join `p.stg.orders` o using (customer_id)", lineage.TableOnly},
		// Dropping it leaves the union's sides with different column counts
		{"star into a union", "with u as (select * from `p.stg.orders` union all select 1, 2, 'x'), final as (select order_id from u) select * from final", lineage.TableOnly},

		// Handed on all the way
		{"plain star", "select * from `p.stg.orders`", lineage.ExactCopy},
		{"star through CTEs", "with o as (select * from `p.stg.orders`), final as (select * from o) select * from final", lineage.ExactCopy},
		{"alias.* through a CTE", "with final as (select o.*, 1 as x from `p.stg.orders` as o) select * from final", lineage.ExactCopy},
		{"star of a join", "with c as (select customer_id from `p.stg.customers`) select * from c join `p.stg.orders` using (customer_id)", lineage.ExactCopy},
		{"star of a comma join", "select * from `p.stg.customers`, `p.stg.orders`", lineage.ExactCopy},
		{"star of a subquery", "select * from (select * from `p.stg.orders`) as o", lineage.ExactCopy},
		{"star of a parenthesised union", "select * from ((select * from `p.stg.orders`) union all (select * from `p.stg.orders`))", lineage.ExactCopy},
		{"a CTE named like the table", "with orders as (select * from `p.stg.orders`) select * from orders", lineage.ExactCopy},
		{"REPLACE", "select * replace (upper(status) as status) from `p.stg.orders`", lineage.ExactCopy},
		// No telling, so it counts
		{"a table xf doesn't know", "select * from orders_elsewhere", lineage.ExactCopy},
		{"an unknown alias", "select z.* from `p.stg.customers` c", lineage.ExactCopy},
		{"a table function", "select * from unnest([1]) as x", lineage.ExactCopy},
		{"a parenthesised join", "select * from (`p.stg.orders` o join `p.stg.customers` c using (customer_id))", lineage.ExactCopy},
		{"no FROM", "select *", lineage.ExactCopy},

		{"EXCEPT names it", "select * except (status) from `p.stg.orders`", lineage.Other},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := none
			for _, l := range StaticDAGReaders(starGraph(project.KindTable, c.sql), "p.stg.orders", "status") {
				if l.Table == "p.marts.child" {
					got = l.DependencyType
				}
			}
			if got != c.want {
				t.Errorf("read as %q, want %q\n%s", got, c.want, c.sql)
			}
		})
	}
}

// A chain of CTEs that each read the one before twice is walked once each.
func TestStaticDAGReadersIsLinearInCTEs(t *testing.T) {
	var b strings.Builder
	b.WriteString("with c0 as (select order_id from `p.stg.orders`)")
	prev := "c0"
	for i := range 60 {
		name := "c" + strings.Repeat("x", i+1)
		b.WriteString(", " + name + " as (select a.*, b.* from " + prev + " a join " + prev + " b using (order_id))")
		prev = name
	}
	b.WriteString(" select * from " + prev)
	if links := StaticDAGReaders(starGraph(project.KindTable, b.String()), "p.stg.orders", "status"); len(links) != 0 {
		t.Errorf("links = %+v, want none", links)
	}
}

// What the report says of a dropped column, whose readers' SQL fails a dry
// run as BigQuery would.
func TestDroppedColumnReadBySelectStarOfACTE(t *testing.T) {
	const final = "with o as (select * from `p.stg.orders`), final as (%) select * from final"
	for _, c := range []struct {
		name, list string
		kind       project.ActionKind
		dryRun     error
		want       Severity
		checked    string
	}{
		{"doesn't name it", "select order_id from o", project.KindTable, nil, SeverityLow, ""},
		{"another's status", "select order_id, 'x' as status from o", project.KindTable, nil, SeverityLow, CheckedClear},
		{"a view, another's status", "select order_id, 'x' as status from o", project.KindView, nil, SeverityLow, CheckedClear},
		{"reads it", "select order_id, status from o", project.KindTable, errors.New("Unrecognized name: status at [1:2]"), SeverityCritical, CheckedReads},
		{"no telling", "select order_id, status from o", project.KindTable, errors.New("backend error"), SeverityCritical, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := starGraph(c.kind, strings.Replace(final, "%", c.list, 1))
			res := &changes.Result{HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234",
				Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.stg.orders", Type: "table", FileName: "orders.sql"}}}}
			branch := []warehouse.Column{{Name: "order_id", Type: "INT64"}, {Name: "order_date", Type: "DATE"}}
			report, err := Run(context.Background(), res, g, Deps{
				Schema: func(context.Context, string) ([]warehouse.Column, error) {
					return append([]warehouse.Column{{Name: "status", Type: "STRING"}}, branch...), nil
				},
				DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
					if strings.Contains(sql, "final") && c.dryRun != nil {
						return nil, c.dryRun
					}
					return &warehouse.Check{Schema: branch}, nil
				},
				Readers: emptyReaders{},
			}, func(Progress) {})
			if err != nil {
				t.Fatal(err)
			}
			col := report.AtRisk[0].Columns[0]
			checked := ""
			if len(col.Readers) > 0 {
				checked = col.Readers[0].Checked
			}
			if got := ImpactSeverity(col.Change, col.Readers, col.ReadersError); got != c.want || checked != c.checked {
				t.Errorf("severity %v checked %q, want %v %q\nreaders %+v", got, checked, c.want, c.checked, col.Readers)
			}
			if checked == CheckedReads && col.Readers[0].DependencyType != lineage.Other {
				t.Errorf("a proven reader is %q, want %q", col.Readers[0].DependencyType, lineage.Other)
			}
		})
	}
}
