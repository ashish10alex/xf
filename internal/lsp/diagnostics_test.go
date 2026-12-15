package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/backend/dbt"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// waitDiagnostics returns the next diagnostics published for path that
// satisfy ok, keeping other messages for later.
func (c *client) waitDiagnostics(path string, ok func([]Diagnostic) bool) []Diagnostic {
	c.t.Helper()
	uri := pathURI(path)
	check := func(m rawMsg) ([]Diagnostic, bool) {
		if m.Method != "textDocument/publishDiagnostics" {
			return nil, false
		}
		var p PublishDiagnosticsParams
		if err := json.Unmarshal(m.Params, &p); err != nil || p.URI != uri {
			return nil, false
		}
		return p.Diagnostics, ok(p.Diagnostics)
	}
	for i, m := range c.notes {
		if ds, match := check(m); match {
			c.notes = append(c.notes[:i], c.notes[i+1:]...)
			return ds
		}
	}
	for {
		m := c.next()
		if ds, match := check(m); match {
			return ds
		}
		if m.Method != "" {
			c.notes = append(c.notes, m)
		} else {
			if c.responses == nil {
				c.responses = map[string]rawMsg{}
			}
			c.responses[string(m.ID)] = m
		}
	}
}

func TestServeCompileDiagnostics(t *testing.T) {
	root := testdata(t, "projects", "compile_error")
	broken := loadGraph(t, "compile_error.json")
	fixed := *broken
	fixed.Errors = nil
	changes := make(chan struct{})
	var mu sync.Mutex
	next := broken
	c := startServer(t, Config{
		Compile: func(context.Context, string) (*project.Graph, error) {
			mu.Lock()
			defer mu.Unlock()
			return next, nil
		},
		Watch: func(context.Context, string) (<-chan struct{}, error) { return changes, nil },
	})
	c.initialize(root)
	missing := filepath.Join(root, "definitions", "missing_ref.sqlx")
	ds := c.waitDiagnostics(missing, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if d := ds[0]; d.Severity != severityError || d.Range.Start != (Position{2, 21}) || d.Range.End != (Position{2, 35}) || !strings.Contains(d.Message, "does_not_exist") || d.Source != "dataform compile" {
		t.Fatalf("got %+v", ds)
	}

	mu.Lock()
	next = &fixed
	mu.Unlock()
	changes <- struct{}{}
	c.waitDiagnostics(missing, func(ds []Diagnostic) bool { return len(ds) == 0 })
}

func TestServeDryRunDiagnostics(t *testing.T) {
	root := testdata(t, "projects", "navigation")
	report := filepath.Join(root, "definitions", "marts", "report.sqlx")
	var mu sync.Mutex
	var jobs []string
	cfg := fixtureConfig(t)
	cfg.DryRun = func(_ context.Context, project, location, query string) (*warehouse.Check, error) {
		mu.Lock()
		jobs = append(jobs, project+"/"+location)
		mu.Unlock()
		if strings.Contains(query, "dev_js_view") {
			return nil, &warehouse.APIError{Status: 404, Message: "Not found: Table demo-project:analytics.dev_js_view was not found in location EU"}
		}
		return &warehouse.Check{Bytes: 1 << 30, Accuracy: warehouse.AccuracyPrecise}, nil
	}
	c := startServer(t, cfg)
	c.initialize(root, encodingUTF8)
	c.open(report, "unsaved text is ignored: dry runs use what was compiled")
	ds := c.waitDiagnostics(report, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if len(ds) != 1 {
		t.Fatalf("got %+v", ds)
	}
	d := ds[0]
	joinLine := 17 // JOIN ${ref("js_view")} v USING (user_id)
	if d.Severity != severityError || d.Range.Start != (Position{joinLine, 5}) || d.Range.End != (Position{joinLine, 22}) || d.Source != "bigquery dry run" {
		t.Errorf("got %+v", d)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(jobs) == 0 || jobs[0] != "demo-project/" {
		t.Errorf("dry-run jobs in %v", jobs)
	}
}

func TestServeDryRunCostHint(t *testing.T) {
	root := testdata(t, "projects", "navigation")
	stg := filepath.Join(root, "definitions", "staging", "stg_events.sqlx")
	cfg := fixtureConfig(t)
	cfg.DryRun = func(context.Context, string, string, string) (*warehouse.Check, error) {
		return &warehouse.Check{Bytes: 3 << 30, Accuracy: warehouse.AccuracyPrecise}, nil
	}
	c := startServer(t, cfg)
	c.initialize(root)
	c.open(stg, "")
	ds := c.waitDiagnostics(stg, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if len(ds) != 1 || ds[0].Severity != severityHint || ds[0].Range.Start.Line != 0 || ds[0].Message != "Dry run: 3.00 GB processed (≈ $0.0183)" {
		t.Fatalf("got %+v", ds)
	}
	// Closing the file drops its dry-run diagnostics.
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": pathURI(stg)}})
	c.waitDiagnostics(stg, func(ds []Diagnostic) bool { return len(ds) == 0 })
}

func TestServeStaleDryRunsAreDropped(t *testing.T) {
	root := testdata(t, "projects", "navigation")
	stg := filepath.Join(root, "definitions", "staging", "stg_events.sqlx")
	g := loadGraph(t, "navigation.json")
	// The recompile changes stg_events' SQL, so it is dry-run afresh rather
	// than sharing the call still in flight.
	edited := withQuery(t, g, "stg_events.sqlx", "SELECT 2")
	changes := make(chan struct{})
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	var mu sync.Mutex
	compiles := 0
	cfg := Config{
		Compile: func(context.Context, string) (*project.Graph, error) {
			mu.Lock()
			defer mu.Unlock()
			if compiles++; compiles == 1 {
				return g, nil
			}
			return edited, nil
		},
		Watch: func(context.Context, string) (<-chan struct{}, error) { return changes, nil },
	}
	cfg.DryRun = func(_ context.Context, _, _, query string) (*warehouse.Check, error) {
		if query != "SELECT 2" {
			started <- struct{}{}
			<-release // ignores cancellation, like a slow network
			return nil, &warehouse.APIError{Status: 400, Message: "stale error at [5:3]"}
		}
		return &warehouse.Check{Bytes: 1 << 20, Accuracy: warehouse.AccuracyPrecise}, nil
	}
	c := startServer(t, cfg)
	c.initialize(root)
	c.open(stg, "")
	<-started
	changes <- struct{}{} // a new compile supersedes the dry run in flight
	ds := c.waitDiagnostics(stg, func(ds []Diagnostic) bool { return len(ds) > 0 })
	close(release)
	if len(ds) != 1 || !strings.Contains(ds[0].Message, "1.00 MB") {
		t.Fatalf("got %+v", ds)
	}
	c.request("unknown/flush", nil)
	for _, m := range c.notes {
		if strings.Contains(string(m.Params), "stale error") {
			t.Fatalf("published a superseded dry run: %s", m.Params)
		}
	}
}

// TestServeDryRunsAreCached checks that a recompile that leaves a file's SQL
// alone doesn't ask BigQuery again.
func TestServeDryRunsAreCached(t *testing.T) {
	root := testdata(t, "projects", "navigation")
	stg := filepath.Join(root, "definitions", "staging", "stg_events.sqlx")
	changes := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	cfg := fixtureConfig(t)
	cfg.Watch = func(context.Context, string) (<-chan struct{}, error) { return changes, nil }
	cfg.DryRun = func(context.Context, string, string, string) (*warehouse.Check, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return &warehouse.Check{Bytes: 1 << 20, Accuracy: warehouse.AccuracyPrecise}, nil
	}
	c := startServer(t, cfg)
	c.initialize(root)
	c.open(stg, "")
	c.waitDiagnostics(stg, func(ds []Diagnostic) bool { return len(ds) > 0 })
	changes <- struct{}{}
	c.waitDiagnostics(stg, func(ds []Diagnostic) bool { return len(ds) > 0 })
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("BigQuery calls = %d, want 1", calls)
	}
}

// withQuery copies g with the query of the action defined in the file named
// base replaced.
func withQuery(t *testing.T, g *project.Graph, base, query string) *project.Graph {
	t.Helper()
	out := *g
	out.Actions = maps.Clone(g.Actions)
	for id, a := range g.Actions {
		if filepath.Base(a.FileName) == base && a.Query != "" {
			copied := *a
			copied.Query = query
			out.Actions[id] = &copied
			return &out
		}
	}
	t.Fatalf("no query in %s", base)
	return nil
}

func TestServeCodeAction(t *testing.T) {
	c := startServer(t, fixtureConfig(t))
	c.initialize(testdata(t, "projects", "navigation"))
	d := Diagnostic{Range: Range{Start: Position{3, 4}, End: Position{3, 14}}, Severity: severityError, Message: "Unrecognized name: TORE_ID; Did you mean STORE_ID?", Data: &DiagnosticData{Fix: "STORE_ID"}}
	plain := Diagnostic{Range: Range{Start: Position{5, 0}, End: Position{5, 3}}, Severity: severityError, Message: "Syntax error"}
	resp := c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": "file:///p/a.sqlx"},
		"range":        d.Range,
		"context":      map[string]any{"diagnostics": []Diagnostic{d, plain}},
	})
	var got []CodeAction
	if err := json.Unmarshal(resp.Result, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "Replace with STORE_ID" || got[0].Kind != "quickfix" {
		t.Fatalf("got %+v", got)
	}
	edits := got[0].Edit.Changes["file:///p/a.sqlx"]
	if len(edits) != 1 || edits[0].Range != d.Range || edits[0].NewText != "STORE_ID" {
		t.Fatalf("edits %+v", edits)
	}
}

func TestServeCompletion(t *testing.T) {
	root := testdata(t, "projects", "navigation")
	file := filepath.Join(root, "definitions", "marts", "new.sqlx")
	c := startServer(t, fixtureConfig(t))
	if caps := c.initialize(root); caps.CompletionProvider == nil || !caps.CodeActionProvider {
		t.Fatalf("capabilities %+v", caps)
	}
	text := "config { type: \"view\" }\nSELECT 'é' FROM $stg"
	c.open(file, text)
	cursor := Position{Line: 1, Character: 20} // after $stg; é is one utf-16 unit
	resp := c.request("textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": pathURI(file)},
		"position":     cursor,
	})
	var list CompletionList
	if err := json.Unmarshal(resp.Result, &list); err != nil {
		t.Fatal(err)
	}
	var stg *CompletionItem
	for i := range list.Items {
		if list.Items[i].Label == "stg_events" {
			stg = &list.Items[i]
		}
	}
	if stg == nil || stg.Kind != completionKindReference || stg.FilterText != "$stg_events" || stg.Detail != "analytics · view" {
		t.Fatalf("items %+v", list.Items)
	}
	if want := (TextEdit{Range: Range{Start: Position{1, 16}, End: cursor}, NewText: `${ref("stg_events")}`}); *stg.TextEdit != want {
		t.Fatalf("edit %+v, want %+v", *stg.TextEdit, want)
	}
}

// A dbt model's dry-run errors land on the line of the .sql file that made
// the compiled SQL BigQuery complains about, with the same quick fix.
func TestServeDbtDryRunDiagnostics(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "examples", "dbt"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(testdata(t, "examples", "dbt-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := (&dbt.Backend{}).Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	c := startServer(t, Config{
		Compile: func(context.Context, string) (*project.Graph, error) { return g, nil },
		DryRun: func(_ context.Context, _, _, query string) (*warehouse.Check, error) {
			i := strings.Index(query, "amount) as lifetime_value")
			if i < 0 {
				return &warehouse.Check{Bytes: 1 << 20, Accuracy: warehouse.AccuracyPrecise}, nil
			}
			line, col := strings.Count(query[:i], "\n")+1, i-strings.LastIndex(query[:i], "\n")
			return nil, &warehouse.APIError{Status: 400, Message: fmt.Sprintf("Unrecognized name: amount; Did you mean amounts? at [%d:%d]", line, col)}
		},
		Dbt: func(r string) bool { return r == root },
	})
	c.initialize(root, encodingUTF8)
	model := filepath.Join(root, "models", "marts", "dim_customers.sql")
	c.open(model, "")
	ds := c.waitDiagnostics(model, func(ds []Diagnostic) bool { return len(ds) > 0 })
	var errs []Diagnostic
	for _, d := range ds {
		if d.Severity == severityError {
			errs = append(errs, d)
		}
	}
	// "    sum(p.amount) as lifetime_value" is line 15.
	if len(errs) != 1 || errs[0].Range != (Range{Start: Position{15, 10}, End: Position{15, 16}}) || errs[0].Source != "bigquery dry run" || errs[0].Data == nil || errs[0].Data.Fix != "amounts" {
		t.Fatalf("got %+v", ds)
	}
}

// A graph.yaml that a clean compile has no action from, as dataform CLIs
// before 3.0.65 compile it, gets a warning on its first line, gone once
// the compile has the graph.
func TestServeSkippedGraphWarning(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "definitions", "graphs", "graph.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		filepath.Join(root, "workflow_settings.yaml"): "defaultProject: p\ndefaultDataset: d\n",
		file: "version: 0.2.0.dev0/google\nsemantic_model: []\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	view := &project.Action{ID: "p.d.v", Target: project.Target{Database: "p", Schema: "d", Name: "v"}, Kind: project.KindView, FileName: "definitions/v.sqlx"}
	pg := &project.Action{ID: "p.d.g", Target: project.Target{Database: "p", Schema: "d", Name: "g"}, Kind: project.KindPropertyGraph, FileName: "definitions/graphs/graph.yaml"}
	changes := make(chan struct{})
	var mu sync.Mutex
	next := project.NewGraph([]*project.Action{view})
	c := startServer(t, Config{
		Compile: func(context.Context, string) (*project.Graph, error) {
			mu.Lock()
			defer mu.Unlock()
			return next, nil
		},
		Watch: func(context.Context, string) (<-chan struct{}, error) { return changes, nil },
	})
	c.initialize(root)
	ds := c.waitDiagnostics(file, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if d := ds[0]; len(ds) != 1 || d.Severity != severityWarning || d.Range.End != (Position{0, len("version: 0.2.0.dev0/google")}) ||
		!strings.Contains(d.Message, "3.0.65") || d.Source != "dataform compile" {
		t.Fatalf("got %+v", ds)
	}

	mu.Lock()
	next = project.NewGraph([]*project.Action{view, pg})
	mu.Unlock()
	changes <- struct{}{}
	c.waitDiagnostics(file, func(ds []Diagnostic) bool { return len(ds) == 0 })
}

// Databricks models never wake a SQL warehouse on open or save, offer an
// explicit "Check model on Databricks" code action, place Spark line/pos
// errors back onto the model's source file when executed, and clear stale
// check diagnostics on recompile.
func TestDatabricksOnDemandCheckCommand(t *testing.T) {
	root := t.TempDir()
	model := filepath.Join(root, "models", "orders.sql")
	if err := os.MkdirAll(filepath.Dir(model), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "select\n  order_id,\n  missing_col\nfrom {{ ref('stg_orders') }}\n"
	if err := os.WriteFile(model, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	compiled := "select\n  order_id,\n  missing_col\nfrom `main`.`shop`.`stg_orders`\n"
	orders := &project.Action{
		ID:       "main.shop.orders",
		Target:   project.Target{Database: "main", Schema: "shop", Name: "orders"},
		Kind:     project.KindTable,
		FileName: "models/orders.sql",
		Query:    compiled,
		SQL:      project.SQLCompiled,
	}
	g := project.NewGraph([]*project.Action{orders})
	g.Warehouse = project.Databricks

	changes := make(chan struct{})
	var mu sync.Mutex
	checkCalls := 0
	returnErr := true

	c := startServer(t, Config{
		Compile: func(context.Context, string) (*project.Graph, error) { return g, nil },
		Watch:   func(context.Context, string) (<-chan struct{}, error) { return changes, nil },
		Dbt:     func(r string) bool { return r == root },
		TablesFor: func(string, *project.Graph) *TableSource {
			return &TableSource{
				Name:      "Unity Catalog",
				Warehouse: "Databricks",
				Check: func(context.Context, string, string, string) (*warehouse.Check, error) {
					mu.Lock()
					checkCalls++
					fail := returnErr
					mu.Unlock()
					if fail {
						return nil, &warehouse.APIError{Status: 400, Message: "[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column cannot be resolved: `missing_col` line 3 pos 2"}
					}
					return &warehouse.Check{Schema: []warehouse.Column{{Name: "order_id", Type: "bigint"}, {Name: "total", Type: "double"}}}, nil
				},
			}
		},
	})
	caps := c.initialize(root, encodingUTF8)
	if caps.ExecuteCommandProvider == nil || !slices.Contains(caps.ExecuteCommandProvider.Commands, cmdCheckModel) {
		t.Fatalf("ExecuteCommandProvider = %+v, want %q", caps.ExecuteCommandProvider, cmdCheckModel)
	}

	c.open(model, src)
	// Wait for the initial compile to finish (definition awaitsFirstCompile).
	_ = c.definition(model, Position{})
	var actions []CodeAction
	resp := c.request("textDocument/codeAction", CodeActionParams{TextDocument: TextDocumentIdentifier{URI: pathURI(model)}})
	if err := json.Unmarshal(resp.Result, &actions); err != nil {
		t.Fatalf("unmarshal codeAction: %v (%s)", err, resp.Result)
	}
	mu.Lock()
	gotCalls := checkCalls
	mu.Unlock()
	if gotCalls != 0 {
		t.Fatalf("Check ran %d times automatically on open; must never wake Databricks unasked", gotCalls)
	}
	var checkAction *CodeAction
	for i := range actions {
		if actions[i].Command != nil && actions[i].Command.Command == cmdCheckModel {
			checkAction = &actions[i]
			break
		}
	}
	if checkAction == nil || checkAction.Title != "Check model on Databricks" {
		t.Fatalf("codeActions = %+v, want Check model on Databricks action", actions)
	}

	// Execute xf.checkModel: Spark line 3 pos 2 maps to line 2 (0-based), col 2..13 ("missing_col").
	if r := c.request("workspace/executeCommand", map[string]any{
		"command":   cmdCheckModel,
		"arguments": []any{pathURI(model)},
	}); r.Error != nil {
		t.Fatalf("executeCommand error = %+v", r.Error)
	}
	ds := c.waitDiagnostics(model, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if len(ds) != 1 || ds[0].Severity != severityError || ds[0].Range != (Range{Start: Position{2, 2}, End: Position{2, 13}}) {
		t.Fatalf("error diagnostics = %+v, want error on missing_col (line 2, 2..13)", ds)
	}

	// Recompiling clears stale on-demand check diagnostics without waking the warehouse.
	changes <- struct{}{}
	c.waitDiagnostics(model, func(ds []Diagnostic) bool { return len(ds) == 0 })
	mu.Lock()
	if checkCalls != 1 {
		t.Fatalf("recompile woke warehouse: checkCalls=%d, want 1", checkCalls)
	}
	returnErr = false
	mu.Unlock()

	// Running xf.checkModel again when clean reports "Check: OK (2 columns)".
	if r := c.request("workspace/executeCommand", map[string]any{
		"command":   cmdCheckModel,
		"arguments": []any{pathURI(model)},
	}); r.Error != nil {
		t.Fatalf("executeCommand clean error = %+v", r.Error)
	}
	ds = c.waitDiagnostics(model, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if len(ds) != 1 || ds[0].Severity != severityHint || ds[0].Message != "Check: OK (2 columns)" {
		t.Fatalf("clean diagnostics = %+v, want Hint 'Check: OK (2 columns)'", ds)
	}
}

func TestServeDryRunDisablePreOps(t *testing.T) {
	root := t.TempDir()
	model := filepath.Join(root, "definitions", "orders.sqlx")
	if err := os.MkdirAll(filepath.Dir(model), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "config { type: \"table\" }\npre_operations {\n  DELETE FROM `p.d.orders` WHERE TRUE\n}\nSELECT 1 AS id\n"
	if err := os.WriteFile(model, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	g := project.NewGraph([]*project.Action{{
		ID:       "p.d.orders",
		Target:   project.Target{Database: "p", Schema: "d", Name: "orders"},
		Kind:     project.KindTable,
		FileName: "definitions/orders.sqlx",
		PreOps:   []string{"DELETE FROM `p.d.orders` WHERE TRUE"},
		Query:    "SELECT 1 AS id",
	}})
	g.DefaultDatabase = "p"

	var mu sync.Mutex
	var seen []string
	c := startServer(t, Config{
		Compile: func(context.Context, string) (*project.Graph, error) { return g, nil },
		DryRun: func(_ context.Context, _, _, query string) (*warehouse.Check, error) {
			mu.Lock()
			seen = append(seen, query)
			mu.Unlock()
			return &warehouse.Check{Bytes: 1024, Accuracy: warehouse.AccuracyPrecise}, nil
		},
		DisableDryRunPreOps: func(string) bool { return true },
	})
	c.initialize(root, encodingUTF8)
	c.open(model, src)
	ds := c.waitDiagnostics(model, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if len(ds) != 1 || ds[0].Severity != severityHint {
		t.Fatalf("diagnostics = %+v, want cost hint", ds)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "SELECT 1 AS id" {
		t.Fatalf("dry-run SQLs = %q, want only [\"SELECT 1 AS id\"]", seen)
	}
}
