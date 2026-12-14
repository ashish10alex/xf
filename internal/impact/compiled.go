package impact

import (
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
)

// withCompiled adds to links, the readers of table.column that
// StaticDAGReaders found, the ones compiled lineage has: those of the column
// itself, and those of each SELECT * model that hands it on. renamed are the
// new names of the tables the branch renames, by the ones the lineage was
// compiled with.
//
// It only adds. The lineage misses some reads, so one it lacks stays, and a
// reader both found keeps the link found first unless that one was a guess
// (TableOnly).
//
// dbt records a STRUCT column but not which of its fields is read, so the
// readers of a nested field are TableOnly: they may read another.
func withCompiled(links []lineage.ColumnLink, compiled *lineage.Compiled, table, column string, renamed map[string]string) []lineage.ColumnLink {
	if compiled == nil || column == "" {
		return links
	}
	type from struct {
		table, column string
		via           []string
	}
	froms := []from{{table, column, nil}}
	known := map[string]bool{table: true}
	for old, to := range renamed {
		if to == table {
			froms = append(froms, from{old, column, nil})
		}
	}
	for _, l := range links {
		if l.DependencyType != lineage.TableOnly {
			known[l.Table] = true
		}
		if l.DependencyType == lineage.ExactCopy && l.Column != "" {
			froms = append(froms, from{l.Table, l.Column, append(slices.Clone(l.Via), l.Table)})
		}
	}
	found := map[string][]lineage.ColumnLink{}
	var order []string
	for _, f := range froms {
		top, _, nested := strings.Cut(f.column, ".")
		at := map[string][]lineage.ColumnLink{}
		for _, l := range compiled.Readers(f.table, top) {
			if known[l.Table] || known[renamed[l.Table]] {
				continue
			}
			l.Via = f.via
			if nested {
				l.Column, l.DependencyType = "", lineage.TableOnly
				at[l.Table] = []lineage.ColumnLink{l}
				continue
			}
			at[l.Table] = append(at[l.Table], l)
		}
		for t, ls := range at {
			if _, ok := found[t]; !ok {
				order = append(order, t)
			}
			// The last one wins: read through a SELECT * model too, it
			// breaks even when a dry run clears its own read.
			found[t] = ls
		}
	}
	out := slices.DeleteFunc(slices.Clone(links), func(l lineage.ColumnLink) bool {
		return found[l.Table] != nil && l.DependencyType == lineage.TableOnly
	})
	slices.Sort(order)
	for _, t := range order {
		out = append(out, found[t]...)
	}
	return out
}
