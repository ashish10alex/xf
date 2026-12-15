package project

import (
	"strings"
	"testing"
)

func TestStripSQL(t *testing.T) {
	// Comments are stripped while raw/raw-bytes and triple-quoted strings terminate properly.
	for _, tc := range []struct {
		name  string
		sql   string
		opts  StripOptions
		has   []string
		lacks []string
	}{
		{
			name:  "comments only keeps strings",
			sql:   "SELECT '--keep', r'a\\', rb'b\\', br'c\\', '''--keep2''' FROM `p.d.t` -- drop\n# drop2\n/* drop3 */",
			opts:  StripOptions{},
			has:   []string{"--keep", "--keep2", "`p.d.t`"},
			lacks: []string{"drop", "drop2", "drop3"},
		},
		{
			name:  "raw bytes literal does not swallow following columns",
			sql:   `SELECT rb'\', br'\', r'\', discount FROM "marts"."orders"`,
			opts:  StripOptions{BlankSingleStrings: true},
			has:   []string{"discount", `"marts"."orders"`},
			lacks: []string{`\`},
		},
		{
			name:  "blank single and double strings keeps backticks",
			sql:   "SELECT 'event_date', \"event_date\", '''event_date''' FROM `acme.raw.events`",
			opts:  StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true},
			has:   []string{"`acme.raw.events`"},
			lacks: []string{"event_date"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := StripSQL(tc.sql, tc.opts)
			for _, w := range tc.has {
				if !strings.Contains(got, w) {
					t.Errorf("StripSQL(%q) = %q, missing %q", tc.sql, got, w)
				}
			}
			for _, w := range tc.lacks {
				if strings.Contains(got, w) {
					t.Errorf("StripSQL(%q) = %q, unexpectedly contains %q", tc.sql, got, w)
				}
			}
		})
	}
}

func TestWriteDenied(t *testing.T) {
	tbl, perm, ok := WriteDenied("Access Denied: Permission bigquery.tables.updateData denied on table acme:marts.orders (or it may not exist)")
	if !ok || tbl != "acme.marts.orders" || perm != "bigquery.tables.updateData" {
		t.Fatalf("got (%q, %q, %v)", tbl, perm, ok)
	}
	if _, _, ok := WriteDenied("Unrecognized name: x"); ok {
		t.Error("matched non-write error")
	}
}

func TestDryRunQueryWithoutDML(t *testing.T) {
	q := &DryRunQuery{
		PreOps: []string{
			"DECLARE d DATE DEFAULT current_date()",
			"-- purge today\nDELETE FROM `acme.marts.t` WHERE day = d",
		},
		Query: "SELECT * FROM `acme.raw.s` WHERE day = d",
	}
	lean, ok := q.WithoutDML()
	if !ok {
		t.Fatal("expected DML to be stripped")
	}
	if strings.Contains(lean.SQL, "DELETE") || !strings.Contains(lean.SQL, "DECLARE d DATE") || !strings.Contains(lean.SQL, "SELECT * FROM") {
		t.Errorf("lean SQL = %q", lean.SQL)
	}
	if _, ok := (&DryRunQuery{PreOps: []string{"DECLARE x INT64 DEFAULT 1"}, Query: "SELECT x"}).WithoutDML(); ok {
		t.Error("expected ok=false when no pre_op is DML")
	}
}

func TestDryRunQueriesWithDisablePreOps(t *testing.T) {
	tbl := &Action{
		Kind:   KindTable,
		PreOps: []string{"DECLARE d DATE DEFAULT CURRENT_DATE()"},
		Query:  "SELECT 1",
	}
	if got := tbl.DryRunQueries(); len(got) != 1 || !strings.Contains(got[0].SQL, "DECLARE d DATE") || len(got[0].PreOps) != 1 {
		t.Fatalf("default table dry run = %+v, want pre_ops included", got)
	}
	if got := tbl.DryRunQueriesWith(DryRunOptions{DisablePreOps: true}); len(got) != 1 || got[0].SQL != "SELECT 1" || len(got[0].PreOps) != 0 {
		t.Fatalf("disabled pre_ops table dry run = %+v, want only SELECT 1", got)
	}

	inc := &Action{
		Kind:              KindIncremental,
		PreOps:            []string{"DECLARE a INT64 DEFAULT 1"},
		Query:             "SELECT 1 AS x",
		IncrementalPreOps: []string{"DELETE FROM `p.d.t` WHERE TRUE"},
		IncrementalQuery:  "SELECT 2 AS x",
	}
	if got := inc.DryRunQueries(); len(got) != 2 || !strings.Contains(got[0].SQL, "DECLARE a") || !strings.Contains(got[1].SQL, "DELETE FROM") {
		t.Fatalf("default incremental dry run = %+v, want pre_ops in both variants", got)
	}
	gotInc := inc.DryRunQueriesWith(DryRunOptions{DisablePreOps: true})
	if len(gotInc) != 2 || gotInc[0].Label != "full" || gotInc[0].SQL != "SELECT 1 AS x" || gotInc[1].Label != "incremental" || gotInc[1].SQL != "SELECT 2 AS x" {
		t.Fatalf("disabled pre_ops incremental dry run = %+v", gotInc)
	}

	// Operations have no pre_operations and stay untouched.
	op := &Action{Kind: KindOperation, Queries: []string{"CREATE TEMP TABLE t AS SELECT 1", "SELECT * FROM t"}}
	if got := op.DryRunQueriesWith(DryRunOptions{DisablePreOps: true}); len(got) != 1 || !strings.Contains(got[0].SQL, "CREATE TEMP TABLE") {
		t.Fatalf("operation dry run = %+v, want unchanged", got)
	}
}
