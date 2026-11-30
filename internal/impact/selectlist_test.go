package impact

import (
	"slices"
	"testing"
)

func TestSelectNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
		want []string
		ok   bool
	}{
		{
			name: "plain columns and explicit aliases",
			sql:  "SELECT id, t.customer_name, COUNT(DISTINCT order_id) AS order_cnt FROM `p.d.orders` t",
			want: []string{"id", "customer_name", "order_cnt"},
			ok:   true,
		},
		{
			name: "CTEs with inner SELECT star and explicit outer list",
			sql: `
				WITH raw_orders AS (
					SELECT *
						, FIRST_VALUE(created_date) OVER (PARTITION BY order_id ORDER BY created_date ASC) AS first_dt
						, CURRENT_TIMESTAMP() AS run_ts
					FROM ` + "`src-proj.restricted_ds.raw_orders_v`" + `
				),
				filtered AS (
					SELECT
						COUNT(DISTINCT order_id) AS order_cnt
						, store_id
						, country
						, CASE WHEN country = "US" THEN TRUE ELSE FALSE END AS active_flag
						, DATE_DIFF(CURRENT_DATE(), first_dt, DAY) AS age_days
						, run_ts
					FROM raw_orders
					GROUP BY ALL
				)
				SELECT
					order_cnt
					, store_id
					, country
					, age_days
					, run_ts
				FROM filtered
				WHERE active_flag
			`,
			want: []string{"order_cnt", "store_id", "country", "age_days", "run_ts"},
			ok:   true,
		},
		{
			name: "non-reserved GoogleSQL words allowed as column names",
			sql:  "SELECT hash, range, groups, current, new FROM t",
			want: []string{"hash", "range", "groups", "current", "new"},
			ok:   true,
		},
		{
			name: "SELECT DISTINCT and trailing comma",
			sql:  "SELECT DISTINCT a, b.c, FROM `p.d.t`",
			want: []string{"a", "c"},
			ok:   true,
		},
		{
			name: "SELECT ALL with trailing semicolon",
			sql:  "SELECT ALL a, b FROM t;",
			want: []string{"a", "b"},
			ok:   true,
		},
		{
			name: "UNION ALL takes first branch names",
			sql:  "SELECT a, b AS total FROM t1 UNION ALL SELECT x, y FROM t2",
			want: []string{"a", "total"},
			ok:   true,
		},
		{
			name: "GROUP BY name and ORDER BY name allowed",
			sql:  "SELECT name, COUNT(*) AS cnt FROM t GROUP BY name ORDER BY name",
			want: []string{"name", "cnt"},
			ok:   true,
		},
		{
			name: "CASE END implicit alias",
			sql:  "SELECT id, CASE WHEN amt > 0 THEN 1 ELSE 0 END flag FROM t",
			want: []string{"id", "flag"},
			ok:   true,
		},
		{
			name: "CAST AS inside parens with explicit and implicit alias",
			sql:  "SELECT CAST(a AS INT64) AS a_int, CAST(b AS STRING) b_str FROM t",
			want: []string{"a_int", "b_str"},
			ok:   true,
		},
		{
			name: "quoted identifiers including keyword",
			sql:  "SELECT `order-id`, t.`from`, x AS `select` FROM t",
			want: []string{"order-id", "from", "select"},
			ok:   true,
		},
		{
			name: "arithmetic with explicit alias and multiplication",
			sql:  "SELECT price * qty AS total, a + b AS sum_ab FROM t",
			want: []string{"total", "sum_ab"},
			ok:   true,
		},
		{
			name: "implicit aliases on path, parens, and bracket",
			sql:  "SELECT a col_a, t.b col_b, (x + y) total, arr[OFFSET(0)] first_el FROM t",
			want: []string{"col_a", "col_b", "total", "first_el"},
			ok:   true,
		},
		{
			name: "string and numeric literals with AS alias",
			sql:  `SELECT 'ok' AS status, r'raw\n' AS pat, b'bytes' AS raw_b, 42 AS num FROM t`,
			want: []string{"status", "pat", "raw_b", "num"},
			ok:   true,
		},
		{
			name: "comments stripped",
			sql:  "-- leading\nSELECT a /* inline */, b # hash\nFROM t",
			want: []string{"a", "b"},
			ok:   true,
		},
		{
			name: "window function with OVER parens and implicit alias",
			sql:  "SELECT id, SUM(x) OVER (PARTITION BY y) running_sum FROM t",
			want: []string{"id", "running_sum"},
			ok:   true,
		},
		// Rejections — every ambiguous or unsupported construct fails the whole parse.
		{
			name: "reject bare arithmetic a + b",
			sql:  "SELECT id, a + b FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased string literal",
			sql:  "SELECT id, 'lit' FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased raw string literal",
			sql:  "SELECT id, r'lit' FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased numeric literal",
			sql:  "SELECT id, 1 FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased function call",
			sql:  "SELECT id, COUNT(*) FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased CASE END",
			sql:  "SELECT id, CASE WHEN a THEN 1 ELSE 2 END FROM t",
			ok:   false,
		},
		{
			name: "reject SELECT star",
			sql:  "SELECT * FROM t",
			ok:   false,
		},
		{
			name: "reject qualified star x.*",
			sql:  "SELECT id, x.* FROM t x",
			ok:   false,
		},
		{
			name: "reject SELECT star EXCEPT",
			sql:  "SELECT * EXCEPT (old_col) FROM t",
			ok:   false,
		},
		{
			name: "reject SELECT AS STRUCT",
			sql:  "SELECT AS STRUCT id, name FROM t",
			ok:   false,
		},
		{
			name: "reject SELECT DISTINCT AS VALUE",
			sql:  "SELECT DISTINCT AS VALUE STRUCT(id, name) FROM t",
			ok:   false,
		},
		{
			name: "reject pipe syntax",
			sql:  "FROM t |> SELECT id, name",
			ok:   false,
		},
		{
			name: "reject SELECT followed by pipe syntax",
			sql:  "SELECT id, name FROM t |> DROP name",
			ok:   false,
		},
		{
			name: "reject parenthesized query",
			sql:  "(SELECT id, name FROM t)",
			ok:   false,
		},
		{
			name: "reject WITH followed by parenthesized set-op operand",
			sql:  "WITH c AS (SELECT 1 x) (SELECT a, b FROM t) UNION ALL SELECT a, c FROM u",
			ok:   false,
		},
		{
			name: "reject UNION CORRESPONDING",
			sql:  "SELECT id, name FROM t1 UNION ALL CORRESPONDING SELECT id, name FROM t2",
			ok:   false,
		},
		{
			name: "reject UNION BY NAME",
			sql:  "SELECT id, name FROM t1 UNION ALL BY NAME SELECT name, id FROM t2",
			ok:   false,
		},
		{
			name: "reject multi-statement script",
			sql:  "DECLARE x INT64 DEFAULT 1; SELECT id FROM t",
			ok:   false,
		},
		{
			name: "reject duplicate column names case-insensitively",
			sql:  "SELECT id, t.ID FROM t",
			ok:   false,
		},
		{
			name: "reject reserved keyword as alias",
			sql:  "SELECT a AS from FROM t",
			ok:   false,
		},
		{
			name: "reject unaliased named window OVER w",
			sql:  "SELECT id, SUM(x) OVER w FROM t WINDOW w AS (PARTITION BY id)",
			ok:   false,
		},
		{
			name: "reject unaliased boolean expression NOT flag",
			sql:  "SELECT id, NOT active FROM t",
			ok:   false,
		},
		{
			name: "reject double comma empty item",
			sql:  "SELECT id, , name FROM t",
			ok:   false,
		},
		{
			name: "reject leading comma empty item",
			sql:  "SELECT , id FROM t",
			ok:   false,
		},
		{
			name: "reject empty SQL",
			sql:  "   -- comment only",
			ok:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := selectNames(tc.sql)
			if ok != tc.ok {
				t.Fatalf("selectNames ok = %v (got %v), want %v", ok, got, tc.ok)
			}
			if tc.ok && !slices.Equal(got, tc.want) {
				t.Errorf("selectNames = %v, want %v", got, tc.want)
			}
		})
	}
}
