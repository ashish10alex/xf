package navigate

import (
	"bytes"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/project"
)

// TableRefSource says how a table was referred to.
type TableRefSource int

const (
	// SourceRef is a ref() or resolve() call, or dbt's ref() or source().
	SourceRef TableRefSource = iota
	// SourceRaw is a literal project.dataset.table in SQL.
	SourceRaw
	// SourceSelf is self(), or dbt's this: the file's own table.
	SourceSelf
)

// TableRef is a table referred to at some place in a file.
type TableRef struct {
	Source TableRefSource
	Target project.Target
	// Action is the project's action for the table: nil for a raw id that
	// isn't one of the project's.
	Action *project.Action
	// Start and End bound the reference's text.
	Start, End int
}

// selfCall matches self().
var selfCall = regexp.MustCompile(`\bself\s*\(\s*\)`)

var selfBytes = []byte("self")

// findSelfCalls finds every self() call in src, matching \bself\s*\(\s*\).
func findSelfCalls(src []byte) []span {
	var out []span
	n := len(src)
	for i := 0; i < n; {
		rel := bytes.Index(src[i:], selfBytes)
		if rel < 0 {
			break
		}
		start := i + rel
		if start > 0 && isWordByte(src[start-1]) {
			i = start + 4
			continue
		}
		j := start + 4
		for j < n && isRegexSpace(src[j]) {
			j++
		}
		if j >= n || src[j] != '(' {
			i = start + 4
			continue
		}
		j++
		for j < n && isRegexSpace(src[j]) {
			j++
		}
		if j >= n || src[j] != ')' {
			i = start + 4
			continue
		}
		out = append(out, span{start, j + 1})
		i = j + 1
	}
	return out
}

func findSpanAt(spans []span, offset int) (span, bool) {
	lo, hi := 0, len(spans)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if spans[mid].end < offset {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(spans) && offset >= spans[lo].start {
		return spans[lo], true
	}
	return span{}, false
}

func findBQTableAt(tables []bqTableMatch, offset int) (bqTableMatch, bool) {
	lo, hi := 0, len(tables)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if tables[mid].end < offset {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < len(tables) && offset >= tables[lo].start {
		return tables[lo], true
	}
	return bqTableMatch{}, false
}

// TableRefsAt returns the table referred to at offset: the file's own table
// for self(), every action a ref() or resolve() matches, or a literal
// project.dataset.table outside comments and JavaScript; in a dbt project,
// the file's own table for {{ this }} and what a ref() or source() matches.
// It returns nil when the cursor is on none of these. Without a graph only
// literal ids work.
func TableRefsAt(p Project, file string, src []byte, offset int) []TableRef {
	return p.tableRefsAt(file, src, offset, newRefScan(src))
}

// tableRefsAt is TableRefsAt with src's scan shared between offsets.
func (p Project) tableRefsAt(file string, src []byte, offset int, sc *refScan) []TableRef {
	if offset < 0 || offset > len(src) {
		return nil
	}
	if p.Dbt {
		return p.dbtTableRefsIn(file, src, offset, sc)
	}
	if m, ok := findSpanAt(sc.selfCalls(), offset); ok {
		return p.selfRef(file, m.start, m.end)
	}

	if args, start, end, ok := refArgsIn(src, sc.refCalls(), offset); ok {
		want, valid := parseRefArgs(args)
		if !valid {
			return nil
		}
		var out []TableRef
		for _, a := range refMatches(p, want) {
			out = append(out, TableRef{Source: SourceRef, Target: a.Target, Action: a, Start: start, End: end})
		}
		return out
	}

	if m, ok := findBQTableAt(sc.bqTables(), offset); ok {
		if isJSFile(file) || sc.inComment()(m.start) || inSpans(sc.jsSpans(), m.start) {
			return nil
		}
		return []TableRef{p.rawTableRefAt(src, m)}
	}
	return nil
}

// refScan holds what tableRefsAt finds in a whole file, each found the first
// time it is needed.
type refScan struct {
	src []byte

	selves  []span
	refs    []refCallMatch
	tables  []bqTableMatch
	spans   []span
	tags    []jinjaTag
	comment func(offset int) bool

	doneSelves, doneRefs, doneTables, doneSpans, doneTags bool
}

func newRefScan(src []byte) *refScan { return &refScan{src: src} }

// selfCalls are src's self() calls.
func (sc *refScan) selfCalls() []span {
	if !sc.doneSelves {
		sc.selves, sc.doneSelves = findSelfCalls(sc.src), true
	}
	return sc.selves
}

// refCalls are src's ref() and resolve() calls, with their arguments.
func (sc *refScan) refCalls() []refCallMatch {
	if !sc.doneRefs {
		sc.refs, sc.doneRefs = findRefCalls(sc.src), true
	}
	return sc.refs
}

// bqTables are src's literal project.dataset.table ids.
func (sc *refScan) bqTables() []bqTableMatch {
	if !sc.doneTables {
		sc.tables, sc.doneTables = findBQTables(sc.src), true
	}
	return sc.tables
}

// jsSpans are src's JavaScript parts.
func (sc *refScan) jsSpans() []span {
	if !sc.doneSpans {
		sc.spans, sc.doneSpans = jsSpans(sc.src), true
	}
	return sc.spans
}

// jinjaTags are src's Jinja tags.
func (sc *refScan) jinjaTags() []jinjaTag {
	if !sc.doneTags {
		sc.tags, sc.doneTags = jinjaTags(sc.src), true
	}
	return sc.tags
}

// inComment is src's commentChecker.
func (sc *refScan) inComment() func(offset int) bool {
	if sc.comment == nil {
		sc.comment = commentChecker(sc.src)
	}
	return sc.comment
}

// firstFileAction returns the first action in p.Graph defined by file, or nil.
func (p Project) firstFileAction(file string) *project.Action {
	if p.Graph == nil {
		return nil
	}
	rel, err := filepath.Rel(p.Root, file)
	if err != nil {
		return nil
	}
	if actions := p.Graph.ActionsInFile(filepath.ToSlash(rel)); len(actions) > 0 {
		return actions[0]
	}
	return nil
}

// selfRef is the reference to file's own table at start:end: self(), or
// dbt's {{ this }}.
func (p Project) selfRef(file string, start, end int) []TableRef {
	if a := p.firstFileAction(file); a != nil {
		return []TableRef{{Source: SourceSelf, Target: a.Target, Action: a, Start: start, End: end}}
	}
	return nil
}

// rawTableRefAt is the literal project.dataset.table at m.
func (p Project) rawTableRefAt(src []byte, m bqTableMatch) TableRef {
	s := string(src[m.start:m.end])
	d1, d2 := m.dot1-m.start, m.dot2-m.start
	t := project.Target{Database: s[:d1], Schema: s[d1+1 : d2], Name: s[d2+1:]}
	ref := TableRef{Source: SourceRaw, Target: t, Start: m.start, End: m.end}
	if p.Graph != nil {
		ref.Action = p.Graph.Actions[project.ActionID(s)]
	}
	return ref
}

// thisWord matches dbt's this, in a {{ }} or on its own.
var thisWord = regexp.MustCompile(`\bthis\b`)

// TableRefs returns every table src refers to, in file order: what
// TableRefsAt finds at each ref(), resolve() and self() call and literal
// project.dataset.table; in a dbt project at each ref(), source() and
// {{ this }}. A ref() that matches several actions gives one TableRef for
// each.
func TableRefs(p Project, file string, src []byte) []TableRef {
	if p.Dbt {
		return tableRefsDbt(p, file, src)
	}
	refs, _ := tableRefsSQLX(p, file, src, false)
	return refs
}

// TableRefsAndJSSpans returns TableRefs(p, file, src) together with
// JSSpans(src) for a .sqlx file (nil otherwise), sharing the JavaScript-span
// scan when both need it.
func TableRefsAndJSSpans(p Project, file string, src []byte) ([]TableRef, [][2]int) {
	isSQLX := strings.EqualFold(filepath.Ext(file), ".sqlx")
	if p.Dbt {
		refs := tableRefsDbt(p, file, src)
		if isSQLX {
			return refs, JSSpans(src)
		}
		return refs, nil
	}
	refs, spans := tableRefsSQLX(p, file, src, isSQLX)
	if !isSQLX {
		return refs, nil
	}
	return refs, spansToPairs(spans)
}

func appendMatchesDedup(out []TableRef, matches []*project.Action, start, end int) []TableRef {
	if len(matches) == 1 {
		a := matches[0]
		return append(out, TableRef{Source: SourceRef, Target: a.Target, Action: a, Start: start, End: end})
	}
	base := len(out)
	for _, a := range matches {
		id := a.Target.ID()
		dup := false
		for i := base; i < len(out); i++ {
			if out[i].Target.ID() == id {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, TableRef{Source: SourceRef, Target: a.Target, Action: a, Start: start, End: end})
		}
	}
	return out
}

const graphIndexThreshold = 32

func tableRefsSQLX(p Project, file string, src []byte, wantSpans bool) ([]TableRef, []span) {
	if isJSFile(file) {
		selfAction := p.firstFileAction(file)
		if selfAction == nil {
			return nil, nil
		}
		selves := findSelfCalls(src)
		if len(selves) == 0 {
			return nil, nil
		}
		out := make([]TableRef, 0, len(selves))
		for _, s := range selves {
			out = append(out, TableRef{Source: SourceSelf, Target: selfAction.Target, Action: selfAction, Start: s.start, End: s.end})
		}
		return out, nil
	}

	tables := findBQTables(src)
	var selves []span
	var refCalls []refCallMatch
	if p.Graph != nil || len(tables) > 0 {
		selves = findSelfCalls(src)
		refCalls = findRefCalls(src)
	}

	var inComment func(offset int) bool
	if len(refCalls) > 0 || len(tables) > 0 {
		inComment = commentChecker(src)
	}

	var spans []span
	if wantSpans || len(tables) > 0 {
		spans = jsSpans(src)
	}

	var out []TableRef
	if est := len(selves) + len(refCalls) + len(tables); est > 0 {
		out = make([]TableRef, 0, est)
	}

	if p.Graph != nil && len(selves) > 0 {
		if selfAction := p.firstFileAction(file); selfAction != nil {
			for _, s := range selves {
				out = append(out, TableRef{Source: SourceSelf, Target: selfAction.Target, Action: selfAction, Start: s.start, End: s.end})
			}
		}
	}

	if p.Graph != nil && len(refCalls) > 0 {
		var singleCache map[string][]*project.Action
		var multiCache map[refTarget][]*project.Action
		var byName map[string][]*project.Action
		misses := 0
		lookup := func(want refTarget) []*project.Action {
			misses++
			if byName == nil && misses >= 2 && len(p.Graph.Actions) > graphIndexThreshold {
				byName = make(map[string][]*project.Action, len(p.Graph.Actions))
				for _, a := range p.Graph.Actions {
					if a.Kind != project.KindUnknown && a.FileName != "" {
						byName[a.CanonicalTarget.Name] = append(byName[a.CanonicalTarget.Name], a)
					}
				}
			}
			return refMatchesIndexed(p, want, byName)
		}
		for _, rc := range refCalls {
			if inComment(rc.start) {
				continue
			}
			db, schema, name, valid := parseRefArgsBytes(src[rc.argStart:rc.argEnd])
			if !valid {
				continue
			}
			var matches []*project.Action
			if len(db) == 0 && len(schema) == 0 {
				var cached bool
				if singleCache != nil {
					matches, cached = singleCache[string(name)]
				}
				if !cached {
					key := string(name)
					matches = lookup(refTarget{Name: key})
					if singleCache == nil {
						singleCache = make(map[string][]*project.Action, 8)
					}
					singleCache[key] = matches
				}
			} else {
				want := refTarget{Database: string(db), Schema: string(schema), Name: string(name)}
				var cached bool
				if multiCache != nil {
					matches, cached = multiCache[want]
				}
				if !cached {
					matches = lookup(want)
					if multiCache == nil {
						multiCache = make(map[refTarget][]*project.Action, 4)
					}
					multiCache[want] = matches
				}
			}
			if len(matches) > 0 {
				out = appendMatchesDedup(out, matches, rc.start, rc.end)
			}
		}
	}

	for _, tb := range tables {
		if inComment(tb.start) || inSpans(spans, tb.start) {
			continue
		}
		mid := (tb.start + tb.end) / 2
		if _, ok := findSpanAt(selves, mid); ok {
			continue
		}
		if _, ok := findRefCallAt(refCalls, mid); ok {
			continue
		}
		out = append(out, p.rawTableRefAt(src, tb))
	}

	if len(out) == 0 {
		return nil, spans
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b TableRef) int { return a.Start - b.Start })
	}
	return out, spans
}

func tableRefsDbt(p Project, file string, src []byte) []TableRef {
	tags := jinjaTags(src)
	var out []TableRef
	if p.Graph != nil && len(tags) > 0 {
		out = make([]TableRef, 0, len(tags))
	}

	if p.Graph != nil && len(tags) > 0 {
		var selfAction *project.Action
		selfLookedUp := false
		getSelf := func() *project.Action {
			if !selfLookedUp {
				selfLookedUp = true
				selfAction = p.firstFileAction(file)
			}
			return selfAction
		}
		var filePkg string
		filePkgLookedUp := false
		getFilePkg := func() string {
			if !filePkgLookedUp {
				filePkgLookedUp = true
				filePkg = p.dbtPackageOf(file)
			}
			return filePkg
		}

		var singleRefCache map[string][]*project.Action
		var sourceCache map[string]map[string][]*project.Action
		var fullCache map[dbtRef][]*project.Action
		var byName map[string][]*project.Action
		misses := 0
		lookup := func(r dbtRef) []*project.Action {
			misses++
			if byName == nil && misses >= 2 && len(p.Graph.Actions) > graphIndexThreshold {
				byName = make(map[string][]*project.Action, len(p.Graph.Actions))
				for _, a := range p.Graph.Actions {
					if a.DbtName != nil {
						byName[a.DbtName.Name] = append(byName[a.DbtName.Name], a)
					}
				}
			}
			pkg := ""
			if r.Source == "" && r.Package == "" {
				pkg = getFilePkg()
			}
			return dbtMatchesIndexed(p, r, pkg, "", byName)
		}

		toks := make([]jtok, 0, 16)
		calls := make([]dbtCallSpan, 0, 4)
		stack := make([]dbtCallFrame, 0, 4)
		for _, t := range tags {
			toks = appendJinjaTokens(toks[:0], src, t.Start, t.End)
			hasOpen := false
			for _, tok := range toks {
				switch tok.kind {
				case jtokIdent:
					if isThisIdent(src[tok.start:tok.end]) {
						if a := getSelf(); a != nil {
							out = append(out, TableRef{Source: SourceSelf, Target: a.Target, Action: a, Start: tok.start, End: tok.end})
						}
					}
				case jtokOpen:
					hasOpen = true
				}
			}
			if !hasOpen {
				continue
			}
			calls, stack = parseDbtCallsFromTokens(src, toks, calls, stack)
			for _, c := range calls {
				if !c.closed || c.bad {
					continue
				}
				var matches []*project.Action
				if c.isSource {
					if c.posCount != 2 {
						continue
					}
					srcName := src[c.pos[0].start:c.pos[0].end]
					tblName := src[c.pos[1].start:c.pos[1].end]
					var cached bool
					if byTbl := sourceCache[string(srcName)]; byTbl != nil {
						matches, cached = byTbl[string(tblName)]
					}
					if !cached {
						sk, tk := string(srcName), string(tblName)
						matches = lookup(dbtRef{Source: sk, Name: tk})
						if sourceCache == nil {
							sourceCache = make(map[string]map[string][]*project.Action, 4)
						}
						byTbl := sourceCache[sk]
						if byTbl == nil {
							byTbl = make(map[string][]*project.Action, 4)
							sourceCache[sk] = byTbl
						}
						byTbl[tk] = matches
					}
				} else {
					if c.verBad || (c.posCount != 1 && c.posCount != 2) {
						continue
					}
					if c.posCount == 1 && !c.hasVer {
						name := src[c.pos[0].start:c.pos[0].end]
						var cached bool
						if singleRefCache != nil {
							matches, cached = singleRefCache[string(name)]
						}
						if !cached {
							key := string(name)
							matches = lookup(dbtRef{Name: key})
							if singleRefCache == nil {
								singleRefCache = make(map[string][]*project.Action, 8)
							}
							singleRefCache[key] = matches
						}
					} else {
						var r dbtRef
						if c.posCount == 1 {
							r.Name = string(src[c.pos[0].start:c.pos[0].end])
						} else {
							r.Package = string(src[c.pos[0].start:c.pos[0].end])
							r.Name = string(src[c.pos[1].start:c.pos[1].end])
						}
						if c.hasVer {
							r.Version, r.Versioned = string(src[c.ver.start:c.ver.end]), true
						}
						var cached bool
						if fullCache != nil {
							matches, cached = fullCache[r]
						}
						if !cached {
							matches = lookup(r)
							if fullCache == nil {
								fullCache = make(map[dbtRef][]*project.Action, 4)
							}
							fullCache[r] = matches
						}
					}
				}
				if len(matches) > 0 {
					out = appendMatchesDedup(out, matches, c.start, c.end)
				}
			}
		}
	}

	if tables := findBQTables(src); len(tables) > 0 {
		inComment := commentChecker(src)
		for _, tb := range tables {
			if inComment(tb.start) || inTags(tags, tb.start) {
				continue
			}
			out = append(out, p.rawTableRefAt(src, tb))
		}
	}

	if len(out) == 0 {
		return nil
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b TableRef) int { return a.Start - b.Start })
	}
	return out
}
