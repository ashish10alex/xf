package lineage

import (
	"cmp"
	"slices"
	"strings"
	"sync"
)

// Compiled is column lineage a tool worked out from a project's SQL rather
// than from the jobs that ran it: dbt v2's (see dbt.Backend.ColumnLineage).
// It knows only the project's own models, and it misses some reads (a
// column named in SELECT * EXCEPT or in a PIVOT), so a reader it doesn't
// have proves nothing.
type Compiled struct {
	Edges []CompiledEdge `json:"edges"`
	// Warning says what the lineage leaves out, "" when nothing known.
	Warning string `json:"warning,omitempty"`

	once   sync.Once
	byFrom map[string][]CompiledEdge
}

// CompiledEdge is a column of Parent that Child reads. Tables are
// project.dataset.table.
type CompiledEdge struct {
	Parent       string `json:"parent"`
	ParentColumn string `json:"parentColumn"`
	Child        string `json:"child"`
	ChildColumn  string `json:"childColumn,omitempty"`
	// Kind is dbt's word for how: EdgeCopy, "mod" (an expression) or
	// EdgeScan.
	Kind string `json:"kind"`
}

const (
	// EdgeCopy is a column handed on unchanged.
	EdgeCopy = "copy"
	// EdgeScan is a column the query only filters, joins or groups by. It is
	// recorded against every column the query returns.
	EdgeScan = "scan"
)

func compiledKey(table, column string) string { return table + "#" + strings.ToLower(column) }

// Readers is the models that read table.column: a link for each column they
// build from it, or a single one with no column for a model that only
// filters or joins by it.
func (c *Compiled) Readers(table, column string) []ColumnLink {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.byFrom = map[string][]CompiledEdge{}
		for _, e := range c.Edges {
			k := compiledKey(e.Parent, e.ParentColumn)
			c.byFrom[k] = append(c.byFrom[k], e)
		}
	})
	edges := c.byFrom[compiledKey(table, column)]
	built := map[string]bool{}
	for _, e := range edges {
		built[e.Child] = built[e.Child] || e.Kind != EdgeScan
	}
	type key struct {
		table, column string
		dep           DependencyType
	}
	seen := map[key]bool{}
	var out []ColumnLink
	for _, e := range edges {
		l := ColumnLink{Table: e.Child, Column: e.ChildColumn, DependencyType: Other, Compiled: true}
		switch {
		case e.Child == table: // an incremental model reads itself
			continue
		case e.Kind == EdgeCopy:
			l.DependencyType = ExactCopy
		case e.Kind == EdgeScan && built[e.Child]:
			continue
		case e.Kind == EdgeScan:
			l.Column = ""
		}
		k := key{l.Table, l.Column, l.DependencyType}
		if !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b ColumnLink) int {
		return cmp.Or(cmp.Compare(a.Table, b.Table), cmp.Compare(a.Column, b.Column), cmp.Compare(a.DependencyType, b.DependencyType))
	})
	return out
}
