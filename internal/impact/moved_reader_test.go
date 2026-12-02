package impact

import (
	"context"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// A branch splits cross into cross_weekly, which git calls its rename and
// which drops month, and a new cross_monthly that keeps it. perms, which
// lineage of prod runs says reads cross.month, moves to cross_monthly: it
// still names month, but no longer of cross, so it no longer reads the
// drop. report, which reads cross_weekly through a view, still does.
func TestRunSettlesAReaderTheBranchMovesOffTheChangedTable(t *testing.T) {
	g, err := dataform.ParseCompileJSON([]byte(`{"tables":[
		{"type":"view","target":{"database":"p","schema":"marts","name":"cross_weekly"},"fileName":"definitions/cross_weekly.sqlx","query":"SELECT metric, week FROM src"},
		{"type":"view","target":{"database":"p","schema":"marts","name":"cross_monthly"},"fileName":"definitions/cross_monthly.sqlx","query":"SELECT metric, month FROM src"},
		{"type":"table","target":{"database":"p","schema":"marts","name":"perms_monthly"},"fileName":"definitions/perms_monthly.sqlx",
		 "query":"SELECT metric, month FROM ` + "`p.marts.cross_monthly`" + `",
		 "dependencyTargets":[{"database":"p","schema":"marts","name":"cross_monthly"}]},
		{"type":"view","target":{"database":"p","schema":"marts","name":"v"},"fileName":"definitions/v.sqlx",
		 "query":"SELECT * FROM ` + "`p.marts.cross_weekly`" + `",
		 "dependencyTargets":[{"database":"p","schema":"marts","name":"cross_weekly"}]},
		{"type":"table","target":{"database":"p","schema":"marts","name":"report"},"fileName":"definitions/report.sqlx",
		 "query":"SELECT metric, month FROM ` + "`p.marts.v`" + `",
		 "dependencyTargets":[{"database":"p","schema":"marts","name":"v"}]}
	],"projectConfig":{"defaultDatabase":"p","defaultLocation":"EU"}}`))
	if err != nil {
		t.Fatal(err)
	}
	res := &changes.Result{
		BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{
			Changed: []changes.Changed{
				{ID: "p.marts.cross_weekly", FileName: "definitions/cross_weekly.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonNew},
					RenamedFrom: "p.marts.cross", RenamedFromFile: "definitions/cross.sqlx", Similarity: 81},
				{ID: "p.marts.cross_monthly", FileName: "definitions/cross_monthly.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonNew}},
				{ID: "p.marts.perms_monthly", FileName: "definitions/perms_monthly.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonNew},
					RenamedFrom: "p.marts.perms", RenamedFromFile: "definitions/perms.sqlx", Similarity: 94},
				{ID: "p.marts.v", FileName: "definitions/v.sqlx", Type: "view", Reasons: []changes.Reason{changes.ReasonNew}},
				{ID: "p.marts.report", FileName: "definitions/report.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}},
			},
			Deleted: []changes.Deleted{
				{ID: "p.marts.cross", FileName: "definitions/cross.sqlx", Type: "view", RenamedTo: "p.marts.cross_weekly"},
				{ID: "p.marts.perms", FileName: "definitions/perms.sqlx", Type: "table", RenamedTo: "p.marts.perms_monthly"},
			},
		},
	}
	monthly := []warehouse.Column{f("metric", "STRING"), f("month", "DATE")}
	prod := map[string][]warehouse.Column{"p.marts.cross": monthly, "p.marts.perms": monthly, "p.marts.report": monthly}
	src := &fakeSource{columnLinks: map[string][]lineage.ColumnLink{
		"p.marts.cross#month": {
			{Table: "p.marts.perms", Column: "month", DependencyType: lineage.Other},
			{Table: "p.marts.report", Column: "month", DependencyType: lineage.Other},
		},
	}}
	deps := Deps{
		Schema: func(_ context.Context, table string) ([]warehouse.Column, error) { return prod[table], nil },
		DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
			if strings.Contains(sql, "week") {
				return &warehouse.Check{Schema: []warehouse.Column{f("metric", "STRING"), f("week", "DATE")}}, nil
			}
			return &warehouse.Check{Schema: monthly}, nil
		},
		Readers: src,
	}
	report, err := Run(context.Background(), res, g, deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	var month *Column
	for i := range report.AtRisk {
		if at := &report.AtRisk[i]; at.Table == "p.marts.cross_weekly" && len(at.Columns) == 1 && at.Columns[0].Column == "month" {
			month = &at.Columns[0]
		}
	}
	if month == nil {
		t.Fatalf("no drop of month from cross_weekly in %+v", report.AtRisk)
	}
	readers := map[string]Reader{}
	for _, r := range month.Readers {
		readers[r.Table] = r
	}
	if r := readers["p.marts.perms_monthly"]; !r.ProbablyUpdated || r.StillNamed || ReaderNote(r) != "renamed here, probably updated" {
		t.Errorf("perms_monthly %+v (%q): it reads month of cross_monthly now", r, ReaderNote(r))
	}
	if r := readers["p.marts.report"]; !r.StillNamed || r.ProbablyUpdated {
		t.Errorf("report %+v: it still reads cross_weekly, through v", r)
	}
}
