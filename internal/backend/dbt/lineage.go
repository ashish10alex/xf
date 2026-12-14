package dbt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
)

// kindAnalysed marks lineageQuery's rows that name a node dbt analysed.
const kindAnalysed = "xf_analysed"

// lineageQuery reads the column lineage of dbt's Information Schema, and
// which nodes dbt analysed: those whose columns it inferred types for. dbt
// runs it itself, on the metadata the last compile left in the target
// directory, and asks the warehouse nothing.
const lineageQuery = `select distinct parent_node_unique_id as parent, parent_column_name as parent_column, ` +
	`child_node_unique_id as child, child_column_name as child_column, evolution as kind ` +
	`from {{ info_schema('column_lineage') }} ` +
	`union all select distinct '', '', node_unique_id, '', '` + kindAnalysed + `' ` +
	`from {{ info_schema('node_columns') }} where data_type_inferred is not null`

// ColumnLineage is the JSON of the column lineage (a lineage.Compiled) dbt
// v2 works out for the snapshot in dir of the project at root. Like
// CompiledBase it runs from root and refuses a snapshot with on-run hooks
// unless CompileWithHooks.
//
// Only a compile with strict static analysis has lineage. It reads the
// schemas of the project's sources from the warehouse, and fails on SQL a
// plain compile lets through, so it is a compile of its own. A model it
// fails on, or whose source it can't read (which is no failure to dbt), has
// no lineage, nor have those downstream: the Warning names them.
func (b *Backend) ColumnLineage(ctx context.Context, root, dir string) ([]byte, error) {
	if major, version := b.version(ctx); major == 1 {
		return nil, fmt.Errorf("%s has no column lineage: it needs dbt v2", version)
	}
	parent := b.variantDir(root)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(parent, "lineage-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	if err := b.refuseHooks(ctx, root, dir, work); err != nil {
		return nil, err
	}
	compiled, err := b.invoke(ctx, root, dir, work, "compile", "--static-analysis", "strict", "--generate-info-schema")
	if err != nil {
		return nil, err
	}
	if compiled.manifest == nil {
		return nil, b.failure(compiled, "compile")
	}
	m, err := parseManifest(compiled.manifest)
	if err != nil {
		return nil, err
	}
	shown, err := b.invoke(ctx, root, dir, work, "show", "--inline", lineageQuery, "--limit", "-1", "--output", "json")
	if err != nil {
		return nil, err
	}
	rows, err := shownRows(shown.stdout)
	if err != nil || shown.failed != nil {
		if compiled.failed != nil {
			return nil, b.failure(compiled, "compile")
		}
		if shown.failed != nil {
			return nil, b.failure(shown, "show")
		}
		return nil, err
	}
	if compiled.failed != nil && len(rows) == 0 {
		return nil, b.failure(compiled, "compile")
	}
	out := &lineage.Compiled{Edges: m.lineageEdges(rows)}
	if missing := m.notAnalysed(rows); len(missing) > 0 {
		names := strings.Join(missing[:min(len(missing), 5)], ", ")
		if n := len(missing) - 5; n > 0 {
			names += fmt.Sprintf(" and %d more", n)
		}
		out.Warning = fmt.Sprintf("dbt worked out no column lineage for %d model(s), so its lineage may miss what they read: %s", len(missing), names)
		why := unreadSource(compiled.stdout)
		if compiled.failed != nil {
			why = b.failure(compiled, "compile").Error()
		}
		if why != "" {
			out.Warning += ". dbt said: " + strings.ReplaceAll(why, "\n", "; ")
		}
	}
	if len(out.Edges) == 0 {
		// dbt says nothing of lineage it didn't work out: an empty answer
		// isn't "no readers".
		return nil, errors.New(cmp.Or(out.Warning, "dbt worked out no column lineage"))
	}
	return json.Marshal(out)
}

type lineageRow struct {
	Parent       string `json:"parent"`
	ParentColumn string `json:"parent_column"`
	Child        string `json:"child"`
	ChildColumn  string `json:"child_column"`
	Kind         string `json:"kind"`
}

// shownRows are the rows dbt show --output json printed: with --log-format
// json, a JSON array in the message of a ShowNode event.
func shownRows(stdout []byte) ([]lineageRow, error) {
	for line := range bytes.Lines(stdout) {
		var ev struct {
			Info struct {
				Name string `json:"name"`
				Msg  string `json:"msg"`
			} `json:"info"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Info.Name != "ShowNode" {
			continue
		}
		var rows []lineageRow
		if err := json.Unmarshal([]byte(strings.TrimSpace(ev.Info.Msg)), &rows); err != nil {
			return nil, fmt.Errorf("reading dbt's column lineage: %w", err)
		}
		return rows, nil
	}
	return nil, errors.New("dbt show printed no column lineage")
}

// notAnalysed names the models and snapshots rows doesn't mark analysed, in
// order. Ephemeral models are left out: their reads are their readers'.
func (m *manifest) notAnalysed(rows []lineageRow) []string {
	analysed := map[string]bool{}
	for _, r := range rows {
		if r.Kind == kindAnalysed {
			analysed[r.Child] = true
		}
	}
	var out []string
	for _, id := range sortedKeys(m.Nodes) {
		n := m.Nodes[id]
		if (n.ResourceType == "model" || n.ResourceType == "snapshot") && !ephemeral(n) && !analysed[id] {
			out = append(out, target(n).Name)
		}
	}
	return out
}

// unreadSource is dbt's first warning that it couldn't read a source's
// schema, "" when it logged none.
func unreadSource(stdout []byte) string {
	for line := range bytes.Lines(stdout) {
		var ev struct {
			Info struct {
				Name string `json:"name"`
				Msg  string `json:"msg"`
			} `json:"info"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.Info.Name == "RemoteError" {
			msg, _, _ := strings.Cut(stripANSI(ev.Info.Msg), "\n")
			return strings.TrimSpace(strings.TrimPrefix(msg, "[warning]"))
		}
	}
	return ""
}

// lineageEdges names the tables of rows' nodes, leaving out the nodes the
// manifest doesn't have.
func (m *manifest) lineageEdges(rows []lineageRow) []lineage.CompiledEdge {
	tables := map[string]string{}
	for _, nodes := range []map[string]node{m.Nodes, m.Sources} {
		for id, n := range nodes {
			if kind, ok := nodeKind(n); ok && kind != project.KindExposure {
				tables[id] = string(target(n).ID())
			}
		}
	}
	var out []lineage.CompiledEdge
	for _, r := range rows {
		parent, child := tables[r.Parent], tables[r.Child]
		if parent == "" || child == "" || r.ParentColumn == "" {
			continue
		}
		out = append(out, lineage.CompiledEdge{Parent: parent, ParentColumn: r.ParentColumn, Child: child, ChildColumn: r.ChildColumn, Kind: r.Kind})
	}
	return out
}
