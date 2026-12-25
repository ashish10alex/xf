package impact

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestRedefinedColumns(t *testing.T) {
	for _, tc := range []struct {
		name, base, head string
		want             []Redefined
	}{
		{"another source under the same name",
			"SELECT COALESCE(discount_code, 'NONE') AS discount_code, SUM(total) AS total FROM t GROUP BY 1",
			"SELECT COALESCE(promo_code, 'NONE') AS discount_code, SUM(total) AS total FROM t GROUP BY 1",
			[]Redefined{{Column: "discount_code", From: []string{"discount_code"}, To: []string{"promo_code"}}}},
		{"a source more", "SELECT a AS x FROM t", "SELECT IFNULL(a, b) AS x FROM t", []Redefined{{Column: "x", From: []string{"a"}, To: []string{"a", "b"}}}},
		{"a constant", "SELECT id, region FROM t", "SELECT id, 'EU' AS region FROM t", []Redefined{{Column: "region", From: []string{"region"}, To: []string{}}}},
		{"after a CTE", "WITH c AS (SELECT * FROM t) SELECT a AS x FROM c", "WITH c AS (SELECT * FROM t) SELECT b AS x FROM c", []Redefined{{Column: "x", From: []string{"a"}, To: []string{"b"}}}},
		{"implicit alias", "SELECT (a) x FROM t", "SELECT (b) x FROM t", []Redefined{{Column: "x", From: []string{"a"}, To: []string{"b"}}}},
		{"another table alias", "SELECT o.total FROM t o", "SELECT orders.total AS total FROM t AS orders", nil},
		{"formatting and a cast", "SELECT sum( a ) AS x FROM t", "SELECT CAST(SUM(a) AS NUMERIC(10, 2)) AS x -- b\nFROM t", nil},
		{"another function", "SELECT SAFE.PARSE_DATE('%F', a) AS x FROM t", "SELECT `p.d.fn`(a) AS x FROM t", nil},
		{"another date part", "SELECT DATE_TRUNC(d, MONTH) AS x FROM t", "SELECT DATE_TRUNC(d, WEEK) AS x FROM t", nil},
		{"new and dropped columns", "SELECT a, b FROM t", "SELECT a, c FROM t", nil},
		{"a wildcard", "SELECT * FROM t", "SELECT a FROM t", nil},
		{"a union", "SELECT a AS x FROM t UNION ALL SELECT b FROM u", "SELECT b AS x FROM u UNION ALL SELECT a FROM t", nil},
		{"a subquery", "SELECT (SELECT MAX(a) FROM t) AS x FROM u", "SELECT (SELECT MAX(b) FROM t) AS x FROM u", nil},
		{"typed literals", "SELECT DATE '2024-01-01' AS d, NUMERIC '1' AS n, CASE WHEN a > 0 THEN DATE '2024-01-01' ELSE b END AS c FROM t",
			"SELECT DATE('2024-01-01') AS d, CAST('1' AS NUMERIC) AS n, CASE WHEN a > 0 THEN DATE('2024-01-01') ELSE b END AS c FROM t", nil},
		{"another interval", "SELECT d + INTERVAL 7 DAY AS x FROM t", "SELECT d + INTERVAL 1 WEEK AS x FROM t", nil},
		{"another column beside an interval", "SELECT d + INTERVAL 7 DAY AS x FROM t", "SELECT e + INTERVAL 7 DAY AS x FROM t", []Redefined{{Column: "x", From: []string{"d"}, To: []string{"e"}}}},
		{"an alias dropped from a column named like a type", "SELECT COALESCE(t.date, DATE '2020-01-01', DATE(a)) AS d, DATE_TRUNC(t.day, DAY) AS e FROM t",
			"SELECT COALESCE(date, DATE '2020-01-01', DATE(a)) AS d, DATE_TRUNC(day, DAY) AS e FROM t", nil},
		{"type parameters", "SELECT [a, b] AS x, STRUCT(a AS id) AS y, CAST(s AS STRUCT<a INT64>) AS z FROM t",
			"SELECT ARRAY<INT64>[a, b] AS x, STRUCT<id INT64, r ARRAY<STRUCT<c INT64>>>(a) AS y, CAST(s AS STRUCT<b INT64>) AS z FROM t", nil},
		{"less than isn't a type", "SELECT range < a AS x FROM t", "SELECT range < b AS x FROM t", []Redefined{{Column: "x", From: []string{"a", "range"}, To: []string{"b", "range"}}}},
		{"a column called range", "SELECT range < 10 AND a > 0 AS x, IF(range < a, b > c, d) AS y FROM t", "SELECT a > 0 AND range < 10 AS x, IF(b > c, range < a, d) AS y FROM t", nil},
		{"a RANGE type", "SELECT RANGE<DATE> '[2026-01-01, 2026-02-01)' AS x FROM t", "SELECT RANGE(DATE '2026-01-01', DATE '2026-02-01') AS x FROM t", nil},
		{"escaped quotes in raw strings", `SELECT REGEXP_REPLACE(a, r'O\'Neil', r'D\'Arcy') AS x FROM t`, `SELECT REGEXP_REPLACE(a, r'O\'Neil', r'M\'Baku') AS x FROM t`, nil},
		{"a lambda", "SELECT ARRAY_TRANSFORM(a, x -> x * 2) AS y FROM t", "SELECT ARRAY_TRANSFORM(a, e -> e * 2) AS y FROM t", nil},
		{"a WITH expression", "SELECT WITH(x AS a + 1, x * x) AS y FROM t", "SELECT WITH(z AS a + 1, z * z) AS y FROM t", nil},
		{"query parameters", "SELECT IFNULL(a, @one) AS x FROM t", "SELECT IFNULL(a, @two) AS x FROM t", nil},
		{"a named window", "SELECT SUM(a) OVER (PARTITION BY b) AS x FROM t", "SELECT SUM(a) OVER w AS x FROM t WINDOW w AS (PARTITION BY b)", nil},
		{"another window column", "SELECT SUM(a) OVER (PARTITION BY b) AS x FROM t", "SELECT SUM(a) OVER (PARTITION BY c) AS x FROM t", []Redefined{{Column: "x", From: []string{"a", "b"}, To: []string{"a", "c"}}}},
		{"modifiers", "SELECT CAST(a AS STRING) AS x, a IS NULL AS y, NORMALIZE(a) AS z FROM t", "SELECT CAST(a AS STRING FORMAT 'YYYY') AS x, a IS NOT UNKNOWN AS y, NORMALIZE(a, NFC) AS z FROM t", nil},
		{"another column with IGNORE NULLS", "SELECT ARRAY_AGG(a IGNORE NULLS) AS x FROM t", "SELECT ARRAY_AGG(b IGNORE NULLS) AS x FROM t", []Redefined{{Column: "x", From: []string{"a"}, To: []string{"b"}}}},
		{"JSON read another way", "SELECT JSON_VALUE(payload, '$.id') AS x, payload.id AS y FROM t", "SELECT STRING(payload.id) AS x, payload['id'] AS y FROM t", nil},
		{"a source less", "SELECT a + b AS x FROM t", "SELECT a AS x FROM t", []Redefined{{Column: "x", From: []string{"a", "b"}, To: []string{"a"}}}},
	} {
		if got := redefinedColumns(tc.base, tc.head); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestRunSaysWhatIsRedefined(t *testing.T) {
	promo := func(source string) *project.Graph {
		g := project.NewGraph([]*project.Action{{ID: "p.rpt.promo", Kind: project.KindTable, FileName: "definitions/promo.sqlx",
			Target: project.Target{Database: "p", Schema: "rpt", Name: "promo"}, Query: "SELECT COALESCE(" + source + ", 'NONE') AS code FROM `p.marts.orders`"}})
		g.DefaultDatabase, g.DefaultLocation = "p", "EU"
		return g
	}
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abc1234", HeadRef: "feat", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.rpt.promo", FileName: "definitions/promo.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}}}}
	asked := 0
	deps := Deps{
		Schema: func(context.Context, string) ([]warehouse.Column, error) {
			return []warehouse.Column{f("code", "STRING")}, nil
		},
		DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: []warehouse.Column{f("code", "STRING")}}, nil
		},
		Readers: &fakeSource{},
		Base:    func(context.Context) (*project.Graph, error) { asked++; return promo("discount_code"), nil },
	}
	deps.BaseReady = true
	report, err := Run(context.Background(), res, promo("promo_code"), deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	want := []Redefined{{Column: "code", From: []string{"discount_code"}, To: []string{"promo_code"}}}
	if len(report.Safe) != 1 || !reflect.DeepEqual(report.Safe[0].Redefined, want) {
		t.Fatalf("safe = %+v, want code redefined", report.Safe)
	}
	if _, found := Worst(report); found {
		t.Error("a redefined column isn't a risk of its own")
	}
	note := "`code` of `rpt.promo` (from `promo_code`, was `discount_code`) keeps its name but not the columns it is computed from."
	if md := Markdown(report); !strings.Contains(md, note) {
		t.Errorf("Markdown doesn't have %q:\n%s", note, md)
	}

	// A retyped column is at risk already.
	retyped := deps
	retyped.Schema = func(context.Context, string) ([]warehouse.Column, error) {
		return []warehouse.Column{f("code", "INT64")}, nil
	}
	if r, err := Run(context.Background(), res, promo("promo_code"), retyped, func(Progress) {}); err != nil || len(r.AtRisk) != 1 || r.AtRisk[0].Redefined != nil {
		t.Errorf("retyped: err %v, at risk %+v, want no column redefined", err, r.AtRisk)
	}

	// Nothing at risk and the merge-base not compiled: not worth a compile.
	asked, deps.BaseReady = 0, false
	if report, err = Run(context.Background(), res, promo("promo_code"), deps, func(Progress) {}); err != nil || asked != 0 || report.Safe[0].Redefined != nil {
		t.Errorf("asked for the merge-base %d times (err %v), redefined %+v", asked, err, report.Safe[0].Redefined)
	}
}

func TestRedefinedNote(t *testing.T) {
	note := redefinedNote(&Report{Safe: []Table{{Table: "p.rpt.promo", Redefined: []Redefined{{Column: "n", From: []string{"order_id"}, To: []string{}}}}}})
	if want := "`n` of `rpt.promo` (from no column, was `order_id`) keeps its name but"; !strings.HasPrefix(note, want) {
		t.Errorf("got %q, want it to start with %q", note, want)
	}
	many := Table{Table: "p.rpt.promo"}
	for range maxRedefinedNotes + 2 {
		many.Redefined = append(many.Redefined, Redefined{Column: "n", From: []string{"a"}, To: []string{"b"}})
	}
	if note := redefinedNote(&Report{New: []Table{many}}); strings.Count(note, "`n`") != maxRedefinedNotes || !strings.Contains(note, " and 2 more keep their names") {
		t.Errorf("got %q", note)
	}
}
