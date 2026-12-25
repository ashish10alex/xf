package impact

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/project"
)

// Redefined is a column the branch keeps the name of and computes from other
// columns than the merge-base does, such as COALESCE(promo_code, ”) AS code
// where it was COALESCE(discount_code, ”) AS code. Nothing that reads it
// breaks, but it may hold other values, so it has no severity.
type Redefined struct {
	Column string `json:"column"`
	// From and To are the columns it was computed from and is now, in the
	// outermost SELECT; empty for a constant or COUNT(*).
	From []string `json:"from"`
	To   []string `json:"to"`
}

// notSources are words that can stand bare inside a function call or a
// window without naming a column: date parts, types, and window and
// aggregate modifiers. A column may have such a name too, so one that only
// these tell apart is left out rather than guessed at.
var notSources = wordSet("microsecond millisecond second minute hour day dayofweek dayofyear week isoweek month quarter year isoyear " +
	"date time datetime timestamp zone epoch " +
	"string bytes int64 int integer bigint smallint tinyint byteint numeric decimal bignumeric bigdecimal float64 bool boolean json geography range " +
	"nfc nfkc nfd nfkd " +
	"sunday monday tuesday wednesday thursday friday saturday " +
	"unbounded preceding following current row groups ignore respect nulls first last max min safe")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// sources is what a SELECT list item is computed from, each list lowercase
// and sorted.
type sources struct {
	// columns are without what qualifies them: o.total and orders.total are
	// both total, so a new alias isn't a new source.
	columns []string
	// qualifiers are what stood before them: aliases, tables or structs.
	qualifiers []string
	// unsure is the bare words that may be no column (see notSources).
	unsure []string
}

// itemSources is item's sources; false when it has names of its own that
// can't be told from columns: a subquery, a lambda, WITH(...), a named window.
func itemSources(item []selectTok) (sources, bool) {
	var s sources
	add := func(list *[]string, name string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	at := func(i int) selectTok {
		if i < 0 || i >= len(item) {
			return selectTok{kind: stOp}
		}
		return item[i]
	}
	hasInterval := slices.ContainsFunc(item, func(t selectTok) bool { return t.kind == stIdent && t.lower == "interval" })
	for i := 0; i < len(item); i++ {
		t := item[i]
		if t.kind == stOp && t.raw == "-" && strings.HasPrefix(at(i+1).raw, ">") && at(i+1).kind == stOp { // x -> ...
			return s, false
		}
		if t.kind == stIdent {
			switch t.lower {
			case "select":
				return s, false
			case "with":
				if at(i+1).kind == stLParen {
					return s, false
				}
			case "over":
				window := at(i + 1)
				if window.kind == stLParen {
					window = at(i + 2)
				}
				if isValidSelectAlias(window) && window.lower != "range" && window.lower != "groups" {
					return s, false
				}
			case "range": // a column may be called range: RANGE<DATE> alone is a type
				if at(i+1).raw == "<" && slices.Contains([]string{"date", "datetime", "timestamp"}, at(i+2).lower) && at(i+3).raw == ">" {
					i += 3
					continue
				}
			case "array", "struct":
				if end := typeParamsEnd(item, i+1); end > i {
					i = end
					continue
				}
			}
		}
		if !isValidSelectAlias(t) {
			continue
		}
		// A query parameter, DATE '2026-01-01' or FORMAT '...', IS UNKNOWN
		if at(i-1).raw == "@" && at(i-1).kind == stOp || at(i+1).kind == stLiteral ||
			t.lower == "unknown" && (at(i-1).lower == "is" || at(i-1).lower == "not") {
			continue
		}
		// The alias, or the type of a CAST
		if i > 0 && item[i-1].kind == stIdent && item[i-1].lower == "as" {
			continue
		}
		end := i
		for end+2 < len(item) && item[end+1].kind == stDot && (item[end+2].kind == stIdent || item[end+2].kind == stQuoted) {
			add(&s.qualifiers, item[end].lower)
			end += 2
		}
		last := item[end]
		switch next := end + 1; {
		case next < len(item) && (item[next].kind == stLParen || item[next].raw == "=>"): // a function or a named argument
		case end == i && t.kind == stIdent && (hasInterval || t.depth > item[0].depth) && notSources[t.lower]:
			add(&s.unsure, t.lower)
		case end > 0 && end == len(item)-1 && end == i && isImplicitAlias(item): // total_cents cents
		default:
			add(&s.columns, last.lower)
		}
		i = end
	}
	slices.Sort(s.columns)
	slices.Sort(s.unsure)
	return s, true
}

// typeParamsEnd is the index of the > that closes the <...> starting at
// item[i], as in ARRAY<STRUCT<a INT64>>; -1 when none starts there.
func typeParamsEnd(item []selectTok, i int) int {
	open := 0
	for ; i < len(item); i++ {
		if item[i].kind == stOp {
			switch item[i].raw {
			case "<":
				open++
			case ">":
				open--
			case ">>":
				open -= 2
			default:
				return -1
			}
			if open <= 0 {
				return i
			}
		}
		if open == 0 {
			return -1
		}
	}
	return -1
}

// differ says whether from and to are sure to be of different columns.
func (from sources) differ(to sources) bool {
	if !slices.Equal(from.unsure, to.unsure) {
		return false
	}
	// A word that may be no column doesn't tell them apart: t.date and date,
	// beside a DATE.
	missing := func(a, b sources) []string {
		return slices.DeleteFunc(slices.Clone(a.columns), func(c string) bool {
			return slices.Contains(b.columns, c) || slices.Contains(a.unsure, c)
		})
	}
	// payload.id and payload['id'] are one source, written two ways.
	written := func(gone []string, other sources) bool {
		return len(gone) > 0 && !slices.ContainsFunc(gone, func(c string) bool { return !slices.Contains(other.qualifiers, c) })
	}
	lost, gained := missing(from, to), missing(to, from)
	return len(lost)+len(gained) > 0 && !written(lost, to) && !written(gained, from)
}

// isImplicitAlias says whether item's last word is an alias without AS.
func isImplicitAlias(item []selectTok) bool {
	prev := item[len(item)-2]
	return prev.kind != stOp && prev.kind != stDot && !(prev.kind == stIdent && selectReservedKeywords[prev.lower] && prev.lower != "end")
}

// redefinedColumns is the columns of both baseSQL and headSQL, BigQuery
// queries, that they compute from different columns. It reads the outermost
// SELECT list alone, so a source swapped in a CTE or in FROM isn't seen, and
// is nil when either list can't be read for certain (SELECT *, a UNION).
func redefinedColumns(baseSQL, headSQL string) []Redefined {
	base, ok := parseSelectList(baseSQL)
	if !ok || base.setOp {
		return nil
	}
	head, ok := parseSelectList(headSQL)
	if !ok || head.setOp {
		return nil
	}
	was := map[string][]selectTok{}
	for i, name := range base.names {
		was[strings.ToLower(name)] = base.items[i]
	}
	var out []Redefined
	for i, name := range head.names {
		old := was[strings.ToLower(name)]
		if old == nil {
			continue
		}
		from, ok := itemSources(old)
		if !ok {
			continue
		}
		to, ok := itemSources(head.items[i])
		if !ok || !from.differ(to) {
			continue
		}
		out = append(out, Redefined{Column: name, From: append([]string{}, from.columns...), To: append([]string{}, to.columns...)})
	}
	return out
}

// markRedefined sets Redefined on tables that base, the project at the
// merge-base, has too. A retyped column is left out: it is at risk already.
func markRedefined(tables []Table, g, base *project.Graph) {
	for i := range tables {
		t := &tables[i]
		id := t.Table
		if t.RenamedFrom != "" {
			id = t.RenamedFrom
		}
		head, was := g.Actions[project.ActionID(t.Table)], base.Actions[project.ActionID(id)]
		if t.Deleted || head == nil || was == nil || head.Query == was.Query {
			continue
		}
		t.Redefined = slices.DeleteFunc(redefinedColumns(was.Query, head.Query), func(r Redefined) bool {
			return slices.ContainsFunc(t.Columns, func(c Column) bool {
				name, _, _ := strings.Cut(c.Column, ".")
				return strings.EqualFold(name, r.Column)
			})
		})
		if len(t.Redefined) == 0 {
			t.Redefined = nil
		}
	}
}

// maxRedefinedNotes is how many redefined columns the report's text names.
const maxRedefinedNotes = 5

// redefinedNote says which columns keep their name and are computed from
// others now, as Markdown; "" when none are.
func redefinedNote(r *Report) string {
	var texts []string
	for _, tables := range [][]Table{r.AtRisk, r.New, r.Safe} {
		for _, t := range tables {
			for _, c := range t.Redefined {
				texts = append(texts, fmt.Sprintf("`%s` of `%s` (from %s, was %s)", c.Column, ShortTable(t.Table), sourceList(c.To), sourceList(c.From)))
			}
		}
	}
	if len(texts) == 0 {
		return ""
	}
	verb := "keeps its name but not the columns it is computed from"
	if len(texts) > 1 {
		verb = "keep their names but not the columns they are computed from"
	}
	what := strings.Join(texts, ", ")
	if more := len(texts) - maxRedefinedNotes; more > 0 {
		what = strings.Join(texts[:maxRedefinedNotes], ", ") + fmt.Sprintf(" and %d more", more)
	}
	return what + " " + verb + ". That breaks no reader, but the values may differ: check it is intended."
}

func sourceList(columns []string) string {
	if len(columns) == 0 {
		return "no column"
	}
	return codeList(columns)
}
