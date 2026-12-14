package impact

import (
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
)

const maxStaticDAGHops = 6

// StaticDAGReaders walks g's compiled dependency graph downstream of table to
// find project models that read column even when warehouse lineage (Dataplex,
// Unity Catalog, Snowflake) has not recorded them yet, and propagates column
// reads across multi-hop SELECT * views/models. dbt's ephemeral models are
// looked through (see throughEphemeral).
//
// Rules (designed for high precision):
//   - At hop 1 (direct dependents):
//     1. A model whose outermost SELECT * hands column on, followed through
//     its CTEs and subqueries (see readStar), emits ExactCopy, and the walk
//     goes on downstream of it.
//     2. One whose outermost SELECT * EXCEPT(column) / EXCLUDE(column) drops
//     it emits Other (BigQuery/Snowflake fail EXCEPT/EXCLUDE on a dropped
//     column), and the walk stops.
//     3. A view whose SQL mentions column emits TableOnly (views don't run
//     materialization jobs, so Dataplex often has no links for them), as
//     does any model with an outermost SELECT * that doesn't hand column on
//     but whose SQL mentions it or has a UNION it reaches. The mention may be
//     of another table's column, so verifyReaders dry runs these.
//   - At hops 2..maxStaticDAGHops (downstream of a SELECT * pass-through):
//     1. Another outermost SELECT * (not excluding column) emits ExactCopy and
//     keeps walking.
//     2. Any model whose SQL explicitly mentions column emits Other.
func StaticDAGReaders(g *project.Graph, table, column string) []lineage.ColumnLink {
	if g == nil || table == "" || column == "" {
		return nil
	}
	type hop struct {
		id    project.ActionID
		depth int
		via   []string
	}
	queue := []hop{{id: project.ActionID(table), depth: 0}}
	visited := map[project.ActionID]bool{project.ActionID(table): true}
	var out []lineage.ColumnLink
	emitted := map[string]int{} // where each model's link is in out
	emit := func(l lineage.ColumnLink) {
		if i, ok := emitted[l.Table]; ok {
			out[i] = l // a surer one, further down
			return
		}
		emitted[l.Table] = len(out)
		out = append(out, l)
	}

	leaf := column
	if dot := strings.LastIndexByte(column, '.'); dot >= 0 {
		leaf = column[dot+1:]
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= maxStaticDAGHops {
			continue
		}
		for _, dep := range throughEphemeral(g.Dependents(cur.id), g.Dependents) {
			if dep == nil || visited[dep.ID] {
				continue
			}
			if dep.Kind == project.KindAssertion || dep.Kind == project.KindTest ||
				dep.Kind == project.KindOperation || dep.Kind == project.KindPropertyGraph ||
				dep.Kind == project.KindDeclaration || dep.Kind == project.KindNotebook {
				continue
			}
			sql := actionSQL(dep)
			if strings.TrimSpace(sql) == "" {
				continue
			}
			mentionsCol := Mentions(sql, column) || (leaf != column && Mentions(sql, leaf))
			star := readStar(sql, leaf, otherTables(g, dep, cur.id))
			switch {
			case star.Forwards:
				visited[dep.ID] = true
				emit(lineage.ColumnLink{
					Table:          string(dep.ID),
					Column:         column,
					DependencyType: lineage.ExactCopy,
					PassThrough:    !mentionsCol,
					Via:            slices.Clone(cur.via),
				})
				nextVia := append(slices.Clone(cur.via), string(dep.ID))
				queue = append(queue, hop{id: dep.ID, depth: cur.depth + 1, via: nextVia})
			case star.Excludes, cur.depth > 0 && (mentionsCol || star.Star && star.IntoUnion):
				visited[dep.ID] = true
				emit(lineage.ColumnLink{
					Table:          string(dep.ID),
					DependencyType: lineage.Other,
					Via:            slices.Clone(cur.via),
				})
			case cur.depth == 0 && (mentionsCol && (star.Star || dep.Kind == project.KindView) || star.Star && star.IntoUnion):
				// Not visited: it may also read the column through another
				// model, which a dry run of this one wouldn't show.
				emit(lineage.ColumnLink{
					Table:          string(dep.ID),
					DependencyType: lineage.TableOnly,
				})
			}
		}
	}
	return out
}

// throughEphemeral is actions with each dbt ephemeral model replaced by its
// own next (its dependents, or its dependencies), through other ephemeral
// models too. One is never built: the compiled SQL of what reads it has it
// inlined, and so reads its tables itself.
func throughEphemeral(actions []*project.Action, next func(project.ActionID) []*project.Action) []*project.Action {
	var out []*project.Action
	seen := map[project.ActionID]bool{}
	for queue := slices.Clone(actions); len(queue) > 0; queue = queue[1:] {
		a := queue[0]
		if a == nil || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		if a.Kind == project.KindEphemeral {
			queue = append(queue, next(a.ID)...)
			continue
		}
		out = append(out, a)
	}
	return out
}

// DirectMentionCandidates returns direct (hop-1) dependents of table in g that
// produce a table/view/incremental/materialized-view and whose SQL mentions
// column (or its leaf name for nested STRUCT fields). Unlike StaticDAGReaders,
// this includes hop-1 tables and incremental models so dry-run verification can
// prove whether they break even when warehouse lineage fails or lags.
func DirectMentionCandidates(g *project.Graph, table, column string) []string {
	if g == nil || table == "" || column == "" {
		return nil
	}
	leaf := column
	if dot := strings.LastIndexByte(column, '.'); dot >= 0 {
		leaf = column[dot+1:]
	}
	seen := map[string]bool{}
	var out []string
	for _, dep := range throughEphemeral(g.Dependents(project.ActionID(table)), g.Dependents) {
		if dep == nil || dep.NoRun || dep.Disabled || string(dep.ID) == table || seen[string(dep.ID)] {
			continue
		}
		if !producesTable(dep) || dep.Kind == project.KindOperation {
			continue
		}
		sql := actionSQL(dep)
		if strings.TrimSpace(sql) == "" {
			continue
		}
		if Mentions(sql, column) || (leaf != column && Mentions(sql, leaf)) {
			seen[string(dep.ID)] = true
			out = append(out, string(dep.ID))
		}
	}
	slices.Sort(out)
	return out
}

type dagToken struct {
	text  string
	depth int
	start int
	end   int
}

func tokenizeDAGSQL(sql string) []dagToken {
	var toks []dagToken
	depth := 0
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			toks = append(toks, dagToken{text: "(", depth: depth, start: i, end: i + 1})
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			toks = append(toks, dagToken{text: ")", depth: depth, start: i, end: i + 1})
			i++
		case c == '*' || c == ',' || c == '.' || c == ';':
			toks = append(toks, dagToken{text: sql[i : i+1], depth: depth, start: i, end: i + 1})
			i++
		case c == '`':
			j := i + 1
			for j < len(sql) && sql[j] != '`' {
				j++
			}
			end := min(len(sql), j+1)
			toks = append(toks, dagToken{text: strings.ToLower(sql[i+1 : min(j, len(sql))]), depth: depth, start: i, end: end})
			i = end
		case isIdentChar(c):
			j := i + 1
			for j < len(sql) && isIdentChar(sql[j]) {
				j++
			}
			toks = append(toks, dagToken{text: strings.ToLower(sql[i:j]), depth: depth, start: i, end: j})
			i = j
		default:
			i++
		}
	}
	return toks
}

var selectListEndKeywords = map[string]bool{
	"from": true, "where": true, "group": true, "order": true, "limit": true,
	"union": true, "intersect": true, "except": true, "qualify": true, "having": true,
	"window": true, ";": true,
}

// inspectProjectionItem says whether a projection item is a wildcard (`*` or
// `<alias>.*`, never arithmetic like `a * b` or COUNT(*)) that keeps column,
// or one that names it in EXCEPT(...) or EXCLUDE(...).
func inspectProjectionItem(item []dagToken, stripped, column string) (propagates, excluded bool) {
	if len(item) == 0 {
		return false, false
	}
	depth := item[0].depth
	// Wildcard projection item must start with `*` or `<alias>.*` (or `<a>.<b>.*`).
	starIdx := -1
	if item[0].text == "*" && item[0].depth == depth {
		starIdx = 0
	} else {
		// Check <ident> (`.` <ident>)* `.` `*`
		k := 0
		for k+2 < len(item) && item[k].depth == depth && item[k+1].text == "." && item[k+1].depth == depth {
			if item[k+2].text == "*" && item[k+2].depth == depth {
				starIdx = k + 2
				break
			}
			k += 2
		}
	}
	if starIdx < 0 {
		return false, false
	}
	// Must not be followed by an arithmetic expression before EXCEPT/EXCLUDE/REPLACE.
	// Check for EXCEPT (...) or EXCLUDE (...) immediately after `*`.
	for k := starIdx + 1; k < len(item); k++ {
		if item[k].depth != depth {
			continue
		}
		if item[k].text == "except" || item[k].text == "exclude" {
			// Find the matching parenthesized list (or bare column for Snowflake EXCLUDE col).
			if k+1 < len(item) && item[k+1].text == "(" {
				pStart := item[k+1].end
				pEnd := len(stripped)
				for m := k + 2; m < len(item); m++ {
					if item[m].text == ")" && item[m].depth == depth {
						pEnd = item[m].start
						break
					}
				}
				if Mentions(stripped[pStart:pEnd], column) {
					return false, true
				}
			} else if k+1 < len(item) && strings.EqualFold(item[k+1].text, column) {
				return false, true
			}
		}
	}
	return true, false
}

// dependsOn says whether reader reads table in g, directly or through the
// actions it reads.
func dependsOn(g *project.Graph, reader, table project.ActionID) bool {
	seen := map[project.ActionID]bool{reader: true}
	queue := []project.ActionID{reader}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, dep := range g.Dependencies(id) {
			if dep == nil || seen[dep.ID] {
				continue
			}
			if dep.ID == table {
				return true
			}
			seen[dep.ID] = true
			queue = append(queue, dep.ID)
		}
	}
	return false
}
