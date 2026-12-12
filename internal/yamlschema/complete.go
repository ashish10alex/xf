package yamlschema

import (
	"regexp"
	"slices"
	"strings"
)

// A file being typed in is seldom whole YAML, so where the cursor is comes
// from the lines' indentation, not from a parse.

// Item is one completion: Insert replaces the text from From (a byte
// offset) to the cursor. Kind is "key" or "value".
type Item struct {
	Label, Insert, Detail, Doc, Kind string
	From                             int
}

// Doc is what a key does; From and To are the key in the text, in bytes.
type Doc struct {
	Key, Type, Text string
	Values          []string
	From, To        int
}

// token is a key or a list's dash in a line, at a byte column.
type token struct {
	col  int
	key  string
	dash bool
	// value says the key has its value on its line, so nothing indented
	// below it is in it.
	value bool
}

// yamlLine is a line of a file.
type yamlLine struct {
	text   string
	start  int // its offset in the text
	tokens []token
	// rest is the column after the tokens.
	rest int
	// opaque lines are in a block scalar (| or >), or a comment.
	opaque bool
}

var (
	keyRE   = regexp.MustCompile(`^(?:"([^"]*)"|'([^']*)'|([^\s"'#\[\]{},&*!|>%@][^:#]*?))\s*:(?:\s+|$)`)
	blockRE = regexp.MustCompile(`(?:^|\s)[|>][-+0-9]*\s*(?:#.*)?$`)
	// propsRE is an anchor or a tag before a value.
	propsRE = regexp.MustCompile(`^(?:[&!]\S*\s+)+`)
)

// readLines finds the keys and dashes of each line of text.
func readLines(text string) []yamlLine {
	var out []yamlLine
	at, block := 0, -1 // block is the column of the key whose block scalar this is
	for _, t := range strings.Split(text, "\n") {
		l := yamlLine{text: strings.TrimSuffix(t, "\r"), start: at}
		at += len(t) + 1
		trimmed := strings.TrimLeft(l.text, " ")
		indent := len(l.text) - len(trimmed)
		if block >= 0 && (trimmed == "" || indent > block) {
			l.opaque = true
			out = append(out, l)
			continue
		}
		block = -1
		if strings.HasPrefix(trimmed, "#") {
			l.opaque = true
			out = append(out, l)
			continue
		}
		col := indent
		for strings.HasPrefix(l.text[col:], "- ") || l.text[col:] == "-" {
			l.tokens = append(l.tokens, token{col: col, dash: true})
			col++
			for col < len(l.text) && l.text[col] == ' ' {
				col++
			}
		}
		if m := keyRE.FindStringSubmatch(l.text[col:]); m != nil {
			val := propsRE.ReplaceAllString(l.text[col+len(m[0]):]+" ", "")
			val = strings.TrimSpace(val)
			l.tokens = append(l.tokens, token{col: col, key: m[1] + m[2] + m[3], value: val != "" && !strings.HasPrefix(val, "#")})
			col += len(m[0])
		}
		l.rest = col
		if blockRE.MatchString(l.text[min(l.rest, len(l.text)):]) {
			block = indent
			if len(l.tokens) > 0 {
				block = l.tokens[len(l.tokens)-1].col
			}
		}
		out = append(out, l)
	}
	return out
}

// pathTo is the way to something at column col of line at, after the first
// n of that line's tokens: the keys and items it is in. ok is false when
// it is in a key that has its value already.
func pathTo(lines []yamlLine, at, n, col int) (path []step, ok bool) {
	cur := token{col: col}
	for i := at; i >= 0; i-- {
		toks := lines[i].tokens
		if i == at {
			toks = toks[:n]
		}
		for _, t := range slices.Backward(toks) {
			// A list may start at its key's own column.
			if t.col > cur.col || t.col == cur.col && (!cur.dash || t.dash) {
				continue
			}
			if t.value {
				return nil, false
			}
			path = append(path, step{key: t.key, item: t.dash})
			cur = t
		}
	}
	slices.Reverse(path)
	return path, true
}

// siblings are the keys of the mapping that has a key at column col of line
// at, where the first n tokens of that line are before it.
func siblings(lines []yamlLine, at, n, col int) map[string]bool {
	out := map[string]bool{}
	// in takes t, and says whether the mapping goes on.
	in := func(t token) bool {
		if t.col < col {
			return false
		}
		if t.col == col && !t.dash {
			out[t.key] = true
		}
		return true
	}
up:
	for i := at; i >= 0; i-- {
		toks := lines[i].tokens
		if i == at {
			toks = toks[:n]
		}
		for _, t := range slices.Backward(toks) {
			if !in(t) {
				break up
			}
		}
	}
	for i := at + 1; i < len(lines); i++ {
		for _, t := range lines[i].tokens {
			if !in(t) {
				return out
			}
		}
	}
	return out
}

func lineAt(lines []yamlLine, offset int) int {
	i := len(lines) - 1
	for i > 0 && lines[i].start > offset {
		i--
	}
	return i
}

// Complete says what can be typed at offset (in bytes) of text.
func (s *Schema) Complete(text string, offset int) []Item { return complete(s.at, text, offset) }

var (
	keyAfterRE = regexp.MustCompile(`^[\w.+-]*["']?\s*:`)
	typedRE    = regexp.MustCompile(`^["']?[\w.+-]*$`)
)

// complete is Complete with the schemas of each path from nodesAt.
func complete(nodesAt func([]step) []*node, text string, offset int) []Item {
	if offset < 0 || offset > len(text) {
		return nil
	}
	lines := readLines(text)
	i := lineAt(lines, offset)
	l := lines[i]
	col := min(offset-l.start, len(l.text))
	if l.opaque || strings.Contains(l.text[:col], " #") {
		return nil
	}
	after := l.text[col:]

	// The value of the key on this line.
	if n := len(l.tokens); n > 0 && !l.tokens[n-1].dash && col > l.tokens[n-1].col+len(l.tokens[n-1].key) {
		key := l.tokens[n-1]
		if col < l.rest || l.text[col-1] == ':' {
			return nil
		}
		path, ok := pathTo(lines, i, n-1, key.col)
		if !ok {
			return nil
		}
		nodes := nodesAt(append(path, step{key: key.key}))
		return valueItems(nodes, l, l.rest, col)
	}

	// A key, or an item of a list.
	n := len(l.tokens)
	from := l.rest
	if n > 0 && !l.tokens[n-1].dash {
		n--
		from = l.tokens[n].col
	}
	if col < from {
		// Among the dashes, or in the indentation.
		if strings.TrimSpace(l.text) != "" {
			return nil
		}
		from = col
	}
	typed := l.text[from:col]
	if !typedRE.MatchString(typed) {
		return nil
	}
	path, ok := pathTo(lines, i, n, from)
	if !ok {
		return nil
	}
	nodes := nodesAt(path)
	have := siblings(lines, i, n, from)
	out := keyItems(nodes, have, l.start+from, from, after)
	if n > 0 && len(have) == 0 && !keyAfterRE.MatchString(after) {
		out = append(valueItems(nodes, l, from, col), out...)
	}
	return out
}

// keyItems are the keys the nodes have and the mapping (have) doesn't yet.
// indent is the column they go at.
func keyItems(nodes []*node, have map[string]bool, at, indent int, after string) []Item {
	parts := partsOf(nodes)
	subs := map[string][]*node{}
	for _, n := range parts {
		for name, sub := range n.props {
			if !have[name] && !sub.never && !sub.deprecated {
				subs[name] = append(subs[name], sub)
			}
		}
	}
	names := make([]string, 0, len(subs))
	for name := range subs {
		// dbt_project.yml's configs are +materialized today, and were
		// materialized, as a folder may also be named.
		if subs["+"+name] == nil {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, byUse(func(k string) bool {
		return slices.ContainsFunc(parts, func(n *node) bool { return slices.Contains(n.required, k) })
	}))
	hasColon := keyAfterRE.MatchString(after)
	out := make([]Item, 0, len(names))
	for _, name := range names {
		typ := typeName(subs[name])
		insert := name
		if !hasColon {
			insert += opening(subs[name], indent)
		}
		out = append(out, Item{Label: name, Insert: insert, Detail: typ, Doc: doc(subs[name]), Kind: "key", From: at})
	}
	return out
}

// opening is what follows a new key: a space for a value, or a new line
// for a key or an item of its own when it takes nothing else.
func opening(nodes []*node, indent int) string {
	var object, list bool
	for _, n := range partsOf(nodes) {
		for _, t := range n.types {
			switch t {
			case "object":
				object = true
			case "array":
				list = true
			case "null":
			default:
				return ": "
			}
		}
	}
	below := ":\n" + strings.Repeat(" ", indent+2)
	switch {
	case list && !object:
		return below + "- "
	case object && !list:
		return below
	}
	return ": "
}

// valueItems are the values the nodes name, for what is typed from column
// from to col of l: a value, or the last item of a list in [ ].
func valueItems(nodes []*node, l yamlLine, from, col int) []Item {
	typed := l.text[from:col]
	if rest, ok := strings.CutPrefix(typed, "["); ok {
		if strings.ContainsAny(rest, "]{") {
			return nil
		}
		from++
		if i := strings.LastIndexByte(rest, ','); i >= 0 {
			from += i + 1
		}
		for from < col && l.text[from] == ' ' {
			from++
		}
		var items []*node
		for _, n := range partsOf(nodes) {
			if n.items != nil {
				items = append(items, n.items)
			}
		}
		nodes, typed = items, l.text[from:col]
	}
	quoted := typed != "" && (typed[0] == '"' || typed[0] == '\'')
	if quoted {
		from++
		typed = typed[1:]
	}
	if strings.ContainsAny(typed, "\"'{}[]") {
		return nil
	}
	var out []Item
	text := doc(nodes)
	for _, v := range values(nodes, true) {
		insert := v
		if !quoted && needsQuotes(v) {
			insert = `"` + v + `"`
		}
		out = append(out, Item{Label: v, Insert: insert, Doc: text, Kind: "value", From: l.start + from})
	}
	return out
}

var plainRE = regexp.MustCompile(`^[A-Za-z_./][\w ./+-]*$|^-?\d+(\.\d+)?$`)

// needsQuotes says whether v, unquoted, might be read as something else.
func needsQuotes(v string) bool { return !plainRE.MatchString(v) }

// Hover is what the key at offset (in bytes) of text does, or nil.
func (s *Schema) Hover(text string, offset int) *Doc {
	if offset < 0 || offset > len(text) {
		return nil
	}
	lines := readLines(text)
	i := lineAt(lines, offset)
	l, col := lines[i], min(offset-lines[i].start, len(lines[i].text))
	n := len(l.tokens) - 1
	if l.opaque || n < 0 || l.tokens[n].dash {
		return nil
	}
	key := l.tokens[n]
	end := key.col + strings.IndexByte(l.text[key.col:], ':')
	if col < key.col || col > end {
		return nil
	}
	path, ok := pathTo(lines, i, n, key.col)
	if !ok {
		return nil
	}
	// A key the schema doesn't name (a model's, a variable's) has nothing
	// of its own to say.
	named := slices.ContainsFunc(partsOf(s.at(path)), func(n *node) bool { _, named := n.child(key.key); return named })
	if !named {
		return nil
	}
	nodes := s.at(append(path, step{key: key.key}))
	if len(nodes) == 0 {
		return nil
	}
	return &Doc{Key: key.key, Type: typeName(nodes), Text: doc(nodes), Values: values(nodes, false), From: l.start + key.col, To: l.start + end}
}

// Place is where offset (in bytes) of text is, when a value is being typed
// there: the keys it is in, "" for a list's item, and where the value
// starts. ok is false for anywhere else.
func Place(text string, offset int) (keys []string, from int, ok bool) {
	if offset < 0 || offset > len(text) {
		return nil, 0, false
	}
	lines := readLines(text)
	i := lineAt(lines, offset)
	l, col := lines[i], min(offset-lines[i].start, len(lines[i].text))
	n := len(l.tokens) - 1
	if l.opaque || n < 0 || l.tokens[n].dash || col < l.rest || l.text[col-1] == ':' {
		return nil, 0, false
	}
	path, ok := pathTo(lines, i, n, l.tokens[n].col)
	if !ok {
		return nil, 0, false
	}
	for _, s := range path {
		keys = append(keys, s.key)
	}
	return append(keys, l.tokens[n].key), l.start + l.rest, true
}
