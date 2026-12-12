package web

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
)

// newDbtYAMLTest serves a dbt project with models orders and customers, a
// seed, and text in models/schema.yml, before any of them is an action's
// file: YAML needs no compile.
func newDbtYAMLTest(t *testing.T, text string) (url string, c *http.Client) {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{"dbt_project.yml": "name: shop\n", "models/schema.yml": text, "ci.yml": "jobs: {}\n"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	action := func(name string, kind project.ActionKind) *project.Action {
		return &project.Action{ID: project.ActionID(name), Kind: kind, DbtName: &project.DbtName{Package: "shop", Name: name, Latest: true}}
	}
	g := &project.Graph{Actions: map[project.ActionID]*project.Action{}}
	for _, a := range []*project.Action{action("orders", project.KindTable), action("customers", project.KindView), action("countries", project.KindSeed), action("unique_orders_id", project.KindTest)} {
		g.Actions[a.ID] = a
	}
	_, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Backend: "dbt", Root: root, Engine: newFakeEngine(g)}})
	return ts.URL, c
}

func yamlLabels(t *testing.T, c *http.Client, url, file, text string) []string {
	t.Helper()
	at := strings.IndexByte(text, '|')
	var v struct {
		Items []completionView `json:"items"`
	}
	postJSON(t, c, url+"/api/source/complete", sourceRequest{File: file, Text: text[:at] + text[at+1:], Offset: unitsAt(text, at)}, &v)
	out := []string{}
	for _, i := range v.Items {
		out = append(out, i.Label)
	}
	return out
}

func TestSourceYAMLCheck(t *testing.T) {
	url, c := newDbtYAMLTest(t, "models: []\n")
	var v struct {
		Schema      bool             `json:"schema"`
		Diagnostics []diagnosticView `json:"diagnostics"`
	}
	postJSON(t, c, url+"/api/source/yaml", sourceRequest{File: "models/schema.yml", Text: "models:\n  - name: a\n    colums: []\n"}, &v)
	if !v.Schema || len(v.Diagnostics) != 1 || v.Diagnostics[0].Line != 2 || v.Diagnostics[0].Severity != "warning" || v.Diagnostics[0].Source != "dbt yaml" {
		t.Errorf("check = %+v, want colums marked on line 2", v)
	}
	postJSON(t, c, url+"/api/source/yaml", sourceRequest{File: "ci.yml", Text: "jobs: [\n"}, &v)
	if v.Schema || len(v.Diagnostics) != 0 {
		t.Errorf("check of a file with no schema = %+v", v)
	}
	if code := postStatus(t, c, url+"/api/source/yaml", sourceRequest{File: "../x.yml"}, nil); code != http.StatusForbidden {
		t.Errorf("a file outside the project answers %d, want 403", code)
	}
}

func TestSourceYAMLComplete(t *testing.T) {
	url, c := newDbtYAMLTest(t, "models: []\n")
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"a model's name", "models:\n  - name: |", []string{"customers", "orders"}},
		{"a seed's name", "seeds:\n  - name: co|", []string{"countries"}},
		{"a unit test's model", "unit_tests:\n  - name: é\n    model: |", []string{"customers", "orders"}},
		{"a ref", "models:\n  - name: orders\n    columns:\n      - name: id\n        data_tests:\n          - relationships: {to: ref('cu|", []string{"countries", "customers", "orders"}},
	} {
		if got := yamlLabels(t, c, url, "models/schema.yml", tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := yamlLabels(t, c, url, "models/schema.yml", "models:\n  - name: orders\n    co|"); !slices.Contains(got, "columns") {
		t.Errorf("a model's keys = %v, want columns in them", got)
	}
	if got := yamlLabels(t, c, url, "models/schema.yml", "models:\n  - name: orders\n    columns:\n      - name: |"); len(got) != 0 {
		t.Errorf("a column's name completes %v, want nothing", got)
	}
}

func TestSourceYAMLHover(t *testing.T) {
	url, c := newDbtYAMLTest(t, "models: []\n")
	text := "# é😀\nmodels:\n  - name: orders\n    access: public\n"
	var v struct {
		Key *configKeyView `json:"key"`
	}
	at := unitsAt(text, strings.Index(text, "access"))
	postJSON(t, c, url+"/api/source/configkey", sourceRequest{File: "models/schema.yml", Text: text, Offset: at}, &v)
	if v.Key == nil || v.Key.Path != "access" || v.Key.From != at || v.Key.To != at+6 || !slices.Contains(v.Key.Values, "protected") {
		t.Errorf("hover = %+v", v.Key)
	}
}

func TestSourceYAMLDataform(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workflow_settings.yaml"), []byte("defaultDataset: shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Backend: "dataform", Root: root, Engine: newFakeEngine(testGraph())}})
	const file = "workflow_settings.yaml"
	if got := yamlLabels(t, c, ts.URL, file, "defaultDataset: shop\ndefaultL|"); !slices.Contains(got, "defaultLocation") {
		t.Errorf("keys = %v, want defaultLocation in them", got)
	}
	var v struct {
		Schema      bool             `json:"schema"`
		Diagnostics []diagnosticView `json:"diagnostics"`
	}
	text := "defaultDatset: shop\n"
	postJSON(t, c, ts.URL+"/api/source/yaml", sourceRequest{File: file, Text: text}, &v)
	if !v.Schema || len(v.Diagnostics) != 1 || v.Diagnostics[0].Severity != "error" || !strings.Contains(v.Diagnostics[0].Message, "defaultDataset") {
		t.Errorf("check = %+v, want defaultDatset marked", v)
	}
	var h struct {
		Key *configKeyView `json:"key"`
	}
	postJSON(t, c, ts.URL+"/api/source/configkey", sourceRequest{File: file, Text: "defaultDataset: shop\n", Offset: 3}, &h)
	if h.Key == nil || h.Key.Path != "defaultDataset" || h.Key.Doc == "" {
		t.Errorf("hover = %+v", h.Key)
	}
}
