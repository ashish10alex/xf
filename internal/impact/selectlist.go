package impact

import (
	"strings"

	"github.com/ashish10alex/xf/internal/project"
)

type selectTokKind int

const (
	stIdent selectTokKind = iota
	stQuoted
	stLiteral
	stComma
	stDot
	stStar
	stSemi
	stPipe
	stLParen
	stRParen
	stLBracket
	stRBracket
	stOp
)

type selectTok struct {
	kind  selectTokKind
	raw   string
	lower string
	depth int
}

// selectReservedKeywords are GoogleSQL keywords and zero-arg pseudo-functions
// that cannot stand as an unquoted column alias or bare column name in a SELECT
// projection list. Non-reserved words commonly used as column names (such as
// hash, range, new, groups, current, set) are intentionally excluded.
var selectReservedKeywords = map[string]bool{
	"all": true, "and": true, "any": true, "array": true, "as": true, "asc": true,
	"at": true, "between": true, "by": true, "case": true, "cast": true,
	"collate": true, "cross": true, "cube": true, "current_date": true,
	"current_datetime": true, "current_time": true, "current_timestamp": true,
	"default": true, "desc": true, "distinct": true, "else": true, "end": true,
	"except": true, "exists": true, "extract": true, "false": true, "for": true,
	"from": true, "full": true, "group": true, "having": true, "if": true,
	"in": true, "inner": true, "intersect": true, "interval": true, "is": true,
	"join": true, "lateral": true, "left": true, "like": true, "limit": true,
	"merge": true, "natural": true, "not": true, "null": true, "of": true,
	"on": true, "or": true, "order": true, "outer": true, "over": true,
	"partition": true, "qualify": true, "recursive": true, "right": true,
	"rollup": true, "rows": true, "select": true, "some": true, "struct": true,
	"tablesample": true, "then": true, "to": true, "treat": true, "true": true,
	"union": true, "unnest": true, "using": true, "when": true, "where": true,
	"window": true, "with": true,
}

// selectNames statically extracts the outermost SELECT list's output column
// names from a BigQuery SQL query. It is intentionally strict: any wildcard,
// pipe query, multi-statement script, unaliased expression/literal, ambiguous
// implicit alias, duplicate column name, or unsupported set-op modifier fails
// the entire parse and returns (nil, false) so a bad parse can never produce
// a false "dropped column" finding.
func selectNames(sql string) ([]string, bool) {
	list, ok := parseSelectList(sql)
	return list.names, ok
}

// selectList is a query's outermost SELECT list: the output columns' names,
// and the tokens of the item that gives each.
type selectList struct {
	names []string
	items [][]selectTok
	// setOp: the query is a UNION, INTERSECT or EXCEPT, of whose branches
	// this is the first.
	setOp bool
}

func parseSelectList(sql string) (selectList, bool) {
	stripped := project.StripComments(sql)
	toks, ok := tokenizeSelectSQL(stripped)
	if !ok || len(toks) == 0 {
		return selectList{}, false
	}

	// Allow a single trailing semicolon at the very end of the query.
	if last := toks[len(toks)-1]; last.depth == 0 && last.kind == stSemi {
		toks = toks[:len(toks)-1]
	}
	if len(toks) == 0 {
		return selectList{}, false
	}

	// Reject multi-statement scripts and pipe syntax at depth 0.
	for _, t := range toks {
		if t.depth != 0 {
			continue
		}
		if t.kind == stSemi || t.kind == stPipe {
			return selectList{}, false
		}
	}

	// Outermost query must begin with WITH or SELECT (reject parenthesized
	// queries, FROM-first queries, DDL/DML, procedural statements, etc.).
	if toks[0].depth != 0 || toks[0].kind != stIdent || (toks[0].lower != "with" && toks[0].lower != "select") {
		return selectList{}, false
	}

	// Find the first depth-0 SELECT (CTE bodies sit at depth >= 1).
	// Reject set-op keywords or FROM before it, and after WITH require that the
	// token immediately preceding SELECT is the `)` closing the final CTE body
	// (rejecting `WITH c AS (...) (SELECT a, b FROM t) UNION ALL SELECT ...`).
	selIdx := -1
	for i, t := range toks {
		if t.depth != 0 || t.kind != stIdent {
			continue
		}
		if t.lower == "select" {
			selIdx = i
			break
		}
		if t.lower == "from" || t.lower == "union" || t.lower == "intersect" || t.lower == "except" {
			return selectList{}, false
		}
	}
	if selIdx < 0 {
		return selectList{}, false
	}
	if toks[0].lower == "with" && (selIdx == 0 || toks[selIdx-1].depth != 0 || toks[selIdx-1].kind != stRParen) {
		return selectList{}, false
	}

	// Reject CORRESPONDING or set-op BY NAME (e.g. UNION ALL BY NAME) at depth 0
	// without rejecting GROUP BY name or ORDER BY name.
	setOp := false
	for i := selIdx + 1; i < len(toks); i++ {
		if toks[i].depth != 0 || toks[i].kind != stIdent {
			continue
		}
		if toks[i].lower == "corresponding" {
			return selectList{}, false
		}
		if toks[i].lower == "union" || toks[i].lower == "intersect" || toks[i].lower == "except" {
			setOp = setOp || toks[i-1].kind != stStar // not SELECT * EXCEPT (...)
			k := i + 1
			if k < len(toks) && toks[k].depth == 0 && toks[k].kind == stIdent && (toks[k].lower == "all" || toks[k].lower == "distinct") {
				k++
			}
			if k+1 < len(toks) && toks[k].depth == 0 && toks[k].kind == stIdent && toks[k].lower == "by" &&
				toks[k+1].depth == 0 && toks[k+1].kind == stIdent && toks[k+1].lower == "name" {
				return selectList{}, false
			}
		}
	}

	j := selIdx + 1
	// Reject SELECT AS STRUCT / SELECT AS VALUE (before or after DISTINCT/ALL).
	if j < len(toks) && toks[j].depth == 0 && toks[j].kind == stIdent && toks[j].lower == "as" {
		return selectList{}, false
	}
	if j < len(toks) && toks[j].depth == 0 && toks[j].kind == stIdent && (toks[j].lower == "distinct" || toks[j].lower == "all") {
		j++
	}
	if j < len(toks) && toks[j].depth == 0 && toks[j].kind == stIdent && toks[j].lower == "as" {
		return selectList{}, false
	}

	// Split comma-separated projection items at depth 0 until FROM/WHERE/etc.
	var items [][]selectTok
	itemStart := j
	for k := j; k <= len(toks); k++ {
		atEnd := k == len(toks)
		isSep := false
		isClauseEnd := false
		if !atEnd && toks[k].depth == 0 {
			if toks[k].kind == stComma {
				isSep = true
			} else if toks[k].kind == stIdent && selectListEndKeywords[toks[k].lower] {
				// EXCEPT immediately after * is SELECT * EXCEPT(...); let
				// projectionItemName reject the wildcard cleanly.
				if toks[k].lower == "except" && k > itemStart && toks[k-1].kind == stStar {
					continue
				}
				isClauseEnd = true
			}
		}
		if atEnd || isSep || isClauseEnd {
			item := toks[itemStart:k]
			if len(item) == 0 {
				// BigQuery allows a single trailing comma before FROM/clause-end.
				if (atEnd || isClauseEnd) && len(items) > 0 {
					break
				}
				return selectList{}, false
			}
			items = append(items, item)
			if atEnd || isClauseEnd {
				break
			}
			itemStart = k + 1
		}
	}
	if len(items) == 0 {
		return selectList{}, false
	}

	names := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		name, ok := projectionItemName(item)
		if !ok {
			return selectList{}, false
		}
		low := strings.ToLower(name)
		if seen[low] {
			return selectList{}, false
		}
		seen[low] = true
		names = append(names, name)
	}
	return selectList{names: names, items: items, setOp: setOp}, true
}

func projectionItemName(item []selectTok) (string, bool) {
	if len(item) == 0 {
		return "", false
	}
	// Reject wildcards: `*` at start or `.<star>` at depth 0.
	if item[0].kind == stStar {
		return "", false
	}
	for k := 1; k < len(item); k++ {
		if item[k].depth == 0 && item[k].kind == stStar && item[k-1].kind == stDot {
			return "", false
		}
	}

	// 1. Explicit `... AS <alias>` at depth 0.
	asIdx := -1
	for k := len(item) - 1; k >= 0; k-- {
		if item[k].depth == 0 && item[k].kind == stIdent && item[k].lower == "as" {
			asIdx = k
			break
		}
	}
	if asIdx >= 0 {
		if asIdx == 0 || asIdx != len(item)-2 {
			return "", false
		}
		alias := item[len(item)-1]
		if alias.depth != 0 || !isValidSelectAlias(alias) {
			return "", false
		}
		return alias.raw, true
	}

	// 2. Plain identifier or dotted path: `col` or `a.b.col`.
	if name, ok := plainSelectPath(item); ok {
		return name, true
	}

	// 3. Implicit alias: strictly `<path | ) | ] | END> <ident>`.
	if len(item) < 2 {
		return "", false
	}
	alias := item[len(item)-1]
	if alias.depth != 0 || !isValidSelectAlias(alias) {
		return "", false
	}
	prefix := item[:len(item)-1]
	prev := prefix[len(prefix)-1]

	// 3a. `<path> <alias>`
	if _, ok := plainSelectPath(prefix); ok {
		return alias.raw, true
	}
	// 3b. `<... )> <alias>` or `<... ]> <alias>`
	if prev.depth == 0 && (prev.kind == stRParen || prev.kind == stRBracket) {
		return alias.raw, true
	}
	// 3c. `<CASE ... END> <alias>`
	if prev.depth == 0 && prev.kind == stIdent && prev.lower == "end" && hasDepthZeroKeyword(prefix, "case") {
		return alias.raw, true
	}
	return "", false
}

// plainSelectPath returns the final segment of a plain `<ident> (. <ident>)*`
// path at depth 0, rejecting unquoted reserved keywords.
func plainSelectPath(toks []selectTok) (string, bool) {
	if len(toks) == 0 || len(toks)%2 == 0 {
		return "", false
	}
	for i, t := range toks {
		if t.depth != 0 {
			return "", false
		}
		if i%2 == 0 {
			if !isValidSelectAlias(t) {
				return "", false
			}
		} else {
			if t.kind != stDot {
				return "", false
			}
		}
	}
	return toks[len(toks)-1].raw, true
}

func isValidSelectAlias(t selectTok) bool {
	switch t.kind {
	case stQuoted:
		return t.raw != ""
	case stIdent:
		return t.raw != "" && !selectReservedKeywords[t.lower]
	default:
		return false
	}
}

func hasDepthZeroKeyword(toks []selectTok, kw string) bool {
	for _, t := range toks {
		if t.depth == 0 && t.kind == stIdent && t.lower == kw {
			return true
		}
	}
	return false
}

func tokenizeSelectSQL(sql string) ([]selectTok, bool) {
	var toks []selectTok
	depth := 0
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			toks = append(toks, selectTok{kind: stLParen, raw: "(", depth: depth})
			depth++
			i++
		case c == ')':
			if depth == 0 {
				return nil, false
			}
			depth--
			toks = append(toks, selectTok{kind: stRParen, raw: ")", depth: depth})
			i++
		case c == '[':
			toks = append(toks, selectTok{kind: stLBracket, raw: "[", depth: depth})
			depth++
			i++
		case c == ']':
			if depth == 0 {
				return nil, false
			}
			depth--
			toks = append(toks, selectTok{kind: stRBracket, raw: "]", depth: depth})
			i++
		case c == ',':
			toks = append(toks, selectTok{kind: stComma, raw: ",", depth: depth})
			i++
		case c == '.':
			// Numeric literal starting with `.`, e.g. `.5`.
			if i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9' {
				j := scanNumber(sql, i)
				toks = append(toks, selectTok{kind: stLiteral, raw: sql[i:j], depth: depth})
				i = j
				continue
			}
			toks = append(toks, selectTok{kind: stDot, raw: ".", depth: depth})
			i++
		case c == '*':
			toks = append(toks, selectTok{kind: stStar, raw: "*", depth: depth})
			i++
		case c == ';':
			toks = append(toks, selectTok{kind: stSemi, raw: ";", depth: depth})
			i++
		case c == '|' && i+1 < len(sql) && sql[i+1] == '>':
			toks = append(toks, selectTok{kind: stPipe, raw: "|>", depth: depth})
			i += 2
		case c == '`':
			j := i + 1
			for j < len(sql) && sql[j] != '`' {
				if sql[j] == '\\' && j+1 < len(sql) {
					j += 2
					continue
				}
				j++
			}
			if j >= len(sql) || j == i+1 {
				return nil, false
			}
			raw := sql[i+1 : j]
			toks = append(toks, selectTok{kind: stQuoted, raw: raw, lower: strings.ToLower(raw), depth: depth})
			i = j + 1
		case c == '\'' || c == '"':
			end, ok := scanQuotedString(sql, i)
			if !ok {
				return nil, false
			}
			toks = append(toks, selectTok{kind: stLiteral, raw: sql[i:end], depth: depth})
			i = end
		case c >= '0' && c <= '9':
			j := scanNumber(sql, i)
			toks = append(toks, selectTok{kind: stLiteral, raw: sql[i:j], depth: depth})
			i = j
		case isIdentStart(c):
			j := i + 1
			for j < len(sql) && isIdentChar(sql[j]) {
				j++
			}
			raw := sql[i:j]
			low := strings.ToLower(raw)
			// String literal prefixes: r'...', b'...', rb'...', br'...'.
			if j < len(sql) && (sql[j] == '\'' || sql[j] == '"') && (low == "r" || low == "b" || low == "rb" || low == "br") {
				end, ok := scanQuotedString(sql, j)
				if !ok {
					return nil, false
				}
				toks = append(toks, selectTok{kind: stLiteral, raw: sql[i:end], depth: depth})
				i = end
				continue
			}
			toks = append(toks, selectTok{kind: stIdent, raw: raw, lower: low, depth: depth})
			i = j
		default:
			// Preserve operators so expressions like `a + b` or `a || b` never
			// collapse into adjacent identifiers.
			j := i + 1
			if (c == '|' && j < len(sql) && sql[j] == '|') ||
				(c == '!' && j < len(sql) && sql[j] == '=') ||
				(c == '<' && j < len(sql) && (sql[j] == '=' || sql[j] == '>' || sql[j] == '<')) ||
				(c == '>' && j < len(sql) && (sql[j] == '=' || sql[j] == '>')) ||
				(c == '=' && j < len(sql) && sql[j] == '>') {
				j++
			}
			toks = append(toks, selectTok{kind: stOp, raw: sql[i:j], depth: depth})
			i = j
		}
	}
	if depth != 0 {
		return nil, false
	}
	return toks, true
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func scanQuotedString(sql string, start int) (int, bool) {
	quote := sql[start : start+1]
	if strings.HasPrefix(sql[start:], strings.Repeat(quote, 3)) {
		quote = strings.Repeat(quote, 3)
	}
	j := start + len(quote)
	for j < len(sql) {
		if strings.HasPrefix(sql[j:], quote) {
			return j + len(quote), true
		}
		if sql[j] == '\\' { // also in a raw string, where \' doesn't end it
			j += 2
			continue
		}
		j++
	}
	return 0, false
}

func scanNumber(sql string, start int) int {
	j := start
	if strings.HasPrefix(sql[j:], "0x") || strings.HasPrefix(sql[j:], "0X") {
		j += 2
		for j < len(sql) && isHexDigit(sql[j]) {
			j++
		}
		return j
	}
	for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
		j++
	}
	if j < len(sql) && sql[j] == '.' {
		j++
		for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
			j++
		}
	}
	if j < len(sql) && (sql[j] == 'e' || sql[j] == 'E') {
		k := j + 1
		if k < len(sql) && (sql[k] == '+' || sql[k] == '-') {
			k++
		}
		if k < len(sql) && sql[k] >= '0' && sql[k] <= '9' {
			j = k + 1
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
		}
	}
	return j
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
