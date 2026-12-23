package impact

import (
	"regexp"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
)

// GraphReaders is the Dataform property graphs of g that read column of
// table, or table itself when column is "". BigQuery lineage doesn't
// record what CREATE PROPERTY GRAPH reads, so they come from the compile.
//
// A graph reads a column that a property's expression names (as the
// property, an exact copy when the property is the column itself), that
// its node exposes with PROPERTIES ALL COLUMNS (as a property of the same
// name), or that it names as a key or an edge's source or destination
// column (with no column of its own). A metric reads only the graph's own
// properties, so it reads what the properties it is made of read, through
// other metrics too (AGG). Either way the graph loses what its
// queries read, and a key or a named property fails its rebuild.
func GraphReaders(g *project.Graph, table, column string) []lineage.ColumnLink {
	if g == nil {
		return nil
	}
	var out []lineage.ColumnLink
	for _, a := range g.Actions {
		if a.Kind != project.KindPropertyGraph {
			continue
		}
		out = append(out, graphReads(a, table, column)...)
	}
	return out
}

func graphReads(a *project.Action, table, column string) []lineage.ColumnLink {
	link := func(col string, dep lineage.DependencyType) lineage.ColumnLink {
		return lineage.ColumnLink{Table: string(a.ID), Column: col, DependencyType: dep}
	}
	var out []lineage.ColumnLink
	named := false
	for _, t := range a.GraphTables {
		if string(t.Source.ID()) != table {
			continue
		}
		if column == "" {
			return []lineage.ColumnLink{link("", lineage.Other)}
		}
		out = append(out, propertyReads(t.Properties, column, link)...)
		if t.AllColumns {
			out = append(out, link(column, lineage.ExactCopy))
		}
		for _, c := range t.Columns {
			named = named || strings.EqualFold(strings.Trim(c, "`"), column)
		}
	}
	if named && len(out) == 0 {
		out = append(out, link("", lineage.Other))
	}
	return out
}

// propertyReads links the properties that read column: those whose
// expression names it, and the metrics made of them. BigQuery resolves the
// names in a metric to the node's properties alone, never to its table's
// columns, so a metric doesn't read a column a property only shares its
// name with.
func propertyReads(props []project.GraphProperty, column string, link func(string, lineage.DependencyType) lineage.ColumnLink) []lineage.ColumnLink {
	out := make([]lineage.ColumnLink, len(props))
	var reading []string // the properties found to read column
	for i, p := range props {
		switch {
		case isMeasure(p):
			continue
		case strings.EqualFold(strings.Trim(p.Expression, "`"), column):
			out[i] = link(p.Name, lineage.ExactCopy)
		case Mentions(withoutCalls(p.Expression), column):
			out[i] = link(p.Name, lineage.Other)
		default:
			continue
		}
		reading = append(reading, p.Name)
	}
	// Each name found is looked for in the metrics not found yet, those
	// found on the way included.
	for n := 0; n < len(reading); n++ {
		for i, p := range props {
			if out[i].Table == "" && isMeasure(p) && Mentions(withoutCalls(p.Expression), strings.Trim(reading[n], "`")) {
				out[i] = link(p.Name, lineage.Other)
				reading = append(reading, p.Name)
			}
		}
	}
	return slices.DeleteFunc(out, func(l lineage.ColumnLink) bool { return l.Table == "" })
}

var measure = regexp.MustCompile(`(?i)^\s*MEASURE\s*\(`)

// isMeasure says a property is a metric, which Dataform compiles to
// MEASURE(<expression>).
func isMeasure(p project.GraphProperty) bool { return measure.MatchString(p.Expression) }

var call = regexp.MustCompile(`\b\w+\s*\(`)

// withoutCalls drops the names of the functions expression calls, which may
// be a column's too: the COUNT of COUNT(id).
func withoutCalls(expression string) string { return call.ReplaceAllString(expression, "(") }
