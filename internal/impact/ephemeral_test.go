package impact

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// ephemeralGraph is p.stg.orders read by the dbt ephemeral model e with sql,
// e by the ephemeral model e2, and e2 by the table p.marts.child, whose
// compiled SQL has both inlined and ends in last.
func ephemeralGraph(sql, last string) *project.Graph {
	target := func(schema, name string) project.Target {
		return project.Target{Database: "p", Schema: schema, Name: name}
	}
	const e2 = "select * from __dbt__cte__e"
	return project.NewGraph([]*project.Action{
		{ID: "p.stg.orders", Target: target("stg", "orders"), Kind: project.KindTable, FileName: "orders.sql", Query: "select order_id, order_date from `p.raw.orders`"},
		{ID: "p.stg.e", Target: target("stg", "e"), Kind: project.KindEphemeral, FileName: "e.sql", DependencyTargets: []project.Target{target("stg", "orders")}, Query: sql},
		{ID: "p.stg.e2", Target: target("stg", "e2"), Kind: project.KindEphemeral, FileName: "e2.sql", DependencyTargets: []project.Target{target("stg", "e")},
			Query: "with __dbt__cte__e as (" + sql + ") " + e2},
		{ID: "p.marts.child", Target: target("marts", "child"), Kind: project.KindTable, FileName: "child.sql", DependencyTargets: []project.Target{target("stg", "e2"), target("stg", "e")},
			Query: "with __dbt__cte__e as (" + sql + "), __dbt__cte__e2 as (" + e2 + ") " + last},
	})
}

func TestDirectMentionCandidatesLooksThroughEphemeralModels(t *testing.T) {
	g := ephemeralGraph("select order_id, upper(status) as s from `p.stg.orders`", "select s from __dbt__cte__e2")
	if got := DirectMentionCandidates(g, "p.stg.orders", "status"); !slices.Equal(got, []string{"p.marts.child"}) {
		t.Errorf("status: %v, want the table the ephemeral models are inlined into", got)
	}
	if got := DirectMentionCandidates(g, "p.stg.orders", "customer_id"); len(got) != 0 {
		t.Errorf("customer_id: %v, want none", got)
	}
}

// The other tables an inlined model reads are known too: a SELECT * of one
// isn't of the changed table.
func TestStaticDAGReadersKnowsEphemeralModelsTables(t *testing.T) {
	target := func(name string) project.Target { return project.Target{Database: "p", Schema: "stg", Name: name} }
	g := project.NewGraph([]*project.Action{
		{ID: "p.stg.orders", Target: target("orders"), Kind: project.KindTable, Query: "select 1 as order_id"},
		{ID: "p.stg.customers", Target: target("customers"), Kind: project.KindTable, Query: "select 1 as customer_id"},
		{ID: "p.stg.e", Target: target("e"), Kind: project.KindEphemeral, DependencyTargets: []project.Target{target("customers")}, Query: "select * from `p.stg.customers`"},
		{ID: "p.stg.child", Target: target("child"), Kind: project.KindTable, DependencyTargets: []project.Target{target("orders"), target("e")},
			Query: "with __dbt__cte__e as (select * from `p.stg.customers`) select e.*, o.order_id from __dbt__cte__e e join `p.stg.orders` o using (customer_id)"},
	})
	if links := StaticDAGReaders(g, "p.stg.orders", "status"); len(links) != 0 {
		t.Errorf("links = %+v, want none", links)
	}
}

// A dropped column read through ephemeral models is reported against the
// table that is built, never the models that aren't.
func TestDroppedColumnReadThroughAnEphemeralModel(t *testing.T) {
	missing := errors.New("Unrecognized name: status at [1:2]")
	for _, c := range []struct {
		name, sql, last string
		dryRun          error
		want            Severity
		readers         string
	}{
		{"reads it", "select order_id, upper(status) as s from `p.stg.orders`", "select s from __dbt__cte__e2", missing, SeverityCritical, "p.marts.child"},
		{"a dry run clears it", "select order_id, 'x' as status from `p.stg.orders`", "select status from __dbt__cte__e2", nil, SeverityLow, ""},
		{"SELECT * it doesn't use", "select * from `p.stg.orders`", "select order_id from __dbt__cte__e2", nil, SeverityLow, ""},
		{"SELECT * it uses", "select * from `p.stg.orders`", "select status from __dbt__cte__e2", missing, SeverityCritical, "p.marts.child"},
		{"SELECT * all the way", "select * from `p.stg.orders`", "select * from __dbt__cte__e2", nil, SeverityCritical, "p.marts.child"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := &changes.Result{HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234",
				Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.stg.orders", Type: "table", FileName: "orders.sql"}}}}
			branch := []warehouse.Column{{Name: "order_id", Type: "INT64"}, {Name: "order_date", Type: "DATE"}}
			report, err := Run(context.Background(), res, ephemeralGraph(c.sql, c.last), Deps{
				Schema: func(context.Context, string) ([]warehouse.Column, error) {
					return append([]warehouse.Column{{Name: "status", Type: "STRING"}}, branch...), nil
				},
				DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
					if strings.Contains(sql, "__dbt__cte__") && c.dryRun != nil {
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
			var readers []string
			for _, r := range col.Readers {
				readers = append(readers, r.Table)
			}
			if got := ImpactSeverity(col.Change, col.Readers, col.ReadersError); got != c.want || strings.Join(readers, " ") != c.readers {
				t.Errorf("severity %v readers %v, want %v %q", got, readers, c.want, c.readers)
			}
		})
	}
}
