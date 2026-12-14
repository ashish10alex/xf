package impact

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func edge(parent, column, child, childColumn, kind string) lineage.CompiledEdge {
	return lineage.CompiledEdge{Parent: parent, ParentColumn: column, Child: child, ChildColumn: childColumn, Kind: kind}
}

func TestWithCompiled(t *testing.T) {
	lin := &lineage.Compiled{Edges: []lineage.CompiledEdge{
		edge("p.orders", "Status", "p.copies", "status", "copy"),
		edge("p.orders", "status", "p.copies", "n", "scan"), // it builds one: the scan adds nothing
		edge("p.orders", "status", "p.filters", "id", "scan"),
		edge("p.orders", "status", "p.filters", "n", "scan"),
		edge("p.orders", "status", "p.orders", "status", "copy"), // incremental
		edge("p.star", "status", "p.after_star", "s", "mod"),
		edge("p.star", "status", "p.copies", "t", "copy"),
		edge("p.orders", "info", "p.reads_struct", "x", "mod"),
	}}
	star := lineage.ColumnLink{Table: "p.star", Column: "status", DependencyType: lineage.ExactCopy, PassThrough: true}
	names := func(ls []lineage.ColumnLink) string {
		var out []string
		for _, l := range ls {
			s := strings.TrimPrefix(l.Table, "p.") + "." + l.Column + "=" + string(l.DependencyType)
			if len(l.Via) > 0 {
				s += " via " + strings.Join(l.Via, ">")
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		name, table, column string
		links               []lineage.ColumnLink
		renamed             map[string]string
		want                string
	}{
		{"its readers", "p.orders", "status", nil, nil, "copies.status=EXACT_COPY, filters.=OTHER"},
		{"a guess gives way", "p.orders", "status", []lineage.ColumnLink{{Table: "p.filters", DependencyType: lineage.TableOnly}}, nil, "copies.status=EXACT_COPY, filters.=OTHER"},
		{"a sure link stays", "p.orders", "status", []lineage.ColumnLink{{Table: "p.filters", DependencyType: lineage.Other}, {Table: "p.copies", DependencyType: lineage.Other}}, nil, "filters.=OTHER, copies.=OTHER"},
		{"one it lacks stays", "p.orders", "other", []lineage.ColumnLink{{Table: "p.pivots", DependencyType: lineage.TableOnly}}, nil, "pivots.=TABLE_ONLY"},
		{"through a SELECT *", "p.orders", "status", []lineage.ColumnLink{star}, nil,
			"star.status=EXACT_COPY, after_star.s=OTHER via p.star, copies.t=EXACT_COPY via p.star, filters.=OTHER"},
		{"a renamed table", "p.orders_v2", "status", nil, map[string]string{"p.orders": "p.orders_v2"}, "copies.status=EXACT_COPY, filters.=OTHER"},
		{"a renamed reader it knows", "p.orders", "status", []lineage.ColumnLink{{Table: "p.copies_v2", DependencyType: lineage.Other}}, map[string]string{"p.copies": "p.copies_v2"}, "copies_v2.=OTHER, filters.=OTHER"},
		// dbt doesn't say which field
		{"a nested field", "p.orders", "info.zip", nil, nil, "reads_struct.=TABLE_ONLY"},
		{"a deleted table", "p.orders", "", nil, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := names(withCompiled(c.links, lin, c.table, c.column, c.renamed)); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	if got := withCompiled([]lineage.ColumnLink{star}, nil, "p.orders", "status", nil); !slices.EqualFunc(got, []lineage.ColumnLink{star}, func(a, b lineage.ColumnLink) bool { return a.Table == b.Table }) {
		t.Errorf("without lineage: %+v", got)
	}
}

// A reader xf alone reports only when a dry run proves it, here through an
// ephemeral model: dbt's lineage has it either way.
func TestRunReportsCompiledReaders(t *testing.T) {
	lin := &lineage.Compiled{Edges: []lineage.CompiledEdge{edge("p.stg.orders", "status", "p.marts.child", "s", "mod")}}
	missing := errors.New("Unrecognized name: status at [1:2]")
	branch := []warehouse.Column{{Name: "order_id", Type: "INT64"}, {Name: "order_date", Type: "DATE"}}
	prod := append([]warehouse.Column{{Name: "status", Type: "STRING"}}, branch...)
	for _, c := range []struct {
		name            string
		compiled        func(context.Context) (*lineage.Compiled, error)
		dryRun          error
		onDemand        bool
		same            bool // the branch drops nothing
		want            Severity
		checked, status string
		warning         string
	}{
		{name: "off", want: SeverityLow},
		{name: "proven", compiled: func(context.Context) (*lineage.Compiled, error) { return lin, nil }, dryRun: missing, want: SeverityCritical, checked: CheckedReads, status: "ok"},
		// TO_JSON_STRING(row) is a read to dbt
		{name: "cleared", compiled: func(context.Context) (*lineage.Compiled, error) { return lin, nil }, want: SeverityLow, checked: CheckedClear, status: "ok"},
		{name: "no telling", compiled: func(context.Context) (*lineage.Compiled, error) { return lin, nil }, dryRun: errors.New("backend error"), want: SeverityCritical, status: "ok"},
		{name: "no dry runs of readers", compiled: func(context.Context) (*lineage.Compiled, error) { return lin, nil }, onDemand: true, want: SeverityCritical, status: "ok"},
		{name: "partial", compiled: func(context.Context) (*lineage.Compiled, error) {
			return &lineage.Compiled{Edges: lin.Edges, Warning: "no lineage for 2 models"}, nil
		}, dryRun: missing, want: SeverityCritical, checked: CheckedReads, status: "partial", warning: "no lineage for 2 models"},
		{name: "failed", compiled: func(context.Context) (*lineage.Compiled, error) { return nil, errors.New("needs dbt v2") }, want: SeverityLow, status: "failed", warning: "needs dbt v2"},
		{name: "not asked", compiled: func(context.Context) (*lineage.Compiled, error) { return nil, errors.New("asked") }, same: true, want: -1, status: "skipped"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// As dbt has it: child depends on the ephemeral model e, and
			// its SQL has e's inlined
			target := func(schema, name string) project.Target {
				return project.Target{Database: "p", Schema: schema, Name: name}
			}
			const e = "select order_id, upper(status) as s from `p.stg.orders`"
			g := project.NewGraph([]*project.Action{
				{ID: "p.stg.orders", Target: target("stg", "orders"), Kind: project.KindTable, FileName: "orders.sql", Query: "select order_id, order_date from `p.raw.orders`"},
				{ID: "p.stg.e", Target: target("stg", "e"), Kind: project.KindEphemeral, FileName: "e.sql", DependencyTargets: []project.Target{target("stg", "orders")}, Query: e},
				{ID: "p.marts.child", Target: target("marts", "child"), Kind: project.KindTable, FileName: "child.sql", DependencyTargets: []project.Target{target("stg", "e")},
					Query: "with __dbt__cte__e as (" + e + ") select s from __dbt__cte__e"},
			})
			res := &changes.Result{HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234",
				Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.stg.orders", Type: "table", FileName: "orders.sql"}}}}
			report, err := Run(context.Background(), res, g, Deps{
				Schema: func(context.Context, string) ([]warehouse.Column, error) {
					if c.same {
						return branch, nil
					}
					return prod, nil
				},
				DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
					if strings.Contains(sql, "__dbt__cte__e") && c.dryRun != nil {
						return nil, c.dryRun
					}
					return &warehouse.Check{Schema: branch}, nil
				},
				Readers: emptyReaders{}, OnDemand: c.onDemand, Compiled: c.compiled,
			}, func(Progress) {})
			if err != nil {
				t.Fatal(err)
			}
			status := ""
			if cov := report.Coverage.CompiledLineage; cov != nil {
				status = cov.Status
			}
			if status != c.status || !strings.Contains(strings.Join(report.Warnings, "\n"), c.warning) || (c.warning == "") != (len(report.Warnings) == 0) {
				t.Errorf("status %q, warnings %q", status, report.Warnings)
			}
			if c.same {
				return
			}
			col := report.AtRisk[0].Columns[0]
			checked := ""
			for _, r := range col.Readers {
				if r.Table == "p.marts.child" {
					checked = r.Checked
					if !r.Compiled {
						t.Errorf("reader %+v isn't marked as compiled lineage's", r)
					}
				}
			}
			if got := ImpactSeverity(col.Change, col.Readers, col.ReadersError); got != c.want || checked != c.checked {
				t.Errorf("severity %v checked %q, want %v %q\nreaders %+v", got, checked, c.want, c.checked, col.Readers)
			}
		})
	}
}
