package navigate

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/project"
)

func TestTableRefsAt(t *testing.T) {
	p := navProject(t)
	tests := []struct {
		name       string
		file       string
		src        string // unsaved buffer text; empty reads the file
		needle     string
		wantIDs    []string
		wantSource TableRefSource
		wantAction bool // every result carries its action
		wantText   string
	}{
		{"ref", report, "", `ref("stg_ev|ents")} e`, []string{"demo-project.analytics.dev_stg_events"}, SourceRef, true, `ref("stg_events")`},
		{"ref to a declaration", stgEvents, "", `ref("ev|ents")`, []string{"raw-project.raw.events"}, SourceRef, true, `ref("events")`},
		{"raw id that is a declaration", report, "", "raw-project.raw.ev|ents r", []string{"raw-project.raw.events"}, SourceRaw, true, "raw-project.raw.events"},
		{"raw id outside the project", report, "SELECT * FROM `other-proj.sales.orders`", "sales.or|ders", []string{"other-proj.sales.orders"}, SourceRaw, false, "other-proj.sales.orders"},
		{"self", report, "", "${se|lf()}", []string{"demo-project.analytics.dev_report"}, SourceSelf, true, "self()"},
		{"raw id in a comment", report, "-- see raw-project.raw.events", "raw.ev|ents", nil, 0, false, ""},
		{"raw id inside a placeholder", report, `SELECT ${"a.b.c"}`, `a.|b.c`, nil, 0, false, ""},
		{"plain column", report, "", "USING (us|er_id)\nJOIN ${ref(\"js_view\")}", nil, 0, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(p.Root, tt.file)
			src := []byte(tt.src)
			if tt.src == "" {
				var err error
				if src, err = os.ReadFile(path); err != nil {
					t.Fatal(err)
				}
			}
			got := TableRefsAt(p, path, src, cursorAt(t, src, tt.needle))
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("got %+v, want %v", got, tt.wantIDs)
			}
			for i, r := range got {
				if string(r.Target.ID()) != tt.wantIDs[i] || r.Source != tt.wantSource || (r.Action != nil) != tt.wantAction {
					t.Errorf("got %+v", r)
				}
				if text := string(src[r.Start:r.End]); text != tt.wantText {
					t.Errorf("range covers %q, want %q", text, tt.wantText)
				}
			}
		})
	}
}

func TestTableRefsAtWithoutGraph(t *testing.T) {
	p := navProject(t)
	p.Graph = nil
	src := []byte("SELECT * FROM ${ref(\"stg_events\")} JOIN a.b.c ${self()}")
	for _, needle := range []string{`stg_|events`, `${se|lf`} {
		if got := TableRefsAt(p, filepath.Join(p.Root, report), src, cursorAt(t, src, needle)); got != nil {
			t.Errorf("%s: got %+v without a graph", needle, got)
		}
	}
	if got := TableRefsAt(p, filepath.Join(p.Root, report), src, cursorAt(t, src, "a.|b.c")); len(got) != 1 || got[0].Action != nil {
		t.Errorf("raw id without a graph: %+v", got)
	}
}

func TestTableRefs(t *testing.T) {
	p := navProject(t)
	path := filepath.Join(p.Root, report)
	src := []byte("SELECT * FROM ${ref(\"stg_events\")} e\n-- raw-project.raw.events\nJOIN raw-project.raw.events r USING (id)\nJOIN ${ref(\"stg_events\")} again\nWHERE x > (SELECT 1 FROM ${self()})")
	got := TableRefs(p, path, src)
	var texts, ids []string
	for _, r := range got {
		texts = append(texts, string(src[r.Start:r.End]))
		ids = append(ids, string(r.Target.ID()))
	}
	wantTexts := []string{`ref("stg_events")`, "raw-project.raw.events", `ref("stg_events")`, "self()"}
	wantIDs := []string{"demo-project.analytics.dev_stg_events", "raw-project.raw.events", "demo-project.analytics.dev_stg_events", "demo-project.analytics.dev_report"}
	if !slices.Equal(texts, wantTexts) || !slices.Equal(ids, wantIDs) {
		t.Errorf("TableRefs = %q %q, want %q %q", texts, ids, wantTexts, wantIDs)
	}
}

func TestTableRefsDbt(t *testing.T) {
	p := dbtProjects(t)["dbt-core"]
	path := filepath.Join(p.Root, "models", "x.sql")
	src := []byte("select * from {{ ref('stg_orders') }} o join {{ source('raw', 'customers') }} c on true\nunion all select * from {{ this }}")
	var texts []string
	for _, r := range TableRefs(p, path, src) {
		texts = append(texts, string(src[r.Start:r.End]))
	}
	if len(texts) < 2 || texts[0] != "ref('stg_orders')" || texts[1] != "source('raw', 'customers')" {
		t.Errorf("TableRefs = %q", texts)
	}
}

// tableRefsByOffset is TableRefs built from TableRefsAt the way TableRefs
// first did it, with the file scanned again for each offset: the reference
// TableRefs must still match.
func tableRefsByOffset(p Project, file string, src []byte) []TableRef {
	var syms []Symbol
	var selves [][]int
	if p.Dbt {
		syms = DbtDocumentSymbols(file, src)
		selves = thisWord.FindAllIndex(src, -1)
	} else {
		syms = DocumentSymbols(file, src)
		selves = selfCall.FindAllIndex(src, -1)
	}
	type key struct {
		start int
		id    project.ActionID
	}
	seen := map[key]bool{}
	var out []TableRef
	add := func(offset int) {
		for _, r := range TableRefsAt(p, file, src, offset) {
			k := key{r.Start, r.Target.ID()}
			if !seen[k] {
				seen[k] = true
				out = append(out, r)
			}
		}
	}
	for _, s := range ReferencesFirst(syms) {
		if s.Kind == SymbolRef || s.Kind == SymbolTable {
			add((s.Start + s.End) / 2)
		}
	}
	for _, m := range selves {
		add(m[0])
	}
	slices.SortStableFunc(out, func(a, b TableRef) int { return a.Start - b.Start })
	return out
}

// plainLines is how many lines of plain SQL bigSqlx and bigDbt put after each
// line that may hold a ref.
const plainLines = 9

// bigSqlx is a Dataform file of about n lines with refs, raw ids, comments,
// self() and JavaScript.
func bigSqlx(n int) []byte {
	var b strings.Builder
	b.WriteString("config { type: \"table\", description: \"p.q.r\" }\njs { const t = \"js.only.table\"; }\nWITH\n")
	lines := []string{
		`  a%d AS (SELECT * FROM ${ref("stg_events")} e`,
		`  JOIN raw-project.raw.events r USING (id)`,
		`  -- raw-project.raw.events in a comment %d`,
		`  /* other-proj.sales.orders %d */`,
		`  JOIN ${ref("analytics", "stg_events")} USING (id)`,
		`  JOIN ${ref({name: "events"})} USING (id)`,
		`  WHERE x > (SELECT 1 FROM ${self()}))`,
		`  , b%d AS (SELECT ${"in.a.placeholder"} FROM other-proj.sales.orders`,
		`  JOIN ${resolve("report")} USING (id) // c.d.e`,
		`  JOIN ${ref("missing_%d")} USING (id)),`,
	}
	for i := 0; strings.Count(b.String(), "\n") < n; i++ {
		line := lines[i%len(lines)]
		if strings.Contains(line, "%d") {
			line = fmt.Sprintf(line, i)
		}
		b.WriteString(line + "\n")
		for range plainLines {
			b.WriteString("    , col_a, col_b + 1 AS col_c, CAST(col_d AS STRING) AS col_e\n")
		}
	}
	b.WriteString("  z AS (SELECT 1)\nSELECT * FROM z")
	return []byte(b.String())
}

// bigDbt is a dbt model of about n lines with ref(), source(), {{ this }},
// raw ids, comments and tags.
func bigDbt(n int) []byte {
	var b strings.Builder
	b.WriteString("{{ config(materialized='table') }}\nwith\n")
	lines := []string{
		`  a%d as (select * from {{ ref('stg_orders') }} o`,
		`  join {{ source('raw', 'customers') }} c on true`,
		`  join raw-project.raw.events r using (id)`,
		`  -- other-proj.sales.orders %d`,
		`  {# in.a.comment #}`,
		`  {%% set t = 'in.a.tag' %%}`,
		`  union all select * from {{ this }}`,
		`  join {{ ref('missing_%d') }} using (id)),`,
	}
	for i := 0; strings.Count(b.String(), "\n") < n; i++ {
		line := lines[i%len(lines)]
		if strings.Contains(line, "%") {
			line = fmt.Sprintf(line, i)
		}
		b.WriteString(line + "\n")
		for range plainLines {
			b.WriteString("    , col_a, col_b + 1 as col_c, cast(col_d as string) as col_e\n")
		}
	}
	b.WriteString("  z as (select 1)\nselect * from z")
	return []byte(b.String())
}

func TestTableRefsMatchesTableRefsAt(t *testing.T) {
	nav := navProject(t)
	dbtP := dbtProjects(t)["dbt-core"]
	read := func(rel string) []byte {
		src, err := os.ReadFile(filepath.Join(nav.Root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	tests := []struct {
		name string
		p    Project
		file string
		src  []byte
	}{
		{"TestTableRefs fixture", nav, filepath.Join(nav.Root, report), []byte("SELECT * FROM ${ref(\"stg_events\")} e\n-- raw-project.raw.events\nJOIN raw-project.raw.events r USING (id)\nJOIN ${ref(\"stg_events\")} again\nWHERE x > (SELECT 1 FROM ${self()})")},
		{"report", nav, filepath.Join(nav.Root, report), read(report)},
		{"stg_events", nav, filepath.Join(nav.Root, stgEvents), read(stgEvents)},
		{"generated sqlx", nav, filepath.Join(nav.Root, report), bigSqlx(2000)},
		{"generated sqlx without a graph", Project{Root: nav.Root}, filepath.Join(nav.Root, report), bigSqlx(200)},
		{"TestTableRefsDbt fixture", dbtP, filepath.Join(dbtP.Root, "models", "x.sql"), []byte("select * from {{ ref('stg_orders') }} o join {{ source('raw', 'customers') }} c on true\nunion all select * from {{ this }}")},
		{"generated dbt", dbtP, filepath.Join(dbtP.Root, "models", "x.sql"), bigDbt(2000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TableRefs(tt.p, tt.file, tt.src)
			want := tableRefsByOffset(tt.p, tt.file, tt.src)
			if len(want) == 0 {
				t.Fatal("the fixture finds no refs")
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("TableRefs gave %d refs, TableRefsAt %d:\n got %+v\nwant %+v", len(got), len(want), got, want)
			}
		})
	}
}

func BenchmarkTableRefs(b *testing.B) {
	nav := navProject(b)
	dbtP := dbtProjects(b)["dbt-core"]
	for _, bc := range []struct {
		name string
		p    Project
		file string
		src  []byte
	}{
		{"sqlx", nav, filepath.Join(nav.Root, report), bigSqlx(2000)},
		{"dbt", dbtP, filepath.Join(dbtP.Root, "models", "x.sql"), bigDbt(2000)},
	} {
		b.Run(bc.name, func(b *testing.B) {
			for b.Loop() {
				TableRefs(bc.p, bc.file, bc.src)
			}
		})
	}
}

func TestTableRefsEdgeCasesMatchesTableRefsAt(t *testing.T) {
	nav := navProject(t)
	dbtP := dbtProjects(t)["dbt-v2"]

	// Large graphs (> graphIndexThreshold) to exercise the lazy name index path.
	var largeSQLXActions []*project.Action
	var largeDbtActions []*project.Action
	for i := range 50 {
		name := fmt.Sprintf("tbl_%d", i)
		file := fmt.Sprintf("definitions/%s.sqlx", name)
		largeSQLXActions = append(largeSQLXActions, &project.Action{
			ID:              project.ActionID("proj.ds." + name),
			Target:          project.Target{Database: "proj", Schema: "ds", Name: name},
			CanonicalTarget: project.Target{Database: "proj", Schema: "ds", Name: name},
			Kind:            project.KindTable,
			FileName:        file,
		})
		dbtFile := fmt.Sprintf("models/%s.sql", name)
		largeDbtActions = append(largeDbtActions, &project.Action{
			ID:       project.ActionID("model.app." + name),
			Target:   project.Target{Database: "proj", Schema: "ds", Name: name},
			Kind:     project.KindTable,
			FileName: dbtFile,
			DbtName:  &project.DbtName{Package: "app", Name: name, Latest: true},
		})
	}
	tmpRoot := t.TempDir()
	largeSQLXGraph := project.NewGraph(largeSQLXActions)
	largeDbtGraph := project.NewGraph(largeDbtActions)
	largeDbtGraph.Package = "app"
	largeSQLXProj := Project{Root: tmpRoot, Graph: largeSQLXGraph}
	largeDbtProj := Project{Root: tmpRoot, Graph: largeDbtGraph, Dbt: true}

	tests := []struct {
		name string
		p    Project
		file string
		src  []byte
	}{
		{
			"js file with self and ref and raw",
			nav,
			filepath.Join(nav.Root, sourcesJS),
			[]byte(`const a = ref("stg_events"); const b = self(); const c = "raw-project.raw.events";`),
		},
		{
			"sqlx edge cases",
			nav,
			filepath.Join(nav.Root, report),
			[]byte(strings.Join([]string{
				`SELECT * FROM ref("raw-project.raw.events")`,
				`JOIN a.b.self() x ON true`,
				`/* ref("stg_events") */`,
				`JOIN ${ref({database: "demo-project", schema: "analytics", name: "stg_events"})}`,
				`JOIN ${ref("a", "b", "c", "d")}`,
				`JOIN ${resolve("stg_events")}`,
				`JOIN a.b.c.d e ON true`,
				`JOIN a..b.c.d f ON true`,
				`JOIN a.b..c.d.e g ON true`,
				`/*/` + ` raw-project.raw.events`,
			}, "\n")),
		},
		{
			"dbt edge cases",
			dbtP,
			filepath.Join(dbtP.Root, "models", "marts", "fct_orders.sql"),
			[]byte(strings.Join([]string{
				`select * from {{ this.database }}`,
				`union all select * from {{ this.this }}`,
				`union all select * from {{ foo.this }}`,
				`union all select * from {{ ref('this') }}`,
				`union all select {{ dbt_utils.star(from=ref('stg_orders')) }}`,
				`union all select * from {{ ref('customer_segments', v=1) }}`,
				`union all select * from {{ ref('customer_segments', version='1') }}`,
				`union all select * from {{ ref('xf_example', 'customer_segments') }}`,
				`union all select * from {{ ref('stg_orders', v=unknown_var) }}`,
				`union all select * from {{ ref('stg_orders', v='') }}`,
				`{% set x = ref('stg_orders') ~ source('raw', 'customers') %}`,
				`-- a.b.c`,
				`union all select * from raw-project.raw.events`,
				`{{ ref('stg_orders'`,
			}, "\n")),
		},
		{
			"large sqlx graph index path",
			largeSQLXProj,
			filepath.Join(tmpRoot, "definitions", "tbl_0.sqlx"),
			[]byte(`SELECT * FROM ${ref("tbl_1")} JOIN ${ref("tbl_2")} JOIN ${ref("tbl_3")} JOIN ${ref("tbl_1")} JOIN ${ref("ds", "tbl_4")} JOIN ${ref("missing")} JOIN ${self()}`),
		},
		{
			"large dbt graph index path",
			largeDbtProj,
			filepath.Join(tmpRoot, "models", "tbl_0.sql"),
			[]byte(`select * from {{ ref('tbl_1') }} join {{ ref('tbl_2') }} join {{ ref('tbl_3') }} join {{ ref('tbl_1') }} join {{ ref('app', 'tbl_4') }} join {{ ref('missing') }} join {{ this }}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TableRefs(tt.p, tt.file, tt.src)
			want := tableRefsByOffset(tt.p, tt.file, tt.src)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("TableRefs gave %d refs, TableRefsAt %d:\n got %+v\nwant %+v", len(got), len(want), got, want)
			}
		})
	}
}

func TestTableRefsAndJSSpans(t *testing.T) {
	nav := navProject(t)
	dbtP := dbtProjects(t)["dbt-core"]

	t.Run("sqlx with refs and raw tables", func(t *testing.T) {
		path := filepath.Join(nav.Root, report)
		src := bigSqlx(200)
		refs, js := TableRefsAndJSSpans(nav, path, src)
		wantRefs := TableRefs(nav, path, src)
		wantJS := JSSpans(src)
		if !reflect.DeepEqual(refs, wantRefs) {
			t.Errorf("refs mismatch: got %d, want %d", len(refs), len(wantRefs))
		}
		if !reflect.DeepEqual(js, wantJS) {
			t.Errorf("js spans mismatch: got %d, want %d", len(js), len(wantJS))
		}
		if len(js) == 0 {
			t.Fatal("expected non-empty js spans")
		}
	})

	t.Run("sqlx without raw tables still returns js spans", func(t *testing.T) {
		path := filepath.Join(nav.Root, report)
		src := []byte("config { type: \"view\" }\nSELECT * FROM ${ref(\"stg_events\")}\n")
		refs, js := TableRefsAndJSSpans(nav, path, src)
		wantRefs := TableRefs(nav, path, src)
		wantJS := JSSpans(src)
		if !reflect.DeepEqual(refs, wantRefs) {
			t.Errorf("refs mismatch: got %+v, want %+v", refs, wantRefs)
		}
		if !reflect.DeepEqual(js, wantJS) {
			t.Errorf("js spans mismatch: got %+v, want %+v", js, wantJS)
		}
		if len(js) != 2 {
			t.Fatalf("got %d js spans, want 2", len(js))
		}
	})

	t.Run("js file returns nil js spans", func(t *testing.T) {
		path := filepath.Join(nav.Root, sourcesJS)
		src := []byte(`publish("x").query(ctx => "SELECT 1");`)
		refs, js := TableRefsAndJSSpans(nav, path, src)
		if !reflect.DeepEqual(refs, TableRefs(nav, path, src)) {
			t.Errorf("refs mismatch: got %+v", refs)
		}
		if js != nil {
			t.Errorf("js spans for .js file = %+v, want nil", js)
		}
	})

	t.Run("dbt sql file returns nil js spans", func(t *testing.T) {
		path := filepath.Join(dbtP.Root, "models", "x.sql")
		src := bigDbt(200)
		refs, js := TableRefsAndJSSpans(dbtP, path, src)
		if !reflect.DeepEqual(refs, TableRefs(dbtP, path, src)) {
			t.Errorf("refs mismatch")
		}
		if js != nil {
			t.Errorf("js spans for dbt .sql file = %+v, want nil", js)
		}
	})

	t.Run("crlf sqlx matches separate calls", func(t *testing.T) {
		path := filepath.Join(nav.Root, report)
		src := []byte("config { type: \"table\" }\r\nSELECT * FROM ${ref(\"stg_events\")}\r\nJOIN raw-project.raw.events r USING (id)\r\n")
		refs, js := TableRefsAndJSSpans(nav, path, src)
		if !reflect.DeepEqual(refs, TableRefs(nav, path, src)) || !reflect.DeepEqual(js, JSSpans(src)) {
			t.Errorf("CRLF mismatch")
		}
	})
}

func TestFastScannersMatchRegex(t *testing.T) {
	bqTableRe := regexp.MustCompile(`[a-zA-Z0-9_-]+\.[a-zA-Z0-9_-]+\.[a-zA-Z0-9_-]+`)
	refCallRe := regexp.MustCompile(`\b(?:ref|resolve)\s*\(([^()]*)\)`)
	blockCommentRe := regexp.MustCompile(`(?s)/\*.*?\*/`)

	samples := []string{
		"",
		"a.b.c",
		"a.b.c.d",
		"a.b.c.d.e.f",
		"a..b.c.d",
		"a.b..c.d.e",
		".a.b.c.",
		"a.b!c.d.e",
		"a-1._2.c_3 foo.bar.baz",
		`ref("a") resolve('b', "c") ctx.ref(  "d"  ) xref("no") ref(ref("inner")) ref(a(b)) ref(`,
		"self() self ( \t\n ) xself() self(self()) self(x) self()self()",
		"/* a */ /*/ b */ /* unclosed",
		"-- /* c\nd */ e /* f */",
		string(bigSqlx(200)),
	}
	for i, s := range samples {
		b := []byte(s)

		wantBQ := bqTableRe.FindAllIndex(b, -1)
		gotBQ := findBQTables(b)
		if len(gotBQ) != len(wantBQ) {
			t.Fatalf("sample %d: findBQTables len=%d, want %d", i, len(gotBQ), len(wantBQ))
		}
		for j, m := range gotBQ {
			if m.start != wantBQ[j][0] || m.end != wantBQ[j][1] {
				t.Errorf("sample %d bq[%d]: got [%d,%d], want %v", i, j, m.start, m.end, wantBQ[j])
			}
		}

		wantRef := refCallRe.FindAllSubmatchIndex(b, -1)
		gotRef := findRefCalls(b)
		if len(gotRef) != len(wantRef) {
			t.Fatalf("sample %d: findRefCalls len=%d, want %d", i, len(gotRef), len(wantRef))
		}
		for j, m := range gotRef {
			if m.start != wantRef[j][0] || m.end != wantRef[j][1] || m.argStart != wantRef[j][2] || m.argEnd != wantRef[j][3] {
				t.Errorf("sample %d ref[%d]: got %+v, want %v", i, j, m, wantRef[j])
			}
		}

		wantSelf := selfCall.FindAllIndex(b, -1)
		gotSelf := findSelfCalls(b)
		if len(gotSelf) != len(wantSelf) {
			t.Fatalf("sample %d: findSelfCalls len=%d, want %d", i, len(gotSelf), len(wantSelf))
		}
		for j, m := range gotSelf {
			if m.start != wantSelf[j][0] || m.end != wantSelf[j][1] {
				t.Errorf("sample %d self[%d]: got %+v, want %v", i, j, m, wantSelf[j])
			}
		}

		wantBC := blockCommentRe.FindAllIndex(b, -1)
		gotBC := findBlockComments(b)
		if len(gotBC) != len(wantBC) {
			t.Fatalf("sample %d: findBlockComments len=%d, want %d", i, len(gotBC), len(wantBC))
		}
		for j, m := range gotBC {
			if m.start != wantBC[j][0] || m.end != wantBC[j][1] {
				t.Errorf("sample %d blockComment[%d]: got %+v, want %v", i, j, m, wantBC[j])
			}
		}
	}
}
