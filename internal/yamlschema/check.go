package yamlschema

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Problem is something wrong in a file: Line counts from 0, and Start and
// End are UTF-16 columns in it.
type Problem struct {
	Line, Start, End int
	Message          string
	Severity         string // "error" or "warning"

	// path is where in the document it is: its keys and item numbers
	// (after itemMark), each after a NUL, and for a key that is missing,
	// that key.
	path string
	// unknown says it is a key the schema doesn't have, and near the one it
	// has that it may be a slip of.
	unknown bool
	near    string
	missing bool // it is a key that should be there
}

const itemMark = "\x01"

// steps are path as the schemas follow it.
func steps(path string) []step {
	var out []step
	for part := range strings.SplitSeq(strings.TrimPrefix(path, "\x00"), "\x00") {
		if strings.HasPrefix(part, itemMark) {
			out = append(out, step{item: true})
		} else {
			out = append(out, step{key: part})
		}
	}
	return out
}

// maxProblems bounds what Check answers with: past it a file is another
// kind of file, not one with mistakes.
const maxProblems = 200

// Check says what in text the schema doesn't accept. Text that isn't YAML
// is one problem, at the line the parser stopped on.
func (s *Schema) Check(text string) []Problem {
	doc, bad := parseYAML(text)
	if bad != nil {
		return []Problem{*bad}
	}
	if doc == nil {
		return nil
	}
	c := &checker{lines: strings.Split(text, "\n")}
	return c.sorted(append(c.duplicates(doc, ""), c.check(doc, s.root, "")...))
}

// parseYAML is text's first document, nil for an empty one, or why it
// can't be read.
func parseYAML(text string) (*yaml.Node, *Problem) {
	var d yaml.Node
	if err := yaml.Unmarshal([]byte(text), &d); err != nil {
		p := syntaxProblem(text, err)
		return nil, &p
	}
	if d.Kind != yaml.DocumentNode || len(d.Content) == 0 {
		return nil, nil
	}
	return d.Content[0], nil
}

var yamlErrorLine = regexp.MustCompile(`^yaml: (?:line (\d+): )?`)

func syntaxProblem(text string, err error) Problem {
	lines := strings.Split(text, "\n")
	msg, at := err.Error(), 0
	if m := yamlErrorLine.FindStringSubmatch(msg); m != nil {
		msg = msg[len(m[0]):]
		if n, err := strconv.Atoi(m[1]); err == nil {
			at = n - 1
		}
	}
	at = min(max(at, 0), len(lines)-1)
	// The parser may stop on the blank lines after the one it can't read.
	for at > 0 && strings.TrimSpace(lines[at]) == "" {
		at--
	}
	line := strings.TrimRight(lines[at], " \t\r")
	start := len(line) - len(strings.TrimLeft(line, " \t"))
	if strings.Contains(msg, "cannot start any token") && strings.Contains(line, "\t") {
		msg = "a tab can't indent YAML: use spaces"
	}
	return Problem{Line: at, Start: units(line[:start]), End: units(line), Message: "not valid YAML: " + msg, Severity: "error"}
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

type checker struct {
	lines []string
	// steps counts the values checked. An alias can lead back to a value
	// it is in, or to ever more aliases, so it is bounded by maxSteps.
	steps int
}

const (
	maxSteps = 1_000_000
	maxDepth = 100
)

// problem is one at y: the length of its first line, as written.
func (c *checker) problem(y *yaml.Node, path, format string, args ...any) Problem {
	p := Problem{Line: max(y.Line-1, 0), Message: fmt.Sprintf(format, args...), Severity: "error", path: path}
	if p.Line >= len(c.lines) {
		return p
	}
	// yaml counts columns in characters from 1.
	line, from := strings.TrimRight(c.lines[p.Line], " \t\r"), 0
	for i := 1; i < y.Column && from < len(line); i++ {
		_, size := utf8.DecodeRuneInString(line[from:])
		from += size
	}
	to := len(line)
	if y.Kind == yaml.ScalarNode {
		to = min(from+scalarLen(line[from:], y), len(line))
	}
	p.Start = units(line[:from])
	p.End = max(units(line[:to]), p.Start+1)
	return p
}

// scalarLen is how much of rest, which begins with y, is y.
func scalarLen(rest string, y *yaml.Node) int {
	if y.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 && rest != "" {
		if end := strings.IndexByte(rest[1:], rest[0]); end >= 0 {
			return end + 2
		}
		return len(rest)
	}
	if y.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 && strings.HasPrefix(rest, y.Value) {
		return len(y.Value)
	}
	return len(rest)
}

func (c *checker) sorted(list []Problem) []Problem {
	slices.SortStableFunc(list, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Start, b.Start))
	})
	list = slices.CompactFunc(list, func(a, b Problem) bool { return a.Line == b.Line && a.Start == b.Start && a.Message == b.Message })
	return list[:min(len(list), maxProblems)]
}

func keyPath(path, key string) string { return path + "\x00" + key }

func itemPath(path string, i int) string { return keyPath(path, itemMark+strconv.Itoa(i)) }

// duplicates are the keys written twice in one mapping, of which every
// reader refuses or drops one.
func (c *checker) duplicates(y *yaml.Node, path string) []Problem {
	var out []Problem
	switch y.Kind {
	case yaml.MappingNode:
		seen := map[string]int{}
		for i := 0; i+1 < len(y.Content); i += 2 {
			k := y.Content[i]
			at := keyPath(path, k.Value)
			if first, ok := seen[k.Value]; ok && k.Value != "<<" {
				out = append(out, c.problem(k, at, "%q is already on line %d", k.Value, first))
			} else {
				seen[k.Value] = k.Line
			}
			out = append(out, c.duplicates(y.Content[i+1], at)...)
		}
	case yaml.SequenceNode:
		for i, item := range y.Content {
			out = append(out, c.duplicates(item, itemPath(path, i))...)
		}
	}
	return out
}

// check says what n doesn't accept in y, which is at path.
func (c *checker) check(y *yaml.Node, n *node, path string) []Problem {
	for y.Kind == yaml.AliasNode && y.Alias != nil {
		y = y.Alias
	}
	if c.steps++; isTemplate(y) || c.steps > maxSteps || strings.Count(path, "\x00") > maxDepth {
		return nil
	}
	if n.never {
		return []Problem{c.problem(y, path, "nothing goes here")}
	}
	var out []Problem
	if n.target != nil {
		out = append(out, c.check(y, n.target, path)...)
	}
	for _, s := range n.allOf {
		out = append(out, c.check(y, s, path)...)
	}
	if len(n.anyOf) > 0 {
		out = append(out, c.anyOf(y, n, path)...)
	}
	if len(n.types) > 0 && !slices.ContainsFunc(n.types, func(t string) bool { return isType(y, t) }) {
		return append(out, c.wrongType(y, n, path))
	}
	if len(n.enum) > 0 && !enumTakes(n.enum, y) {
		if vals := enumOf(n); y.Kind == yaml.ScalarNode && len(vals) > 0 {
			return append(out, c.problem(y, path, "%s", oneOfWhy(y.Value, vals)))
		}
		return append(out, c.wrongType(y, n, path))
	}
	switch y.Kind {
	case yaml.MappingNode:
		out = append(out, c.mapping(y, n, path)...)
	case yaml.SequenceNode:
		if n.items != nil {
			for i, item := range y.Content {
				out = append(out, c.check(item, n.items, itemPath(path, i))...)
			}
		}
	case yaml.ScalarNode:
		if why := scalarWhy(y, n); why != "" {
			out = append(out, c.problem(y, path, "%s", why))
		}
	}
	return out
}

func (c *checker) wrongType(y *yaml.Node, n *node, path string) Problem {
	want := withArticle(cmp.Or(typeName([]*node{n}), "value of another kind"))
	if y.Kind == yaml.ScalarNode && y.Tag == "!!null" {
		return c.problem(y, path, "needs a value: %s", want)
	}
	return c.problem(y, path, "should be %s, not %s", want, kindName(y))
}

func withArticle(s string) string {
	if strings.ContainsRune("aeiou", rune(s[0])) {
		return "an " + s
	}
	return "a " + s
}

// anyOf says what is wrong when none of n's anyOf accept y: what the one y
// comes nearest to says, of those that take a value of y's kind.
func (c *checker) anyOf(y *yaml.Node, n *node, path string) []Problem {
	var best []Problem
	for _, s := range n.anyOf {
		probs := c.check(y, s, path)
		if len(probs) == 0 {
			return nil
		}
		// A problem with y itself is further off than any inside it.
		if slices.ContainsFunc(probs, func(p Problem) bool { return p.path == path }) {
			continue
		}
		if best == nil || len(probs) < len(best) {
			best = probs
		}
	}
	if best != nil {
		return best
	}
	if vals := enumOf(n); y.Kind == yaml.ScalarNode && len(vals) > 0 && typeTakes(n, y) {
		return []Problem{c.problem(y, path, "%s", oneOfWhy(y.Value, vals))}
	}
	return []Problem{c.wrongType(y, n, path)}
}

// typeTakes says whether one of n's parts takes a value of y's kind.
func typeTakes(n *node, y *yaml.Node) bool {
	return slices.ContainsFunc(n.parts(), func(p *node) bool {
		return len(p.enum) > 0 || slices.ContainsFunc(p.types, func(t string) bool { return isType(y, t) })
	})
}

func enumOf(n *node) []string {
	var out []string
	for _, p := range n.parts() {
		for _, v := range p.enum {
			if s, ok := scalarText(v); ok && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (c *checker) mapping(y *yaml.Node, n *node, path string) []Problem {
	var out []Problem
	have := map[string]bool{}
	merged := false
	slips := map[string]bool{} // keys that unknown ones may be slips of
	unknown := func(k *yaml.Node, at, near string) {
		msg := fmt.Sprintf("unknown key %q", k.Value)
		if near != "" {
			slips[near] = true
			msg += fmt.Sprintf(": did you mean %q?", near)
		}
		p := c.problem(k, at, "%s", msg)
		p.unknown, p.near = true, near
		out = append(out, p)
	}
	for i := 0; i+1 < len(y.Content); i += 2 {
		k, v := y.Content[i], y.Content[i+1]
		if k.Tag == "!!merge" {
			merged = true
			continue
		}
		have[k.Value] = true
		if isTemplate(k) {
			continue
		}
		at := keyPath(path, k.Value)
		sub, named := n.child(k.Value)
		switch {
		case sub == nil:
		case !sub.never:
			probs := c.check(v, sub, at)
			// Any other key goes here, but not with this value: a slip
			// (+materialzed: table, read as a folder's name), if near one.
			if !named && slices.ContainsFunc(probs, func(p Problem) bool { return p.path == at }) {
				if near := nearest(k.Value, n.props); near != "" {
					unknown(k, at, near)
					continue
				}
			}
			out = append(out, probs...)
		default:
			unknown(k, at, nearest(k.Value, n.props))
		}
	}
	for _, name := range n.required {
		if have[name] || merged || slips[name] {
			continue
		}
		place := y
		if len(y.Content) > 0 && y.Style&yaml.FlowStyle == 0 {
			place = y.Content[0]
		}
		p := c.problem(place, keyPath(path, name), "needs %q", name)
		p.missing = true
		out = append(out, p)
	}
	return out
}

// isTemplate says whether y is a string with Jinja in it, whose value (and
// type) only dbt knows.
func isTemplate(y *yaml.Node) bool {
	return y.Kind == yaml.ScalarNode && (strings.Contains(y.Value, "{{") || strings.Contains(y.Value, "{%"))
}

// isType says whether y is of the JSON Schema type t. YAML 1.1's yes, no,
// on and off, which dbt reads as booleans, are too.
func isType(y *yaml.Node, t string) bool {
	switch y.Kind {
	case yaml.MappingNode:
		return t == "object"
	case yaml.SequenceNode:
		return t == "array"
	}
	switch t {
	case "string":
		return y.Tag == "!!str" || y.Tag == "!!timestamp" || y.Tag == "!!binary"
	case "boolean":
		return y.Tag == "!!bool" || y.Tag == "!!str" && y.Style == 0 && slices.Contains([]string{"yes", "no", "on", "off"}, strings.ToLower(y.Value))
	case "integer":
		if y.Tag == "!!float" {
			f, err := strconv.ParseFloat(y.Value, 64)
			return err == nil && f == float64(int64(f))
		}
		return y.Tag == "!!int"
	case "number":
		return y.Tag == "!!int" || y.Tag == "!!float"
	case "null":
		return y.Tag == "!!null"
	}
	return false
}

func kindName(y *yaml.Node) string {
	switch y.Kind {
	case yaml.MappingNode:
		return "an object"
	case yaml.SequenceNode:
		return "a list"
	}
	switch y.Tag {
	case "!!bool":
		return "a boolean"
	case "!!int", "!!float":
		return "a number"
	case "!!null":
		return "empty"
	}
	return "a string"
}

// enumTakes says whether y is one of enum's values. Nothing written yet is
// taken for one.
func enumTakes(enum []any, y *yaml.Node) bool {
	return y.Kind == yaml.ScalarNode && (y.Tag == "!!null" || slices.ContainsFunc(enum, func(v any) bool {
		s, ok := scalarText(v)
		return ok && s == y.Value
	}))
}

// scalarWhy is why n doesn't take the scalar y, "" when it does.
func scalarWhy(y *yaml.Node, n *node) string {
	if n.pattern != nil && isType(y, "string") && !n.pattern.MatchString(y.Value) {
		if len(n.examples) > 0 {
			if ex, ok := scalarText(n.examples[0]); ok {
				return fmt.Sprintf("%q isn't written as this key wants, like %q", y.Value, ex)
			}
		}
		if d := doc([]*node{n}); d != "" {
			return fmt.Sprintf("%q isn't written as this key wants. %s", y.Value, d)
		}
		return fmt.Sprintf("%q isn't written as this key wants: %s", y.Value, n.pattern)
	}
	if n.minimum != nil || n.maximum != nil {
		f, err := strconv.ParseFloat(y.Value, 64)
		if err == nil && n.minimum != nil && f < *n.minimum {
			return fmt.Sprintf("should be %v or more", *n.minimum)
		}
		if err == nil && n.maximum != nil && f > *n.maximum {
			return fmt.Sprintf("should be %v or less", *n.maximum)
		}
	}
	return ""
}

func oneOfWhy(got string, vals []string) string {
	const most = 8
	msg := fmt.Sprintf("%q isn't one of ", got)
	if len(vals) > most {
		return msg + strings.Join(vals[:most], ", ") + ", …"
	}
	return msg + strings.Join(vals, ", ")
}

// nearest is the key of props key is a slip of, or "".
func nearest(key string, props map[string]*node) string {
	best, at := "", min(2, len(key)/3)+1
	for name, n := range props {
		if n.never {
			continue
		}
		if d := distance(strings.ToLower(key), strings.ToLower(name)); d < at || d == at && best != "" && name < best {
			best, at = name, d
		}
	}
	return best
}

// distance is how many letters to add, drop, change or swap with the next
// to turn a into b.
func distance(a, b string) int {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}
	for j := range rows[0] {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			rows[i][j] = min(rows[i-1][j]+1, rows[i][j-1]+1, rows[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				rows[i][j] = min(rows[i][j], rows[i-2][j-2]+1)
			}
		}
	}
	return rows[len(a)][len(b)]
}
