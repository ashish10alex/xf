package navigate

import (
	"bytes"
	"cmp"
	"path/filepath"
	"slices"

	"github.com/ashish10alex/xf/internal/project"
)

// refCallMatch is a ref(...) or resolve(...) call in source: start..end bounds
// the whole call, argStart..argEnd bounds the text inside its parentheses.
type refCallMatch struct {
	start, end       int
	argStart, argEnd int
}

// isRegexSpace matches Go regexp's \s (ASCII space, tab, LF, FF, CR).
func isRegexSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// findRefCalls finds every ref(...) and resolve(...) call in src (matching
// \b(?:ref|resolve)\s*\(([^()]*)\)), including ctx.ref(...) in JavaScript.
func findRefCalls(src []byte) []refCallMatch {
	var out []refCallMatch
	n := len(src)
	minStart := 0
	for i := 0; i < n; {
		rel := bytes.IndexByte(src[i:], '(')
		if rel < 0 {
			break
		}
		openPos := i + rel
		k := openPos
		for k > minStart && isRegexSpace(src[k-1]) {
			k--
		}
		start := -1
		if k >= minStart+3 && src[k-1] == 'f' && src[k-2] == 'e' && src[k-3] == 'r' {
			if k-3 == 0 || !isWordByte(src[k-4]) {
				start = k - 3
			}
		} else if k >= minStart+7 && src[k-1] == 'e' && src[k-2] == 'v' && src[k-3] == 'l' &&
			src[k-4] == 'o' && src[k-5] == 's' && src[k-6] == 'e' && src[k-7] == 'r' {
			if k-7 == 0 || !isWordByte(src[k-8]) {
				start = k - 7
			}
		}
		if start < 0 {
			i = openPos + 1
			continue
		}
		j := openPos + 1
		for j < n && src[j] != ')' && src[j] != '(' {
			j++
		}
		if j >= n {
			break
		}
		if src[j] == '(' {
			i = j
			continue
		}
		out = append(out, refCallMatch{start: start, end: j + 1, argStart: openPos + 1, argEnd: j})
		i = j + 1
		minStart = j + 1
	}
	return out
}

// scanStringLitBytes matches a JS string literal at b[i] (which must be '"',
// '\” or '`'), matching "([^"\\]*)"|'([^'\\]*)'|`([^`\\$]*)`.
func scanStringLitBytes(b []byte, i int) (cs, ce, next int, ok bool) {
	q := b[i]
	for j := i + 1; j < len(b); j++ {
		c := b[j]
		if c == q {
			return i + 1, j, j + 1, true
		}
		if c == '\\' || (q == '`' && c == '$') {
			return 0, 0, 0, false
		}
	}
	return 0, 0, 0, false
}

// findFirstStringLitBytes returns the inner bounds of the first JS string
// literal in b.
func findFirstStringLitBytes(b []byte) (start, end int, ok bool) {
	for i := 0; i < len(b); i++ {
		if c := b[i]; c == '"' || c == '\'' || c == '`' {
			if cs, ce, _, found := scanStringLitBytes(b, i); found {
				return cs, ce, true
			}
		}
	}
	return 0, 0, false
}

// refTarget is what a ref() call asks for. Empty parts match anything.
type refTarget struct {
	Database, Schema, Name string
}

// refDefinition resolves a ref() or resolve() call around offset. ok is false
// when the cursor is not on one, so other lookups can have a go.
func refDefinition(p Project, src []byte, offset int) (locs []Location, ok bool) {
	args, _, _, found := refArgsAt(src, offset)
	if !found {
		return nil, false
	}
	want, valid := parseRefArgs(args)
	if !valid {
		return nil, true
	}
	for _, a := range refMatches(p, want) {
		loc := p.actionLocation(a)
		if !slices.Contains(locs, loc) {
			locs = append(locs, loc)
		}
	}
	return locs, true
}

// refMatches returns the actions a ref() asks for, ordered by file then id.
// It finds nothing without a graph.
func refMatches(p Project, want refTarget) []*project.Action {
	return refMatchesIndexed(p, want, nil)
}

func refMatchesIndexed(p Project, want refTarget, byName map[string][]*project.Action) []*project.Action {
	if p.Graph == nil {
		return nil
	}
	var matches []*project.Action
	if byName != nil {
		for _, a := range byName[want.Name] {
			if want.matches(a.CanonicalTarget) {
				matches = append(matches, a)
			}
		}
	} else {
		for _, a := range p.Graph.Actions {
			if a.Kind != project.KindUnknown && a.FileName != "" && want.matches(a.CanonicalTarget) {
				matches = append(matches, a)
			}
		}
	}
	if len(matches) > 1 {
		slices.SortFunc(matches, func(x, y *project.Action) int {
			return cmp.Or(cmp.Compare(x.FileName, y.FileName), cmp.Compare(x.ID, y.ID))
		})
	}
	return matches
}

// refArgsAt returns the argument text of the ref() or resolve() call that
// contains offset, and the call's byte range.
func refArgsAt(src []byte, offset int) (args string, start, end int, ok bool) {
	return refArgsIn(src, findRefCalls(src), offset)
}

// refArgsIn is refArgsAt with src's ref calls already found.
func refArgsIn(src []byte, calls []refCallMatch, offset int) (args string, start, end int, ok bool) {
	if m, found := findRefCallAt(calls, offset); found {
		return string(src[m.argStart:m.argEnd]), m.start, m.end, true
	}
	return "", 0, 0, false
}

// findRefCallAt returns the first refCallMatch whose [start, end] holds offset.
func findRefCallAt(calls []refCallMatch, offset int) (refCallMatch, bool) {
	lo, hi := 0, len(calls)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if calls[mid].end < offset {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(calls) && offset >= calls[lo].start {
		return calls[lo], true
	}
	return refCallMatch{}, false
}

// parseRefArgs understands ref("name"), ref("schema", "name"),
// ref("database", "schema", "name") and ref({database, schema, name}).
func parseRefArgs(args string) (refTarget, bool) {
	db, schema, name, ok := parseRefArgsBytes([]byte(args))
	if !ok {
		return refTarget{}, false
	}
	return refTarget{Database: string(db), Schema: string(schema), Name: string(name)}, true
}

// parseRefArgsBytes is parseRefArgs returning slices into args with no
// allocations.
func parseRefArgsBytes(args []byte) (db, schema, name []byte, ok bool) {
	args = bytes.TrimSpace(args)
	if len(args) == 0 {
		return nil, nil, nil, false
	}
	if args[0] == '{' {
		n := len(args)
		for i := 1; i < n; {
			if !isWordByte(args[i]) {
				i++
				continue
			}
			wEnd := i + 1
			for wEnd < n && isWordByte(args[wEnd]) {
				wEnd++
			}
			p := wEnd
			for p < n && isRegexSpace(args[p]) {
				p++
			}
			if p >= n || args[p] != ':' {
				i = wEnd
				continue
			}
			p++
			for p < n && isRegexSpace(args[p]) {
				p++
			}
			if p >= n {
				break
			}
			q := args[p]
			if q != '"' && q != '\'' && q != '`' {
				i = wEnd
				continue
			}
			j := p + 1
			matched := false
			for j < n {
				c := args[j]
				if c == q {
					matched = true
					break
				}
				if q == '`' && c == '$' {
					break
				}
				j++
			}
			if !matched {
				i = wEnd
				continue
			}
			key := args[i:wEnd]
			val := args[p+1 : j]
			switch string(key) {
			case "database":
				db = val
			case "schema":
				schema = val
			case "name":
				name = val
			}
			i = j + 1
		}
		return db, schema, name, len(name) > 0
	}
	var parts [3][]byte
	count := 0
	for i := 0; i < len(args); {
		if c := args[i]; c == '"' || c == '\'' || c == '`' {
			if cs, ce, next, found := scanStringLitBytes(args, i); found {
				if count < 3 {
					parts[count] = args[cs:ce]
				}
				count++
				i = next
				continue
			}
		}
		i++
	}
	switch count {
	case 1:
		return nil, nil, parts[0], true
	case 2:
		return nil, parts[0], parts[1], true
	case 3:
		return parts[0], parts[1], parts[2], true
	}
	return nil, nil, nil, false
}

func (r refTarget) matches(t project.Target) bool {
	return r.Name == t.Name &&
		(r.Schema == "" || r.Schema == t.Schema) &&
		(r.Database == "" || r.Database == t.Database)
}

// ActionLocation is where an action is defined: the top of its sqlx file,
// or the line of its JavaScript file that names it.
func ActionLocation(p Project, a *project.Action) Location { return p.actionLocation(a) }

// actionLocation is where an action is defined: the top of a sqlx file, or
// the first line of a JavaScript file that mentions the action's name in
// quotes (its publish() or declare() call, say).
func (p Project) actionLocation(a *project.Action) Location {
	loc, _ := p.quotedAt(a)
	return loc
}

// NamedAt is the line of its file that names a: the name in quotes in a
// JavaScript file, a dbt source's `- name:` in its YAML file. ok is false
// when no line does (a name a loop builds) or a's file is neither.
func NamedAt(p Project, a *project.Action) (loc Location, ok bool) {
	if a.Kind == project.KindSource {
		return p.sourceAt(a)
	}
	return p.quotedAt(a)
}

// quotedAt is the first place a's JavaScript file has its name in quotes,
// ok false when it has none: the file's top.
func (p Project) quotedAt(a *project.Action) (Location, bool) {
	path := filepath.Join(p.Root, filepath.FromSlash(a.FileName))
	loc := Location{File: path}
	if !isJSFile(path) {
		return loc, false
	}
	src, err := p.read(path)
	if err != nil {
		return loc, false
	}
	name := a.CanonicalTarget.Name
	best := -1
	for _, q := range []string{`"`, `'`, "`"} {
		if i := bytes.Index(src, []byte(q+name+q)); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		return loc, false
	}
	loc.Line = bytes.Count(src[:best], []byte("\n"))
	loc.Col = best + 1 - (bytes.LastIndexByte(src[:best], '\n') + 1)
	return loc, true
}
