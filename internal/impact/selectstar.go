package impact

import (
	"maps"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/project"
)

// starRead is what a query's outermost SELECT * does with a column of a
// table it reads (see readStar).
type starRead struct {
	// Star: an outermost projection has a wildcard (* or <alias>.*).
	Star bool
	// Forwards: a wildcard hands the column on, or there is no telling.
	Forwards bool
	// Excludes: a wildcard that would hand it on names it in EXCEPT(...) or
	// EXCLUDE(...), which fails once the column is gone.
	Excludes bool
	// IntoUnion: a wildcard hands the column to one side of a UNION,
	// INTERSECT or EXCEPT, whose sides have to have as many columns.
	IntoUnion bool
}

// readStar follows the outermost SELECT * of sql to where its rows come
// from, through the CTEs and subqueries it selects from: `WITH final AS
// (SELECT id FROM t) SELECT * FROM final` hands on id alone. others are the
// other tables sql reads (see otherTables), whose columns aren't this one.
//
// It only says a column isn't handed on when it can tell: whatever it can't
// resolve (a table function, an alias it doesn't know, a table in neither)
// counts as Forwards.
func readStar(sql, column string, others map[string]bool) starRead {
	stripped := project.StripSQL(sql, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true})
	s := starScan{sql: stripped, toks: tokenizeDAGSQL(stripped), column: column, others: others}
	out := s.query(0, len(s.toks), 0, nil)
	out.IntoUnion = s.intoUnion
	return out.starRead
}

// otherTables are the tables a reads besides table, as readStar takes them.
func otherTables(g *project.Graph, a *project.Action, table project.ActionID) map[string]bool {
	out := map[string]bool{}
	for _, dep := range throughEphemeral(g.Dependencies(a.ID), g.Dependencies) {
		if dep != nil && !strings.EqualFold(string(dep.ID), string(table)) {
			out[strings.ToLower(string(dep.ID))] = true
		}
	}
	return out
}

// passesOn says whether sql, which a runs, may take column of table without
// naming it: a SELECT * that hands it on or puts it in a UNION, or, for a
// field of a STRUCT, a read of the whole STRUCT. via are the SELECT * hops
// between table and a, when it reads table through them.
func passesOn(g *project.Graph, a *project.Action, sql string, table project.ActionID, column string, via []string) bool {
	top, _, nested := strings.Cut(column, ".")
	others := otherTables(g, a, table)
	for _, v := range via {
		delete(others, strings.ToLower(v))
	}
	star := readStar(sql, top, others)
	return star.Forwards || star.IntoUnion || nested && readsWholeStruct(sql, column)
}

// readsWholeStruct says whether sql names a STRUCT that the nested field
// column is in, without going on to one of its fields: `address` or
// `address.*` for address.zip, not `address.city`. An alias given with AS and
// the list of a SELECT * EXCEPT(...) don't count.
func readsWholeStruct(sql, column string) bool {
	s := starScan{sql: project.StripSQL(sql, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true})}
	s.toks = tokenizeDAGSQL(s.sql)
	parts := strings.Split(strings.ToLower(column), ".")
	for i := 0; i < len(s.toks); i++ {
		if s.is(i, "except", "exclude") && i > 0 && s.toks[i-1].text == "*" && i+1 < len(s.toks) && s.toks[i+1].text == "(" {
			i = s.closing(i+1, len(s.toks))
			continue
		}
		if s.toks[i].text != parts[0] || i > 0 && s.is(i-1, "as") {
			continue
		}
		n := 1 // how many of parts are named from here
		for n < len(parts) && i+2 < len(s.toks) && s.toks[i+1].text == "." && s.toks[i+2].text == parts[n] {
			i, n = i+2, n+1
		}
		field := i+2 < len(s.toks) && s.toks[i+1].text == "." && s.toks[i+2].text != "*"
		if n < len(parts) && !field {
			return true
		}
	}
	return false
}

type starScan struct {
	sql       string
	toks      []dagToken
	column    string
	others    map[string]bool
	intoUnion bool
}

// starQuery is what query found: selects counts the SELECTs at its depth.
type starQuery struct {
	starRead
	selects int
}

// starSource is one table, CTE or subquery of a FROM.
type starSource struct {
	alias    string
	forwards bool
}

// query reads the SELECTs at depth in toks[lo:hi]. ctes says, for each CTE
// in scope, whether it hands the column on.
func (s *starScan) query(lo, hi, depth int, ctes map[string]bool) starQuery {
	var out starQuery
	outer, setOp := ctes, false
	for i := lo; i < hi; {
		if s.toks[i].depth != depth {
			i++
			continue
		}
		switch {
		case s.toks[i].text == ";":
			ctes = outer
			i++
		case s.startsCTE(i, hi):
			ctes, i = s.with(i, hi, depth, ctes)
		case s.is(i, "select"):
			out.selects++
			i = s.selectFrom(i, hi, depth, ctes, &out.starRead)
		case s.is(i, "union", "intersect", "except"):
			setOp = true
			i++
		case depth > 0 && s.toks[i].text == "(":
			// A side of a UNION in brackets
			end := s.closing(i, hi)
			in := s.query(i+1, end, depth+1, ctes)
			out.selects += in.selects
			out.Star = out.Star || in.Star
			out.Forwards = out.Forwards || in.Forwards
			out.Excludes = out.Excludes || in.Excludes
			i = end + 1
		default:
			i++
		}
	}
	if setOp && out.Forwards {
		s.intoUnion = true
	}
	if out.Forwards {
		out.Excludes = false
	}
	return out
}

// subquery says whether the query in the brackets that open at toks[open]
// hands the column on.
func (s *starScan) subquery(open, hi int, ctes map[string]bool) bool {
	q := s.query(open+1, s.closing(open, hi), s.toks[open].depth+1, ctes)
	return q.selects == 0 || q.Forwards // no SELECT: a join in brackets, say
}

// startsCTE says whether toks[i] is the WITH of a list of CTEs, not of
// UNNEST(...) WITH OFFSET.
func (s *starScan) startsCTE(i, hi int) bool {
	if !s.is(i, "with") {
		return false
	}
	i++
	if i < hi && s.is(i, "recursive") {
		i++
	}
	_, ok := s.cteBody(i, hi)
	return ok
}

// cteBody is the bracket that opens the body of the CTE named by toks[i].
func (s *starScan) cteBody(i, hi int) (int, bool) {
	if i >= hi || !s.name(i) {
		return 0, false
	}
	i++
	if i < hi && s.toks[i].text == "(" { // its columns
		i = s.closing(i, hi) + 1
	}
	if i >= hi || !s.is(i, "as") {
		return 0, false
	}
	i++
	for i < hi && s.is(i, "not", "materialized") {
		i++
	}
	return i, i < hi && s.toks[i].text == "("
}

// with reads the CTEs of the WITH at toks[i], and returns the ones in scope
// after it and the token that follows.
func (s *starScan) with(i, hi, depth int, ctes map[string]bool) (map[string]bool, int) {
	scope := maps.Clone(ctes)
	if scope == nil {
		scope = map[string]bool{}
	}
	i++
	if s.is(i, "recursive") {
		i++
	}
	for {
		open, ok := s.cteBody(i, hi)
		if !ok {
			return scope, i
		}
		// One that lists its columns gives them other names
		renames := s.toks[i+1].text == "("
		scope[s.toks[i].text] = s.subquery(open, hi, scope) || renames
		i = s.closing(open, hi) + 1
		if i >= hi || s.toks[i].text != "," || s.toks[i].depth != depth {
			return scope, i
		}
		i++
	}
}

// selectFrom reads the SELECT at toks[i] into out and returns the token
// after its FROM.
func (s *starScan) selectFrom(i, hi, depth int, ctes map[string]bool, out *starRead) int {
	i++
	for i < hi && s.is(i, "distinct", "all") {
		i++
	}
	if i+1 < hi && s.is(i, "as") && s.is(i+1, "struct", "value") {
		i += 2
	}
	var items [][]dagToken
	start, end := i, i
	for ; end < hi; end++ {
		if s.toks[end].depth != depth {
			continue
		}
		if s.toks[end].text == "," {
			items = append(items, s.toks[start:end])
			start = end + 1
		} else if selectListEndKeywords[s.toks[end].text] && !s.quoted(end) &&
			// SELECT * EXCEPT (...), not the set operator
			(s.toks[end].text != "except" || end == start || s.toks[end-1].text != "*") {
			break
		}
	}
	items = append(items, s.toks[start:end])
	var sources []starSource
	if end < hi && s.is(end, "from") {
		sources, end = s.from(end+1, hi, depth, ctes)
	}
	for _, item := range items {
		keeps, excludes := inspectProjectionItem(item, s.sql, s.column)
		if !keeps && !excludes {
			continue
		}
		out.Star = true
		if !handsOn(sources, wildcardOf(item)) {
			continue
		}
		out.Forwards = out.Forwards || keeps
		out.Excludes = out.Excludes || excludes
	}
	return end
}

// wildcardOf is the alias in <alias>.*, "" for a bare *, of a projection
// item that inspectProjectionItem found to be a wildcard.
func wildcardOf(item []dagToken) string {
	var parts []string
	for _, t := range item {
		if t.text == "*" {
			break
		}
		if t.text != "." {
			parts = append(parts, t.text)
		}
	}
	return strings.Join(parts, ".")
}

// handsOn says whether a wildcard over alias, "" for all of sources, has
// the column.
func handsOn(sources []starSource, alias string) bool {
	found := false
	for _, src := range sources {
		if alias != "" && src.alias != alias {
			continue
		}
		found = true
		if src.forwards {
			return true
		}
	}
	return !found
}

// from reads the tables of the FROM that starts at toks[i], and returns the
// token that ends it.
func (s *starScan) from(i, hi, depth int, ctes map[string]bool) ([]starSource, int) {
	var out []starSource
	next := true // at the start of a table
	for i < hi {
		if s.toks[i].depth != depth {
			i++
			continue
		}
		switch {
		case s.toks[i].text == ";", s.is(i, "select"), s.startsCTE(i, hi),
			selectListEndKeywords[s.toks[i].text] && !s.quoted(i):
			return out, i
		case next:
			var src starSource
			src, i = s.source(i, hi, ctes)
			out = append(out, src)
			next = false
		default:
			next = s.toks[i].text == "," || s.is(i, "join")
			i++
		}
	}
	return out, i
}

// source reads one table, CTE or subquery of a FROM and its alias, and
// returns the token after them.
func (s *starScan) source(i, hi int, ctes map[string]bool) (starSource, int) {
	src := starSource{forwards: true}
	switch {
	case s.toks[i].text == "(":
		src.forwards = s.subquery(i, hi, ctes)
		i = s.closing(i, hi) + 1
	case s.name(i):
		path := s.toks[i].text
		i++
		for i+1 < hi && s.toks[i].text == "." && s.name(i+1) {
			path += "." + s.toks[i+1].text
			i += 2
		}
		if i < hi && s.toks[i].text == "(" { // a table function
			i = s.closing(i, hi) + 1
			break
		}
		if forwards, ok := ctes[path]; ok {
			src.forwards = forwards
		} else {
			src.forwards = !s.others[path]
		}
		src.alias = path[strings.LastIndexByte(path, '.')+1:]
	default:
		return src, i + 1
	}
	if i < hi && s.is(i, "as") {
		i++
	}
	if i < hi && s.name(i) && !s.is(i, afterTable...) && !selectListEndKeywords[s.toks[i].text] {
		src.alias = s.toks[i].text
		i++
	}
	return src, i
}

// afterTable are the words that follow a table in a FROM where its alias
// would be.
var afterTable = []string{
	"on", "using", "join", "inner", "left", "right", "full", "cross", "outer", "natural", "lateral",
	"tablesample", "pivot", "unpivot", "for", "with", "select", "asof", "semi", "anti", "at", "before",
}

// closing is the bracket that closes the one at toks[open], or hi.
func (s *starScan) closing(open, hi int) int {
	for i := open + 1; i < hi; i++ {
		if s.toks[i].text == ")" && s.toks[i].depth == s.toks[open].depth {
			return i
		}
	}
	return hi
}

// quoted says whether toks[i] is in backticks, so a name and no keyword.
func (s *starScan) quoted(i int) bool { return s.sql[s.toks[i].start] == '`' }

// is says whether toks[i] is one of these keywords.
func (s *starScan) is(i int, words ...string) bool {
	return i < len(s.toks) && !s.quoted(i) && slices.Contains(words, s.toks[i].text)
}

// name says whether toks[i] can name something.
func (s *starScan) name(i int) bool {
	return s.quoted(i) || isIdentChar(s.sql[s.toks[i].start])
}
