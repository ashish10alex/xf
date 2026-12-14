package dbt

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/lineage"
)

// lineageManifest has model b reading model a and the source raw.r, and c
// reading b.
const lineageManifest = `{
  "metadata": {"dbt_version": "2.0.9"},
  "nodes": {
    "model.p.a": {"unique_id": "model.p.a", "resource_type": "model", "name": "a", "database": "d", "schema": "s", "alias": "a", "original_file_path": "models/a.sql", "config": {"materialized": "view"}},
    "model.p.b": {"unique_id": "model.p.b", "resource_type": "model", "name": "b", "database": "d", "schema": "s", "alias": "b_v1", "original_file_path": "models/b.sql", "config": {"materialized": "table"}},
    "model.p.c": {"unique_id": "model.p.c", "resource_type": "model", "name": "c", "database": "d", "schema": "s", "alias": "c", "original_file_path": "models/c.sql", "config": {"materialized": "table"}},
    "model.p.e": {"unique_id": "model.p.e", "resource_type": "model", "name": "e", "database": "d", "schema": "s", "alias": "e", "original_file_path": "models/e.sql", "config": {"materialized": "ephemeral"}}
  },
  "sources": {
    "source.p.raw.r": {"unique_id": "source.p.raw.r", "resource_type": "source", "name": "r", "source_name": "raw", "database": "d", "schema": "raw", "identifier": "r_tbl", "original_file_path": "models/s.yml"}
  }
}`

const (
	lineageEdges = `{"parent":"model.p.a","parent_column":"id","child":"model.p.b","child_column":"id","kind":"copy"},` +
		`{"parent":"source.p.raw.r","parent_column":"x","child":"model.p.b","child_column":"y","kind":"mod"},` +
		`{"parent":"model.p.gone","parent_column":"x","child":"model.p.b","child_column":"y","kind":"mod"}`
	analysedAB = `{"parent":"","parent_column":"","child":"model.p.a","child_column":"","kind":"xf_analysed"},` +
		`{"parent":"","parent_column":"","child":"model.p.b","child_column":"","kind":"xf_analysed"}`
	analysedC = `{"parent":"","parent_column":"","child":"model.p.c","child_column":"","kind":"xf_analysed"}`
)

func TestColumnLineage(t *testing.T) {
	run := func(t *testing.T, env map[string]string) (*lineage.Compiled, []string, error) {
		t.Helper()
		env["FAKE_DBT_PARSE"] = lineageManifest
		b, calls := fakeBackend(t, false, env)
		data, err := b.ColumnLineage(t.Context(), t.TempDir(), t.TempDir())
		if err != nil {
			return nil, calls(), err
		}
		out := new(lineage.Compiled)
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
		return out, calls(), nil
	}

	t.Run("names the tables", func(t *testing.T) {
		got, calls, err := run(t, map[string]string{"FAKE_DBT_COMPILE": lineageManifest, "FAKE_DBT_SHOW": "[" + lineageEdges + "," + analysedAB + "," + analysedC + "]"})
		if err != nil {
			t.Fatal(err)
		}
		want := []lineage.CompiledEdge{
			{Parent: "d.s.a", ParentColumn: "id", Child: "d.s.b_v1", ChildColumn: "id", Kind: "copy"},
			{Parent: "d.raw.r_tbl", ParentColumn: "x", Child: "d.s.b_v1", ChildColumn: "y", Kind: "mod"},
		}
		if !slices.Equal(got.Edges, want) || got.Warning != "" {
			t.Errorf("got %+v, warning %q", got.Edges, got.Warning)
		}
		// Parsed first, to see that compiling runs no hooks
		if !slices.Equal(calls, []string{"parse", "compile", "show"}) {
			t.Errorf("ran %v", calls)
		}
	})
	// dbt exits 0 when it can't read a source's schema, and leaves what
	// reads it out of the lineage
	t.Run("says which models are missing", func(t *testing.T) {
		got, _, err := run(t, map[string]string{"FAKE_DBT_COMPILE": lineageManifest, "FAKE_DBT_SHOW": "[" + lineageEdges + "," + analysedAB + "]",
			"FAKE_DBT_LOG": `{"info":{"name":"RemoteError","level":"warn","msg":"[warning] Failed to download source schema for 'r'\nmore"}}`})
		if err != nil {
			t.Fatal(err)
		}
		if w := got.Warning; !strings.Contains(w, "1 model(s)") || !strings.HasSuffix(w, ": c. dbt said: Failed to download source schema for 'r'") {
			t.Errorf("warning %q", w)
		}
	})
	t.Run("keeps what a failed compile has", func(t *testing.T) {
		got, _, err := run(t, map[string]string{"FAKE_DBT_COMPILE": lineageManifest, "FAKE_DBT_COMPILE_EXIT": "1", "FAKE_DBT_SHOW": "[" + lineageEdges + "," + analysedAB + "]",
			"FAKE_DBT_LOG": `{"info":{"level":"error","msg":"[error] No column nope"}}`})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Edges) != 2 || !strings.Contains(got.Warning, "No column nope") {
			t.Errorf("got %+v", got)
		}
	})
	// An empty answer is not "no readers"
	t.Run("no lineage is an error", func(t *testing.T) {
		if _, _, err := run(t, map[string]string{"FAKE_DBT_COMPILE": lineageManifest, "FAKE_DBT_SHOW": "[]"}); err == nil {
			t.Error("no error")
		}
	})
	t.Run("a hook stops it", func(t *testing.T) {
		b, calls := fakeBackend(t, false, map[string]string{"FAKE_DBT_PARSE": hookManifest})
		if _, err := b.ColumnLineage(t.Context(), t.TempDir(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "dbtCompileWithHooks") {
			t.Errorf("got %v", err)
		}
		if got := calls(); !slices.Equal(got, []string{"parse"}) {
			t.Errorf("ran %v, want only parse", got)
		}
	})
	t.Run("dbt-core has none", func(t *testing.T) {
		b, calls := fakeBackend(t, false, map[string]string{"FAKE_DBT_VERSION": "Core:\n  - installed: 1.12.5"})
		if _, err := b.ColumnLineage(t.Context(), t.TempDir(), t.TempDir()); err == nil || !strings.Contains(err.Error(), "needs dbt v2") {
			t.Errorf("got %v", err)
		}
		if got := calls(); len(got) != 0 {
			t.Errorf("ran %v", got)
		}
	})
}
