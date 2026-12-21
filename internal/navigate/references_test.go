package navigate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// references runs References on a project file (src nil reads it) with the
// cursor at needle, and renders each as "path:line kind text", the line
// counted from 1.
func references(t *testing.T, p Project, file string, src []byte, needle string) []string {
	t.Helper()
	path := filepath.Join(p.Root, filepath.FromSlash(file))
	if src == nil {
		var err error
		if src, err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}
	_, files := References(p, path, src, cursorAt(t, src, needle))
	out := []string{}
	for _, f := range files {
		rel, err := filepath.Rel(p.Root, f.File)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range f.Refs {
			kind := [...]string{"ref", "raw", "self", "depends"}[r.Kind]
			out = append(out, fmt.Sprintf("%s:%d %s %s", filepath.ToSlash(rel), bytes.Count(f.Text[:r.Start], []byte("\n"))+1, kind, f.Text[r.Start:r.End]))
		}
	}
	return out
}

func wantReferences(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// dataformExample is the Dataform example with its compiled graph.
func dataformExample(t testing.TB) Project {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "examples", "dataform"))
	if err != nil {
		t.Fatal(err)
	}
	return Project{Root: root, Graph: loadGraph(t, filepath.Join("examples", "dataform.json"))}
}

func TestReferences(t *testing.T) {
	p := dataformExample(t)
	const revenue = "definitions/reports/revenue_report.sqlx"

	// A ref() in JavaScript counts, and a config's dependencies and a
	// property graph's YAML, which only the compile knows of.
	customers := []string{
		`definitions/graphs/graph.yaml:13 depends dim_customers`,
		`definitions/marts/dim_customers.sqlx:45 self self()`,
		`definitions/operations/audit_log.sqlx:6 depends dim_customers`,
		`definitions/reports/orders_by_country.js:12 ref ref("dim_customers")`,
		`definitions/reports/revenue_report.sqlx:10 ref ref("dim_customers")`,
	}
	wantReferences(t, references(t, p, revenue, nil, `ref("dim_|customers")`), customers...)
	wantReferences(t, references(t, p, "definitions/reports/orders_by_country.js", nil, `ref("dim_|customers")`), customers...)

	// The file asked about is searched as it is typed, not as saved.
	wantReferences(t, references(t, p, revenue, []byte("-- ${ref(\"dim_customers\")}\nSELECT 1 FROM ${ref(\"payments\")}"), `ref("pay|ments")`),
		`definitions/reports/revenue_report.sqlx:2 ref ref("payments")`,
		`definitions/staging/stg_payments.sqlx:12 ref ref("payments")`)

	for _, needle := range []string{"SEL|ECT", `ref("no_|such")`} {
		if at, files := References(p, filepath.Join(p.Root, revenue), []byte("SELECT ${ref(\"no_such\")}"), cursorAt(t, []byte("SELECT ${ref(\"no_such\")}"), needle)); at != nil || files != nil {
			t.Errorf("%s: got %v, %v", needle, at, files)
		}
	}
}

// A table's literal id and its own self() are references to it too.
func TestReferencesRawAndSelf(t *testing.T) {
	p := navProject(t)
	events := references(t, p, stgEvents, nil, `ref("ev|ents")`)
	if !slices.ContainsFunc(events, func(s string) bool {
		return strings.HasPrefix(s, report) && strings.Contains(s, " raw raw-project.raw.events")
	}) {
		t.Errorf("no raw id in %v", events)
	}
	if got := references(t, p, report, nil, "raw-project.raw.ev|ents r"); !slices.Equal(got, events) {
		t.Errorf("from the raw id %v, from the ref %v", got, events)
	}
	if self := references(t, p, report, nil, "${se|lf()}"); !slices.ContainsFunc(self, func(s string) bool { return strings.HasSuffix(s, " self self()") }) {
		t.Errorf("no self() in %v", self)
	}
}

func TestReferencesDbt(t *testing.T) {
	for name, p := range dbtProjects(t) {
		t.Run(name, func(t *testing.T) {
			// A unit test's input in YAML; the model's own tests don't count.
			orders := references(t, p, "models/marts/fct_orders.sql", nil, "ref('stg_|orders')")
			for _, want := range []string{"models/marts/_marts.yml:58 ref ref('stg_orders')", "models/marts/fct_orders.sql:"} {
				if !slices.ContainsFunc(orders, func(s string) bool { return strings.HasPrefix(s, want) }) {
					t.Errorf("no %s in\n  %s", want, strings.Join(orders, "\n  "))
				}
			}
			for _, s := range orders {
				if strings.Contains(s, "_staging.yml") || strings.HasPrefix(s, "target/") {
					t.Errorf("%s isn't a reference", s)
				}
			}
			wantReferences(t, references(t, p, "models/marts/_marts.yml", nil, "ref('stg_|orders')"), orders...)

			// An exposure's depends_on.
			wantReferences(t, references(t, p, "models/reporting/_exposures.yml", nil, "ref('daily_|revenue')"),
				"models/reporting/_exposures.yml:12 ref ref('daily_revenue')")
			// A source.
			src := references(t, p, "models/staging/stg_orders.sql", nil, "'ord|ers')")
			if len(src) == 0 || !slices.ContainsFunc(src, func(s string) bool {
				return strings.HasPrefix(s, "models/staging/stg_orders.sql:") && strings.Contains(s, "source(")
			}) {
				t.Errorf("source = %v", src)
			}
		})
	}
}

func TestBareDbtCalls(t *testing.T) {
	src := "def model(dbt, session):\n    # dbt.ref('no')\n    a = dbt.ref(\n        'orders', v=2)\n    b = dbt.source(\"raw\", \"x\")\n    return prefer('no')\n"
	var got []string
	for _, c := range bareDbtCalls([]byte(src)) {
		r, ok := parseDbtCall(c)
		got = append(got, fmt.Sprintf("%s %s %s v%s %v", c.Func, r.Source, r.Name, r.Version, ok))
	}
	if want := []string{"ref  orders v2 true", "source raw x v true"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
