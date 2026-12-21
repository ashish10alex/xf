package web

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/frontend"
)

func TestSourceReferences(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"definitions/orders.sqlx":    "SELECT 1\n",
		"definitions/customers.sqlx": "SELECT 1 AS id\r\n/* é */ FROM ${ref(\"raw\", \"orders\")}\r\n",
		"includes/helpers.js":        "const f = (ctx) => ctx.ref({\n  schema: \"raw\", name: \"orders\" });\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := testGraph()
	for _, a := range g.Actions {
		a.CanonicalTarget = a.Target
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(g)})
	ask := func(text, at string) referencesView {
		t.Helper()
		var v referencesView
		postJSON(t, c, ts.URL+"/api/source/references", map[string]any{
			"file": "definitions/orders.sqlx", "text": text, "offset": len([]rune(text[:strings.Index(text, at)])),
		}, &v)
		return v
	}

	// Unsaved text; é makes UTF-16 and byte columns differ.
	got := ask("/* é */ SELECT * FROM ${ref(\"raw\", \"orders\")} o", "orders")
	want := referencesView{Tables: []string{"p.raw.orders"}, From: 24, To: 44, Files: []referenceFile{
		{File: "definitions/customers.sqlx", Action: "p.mart.customers", Refs: []referenceView{
			{Line: 1, Col: 15, Len: 20, Before: "/* é */ FROM ${", Text: `ref("raw", "orders")`, After: "}", Kind: "ref"}}},
		{File: "definitions/orders.sqlx", Action: "p.mart.orders", Refs: []referenceView{
			{Line: 0, Col: 24, Len: 20, Before: "…*/ SELECT * FROM ${", Text: `ref("raw", "orders")`, After: "} o", Kind: "ref"}}},
		{File: "includes/helpers.js", Refs: []referenceView{
			{Line: 0, Col: 23, Len: 5, Before: "…st f = (ctx) => ctx.", Text: "ref({", Kind: "ref"}}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := ask("SELECT 1", "SELECT"); len(got.Tables) != 0 || len(got.Files) != 0 {
		t.Errorf("on no table: %+v", got)
	}
}
