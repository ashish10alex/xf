// Package yamlschema knows the YAML files of Dataform and dbt projects by
// their JSON Schemas: what can be typed at a place in one (Complete), what
// in it is wrong (Check) and what a key does (Hover). It reads the text
// alone, so it needs no compile and no warehouse.
//
// files.go says which schemas a project's file has; complete.go and
// check.go read the file. The schemas are in schemas/.
package yamlschema

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

//go:embed schemas
var schemaFiles embed.FS

// Schema is a JSON Schema (draft-07), read for the keywords node has. It
// leaves the others out (if, not, format…), so it accepts what only they
// would refuse.
type Schema struct {
	root *node
}

// node is one schema in a Schema.
type node struct {
	never       bool // the schema false: nothing is valid
	types       []string
	props       map[string]*node
	patterns    []patternProp
	additional  *node // nil takes any other key
	items       *node
	required    []string
	enum        []any
	pattern     *regexp.Regexp
	anyOf       []*node // oneOf's too: that one alone matches isn't checked
	allOf       []*node
	ref         string
	target      *node
	minimum     *float64
	maximum     *float64
	description string
	deflt       any
	examples    []any
	deprecated  bool
}

type patternProp struct {
	re   *regexp.Regexp
	node *node
}

// rawNode is a schema as JSON has it.
type rawNode struct {
	Type        json.RawMessage            `json:"type"`
	Properties  map[string]json.RawMessage `json:"properties"`
	Patterns    map[string]json.RawMessage `json:"patternProperties"`
	Additional  json.RawMessage            `json:"additionalProperties"`
	Items       json.RawMessage            `json:"items"`
	Required    []string                   `json:"required"`
	Enum        []any                      `json:"enum"`
	Const       json.RawMessage            `json:"const"`
	Pattern     string                     `json:"pattern"`
	AnyOf       []json.RawMessage          `json:"anyOf"`
	OneOf       []json.RawMessage          `json:"oneOf"`
	AllOf       []json.RawMessage          `json:"allOf"`
	Ref         string                     `json:"$ref"`
	Minimum     *float64                   `json:"minimum"`
	Maximum     *float64                   `json:"maximum"`
	Description string                     `json:"description"`
	Default     any                        `json:"default"`
	Examples    []any                      `json:"examples"`
	Deprecated  bool                       `json:"deprecated"`
}

// Parse reads a JSON Schema.
func Parse(raw []byte) (*Schema, error) {
	var top struct {
		Definitions map[string]json.RawMessage `json:"definitions"`
		Defs        map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	p := parser{named: map[string]*node{}}
	root, err := p.node(raw)
	if err != nil {
		return nil, err
	}
	p.named["#"] = root
	for prefix, defs := range map[string]map[string]json.RawMessage{"#/definitions/": top.Definitions, "#/$defs/": top.Defs} {
		for name, def := range defs {
			n, err := p.node(def)
			if err != nil {
				return nil, fmt.Errorf("%s%s: %w", prefix, name, err)
			}
			p.named[prefix+name] = n
		}
	}
	for _, n := range p.refs {
		if n.target = p.named[n.ref]; n.target == nil {
			return nil, fmt.Errorf("no schema at %s", n.ref)
		}
	}
	return &Schema{root: root}, nil
}

type parser struct {
	named map[string]*node
	refs  []*node
}

func (p *parser) node(raw json.RawMessage) (*node, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return &node{}, nil
	case "false":
		return &node{never: true}, nil
	}
	var r rawNode
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	n := &node{required: r.Required, enum: r.Enum, ref: r.Ref, minimum: r.Minimum, maximum: r.Maximum,
		description: r.Description, deflt: r.Default, examples: r.Examples, deprecated: r.Deprecated}
	if n.ref != "" {
		p.refs = append(p.refs, n)
	}
	if len(r.Const) > 0 {
		var v any
		if err := json.Unmarshal(r.Const, &v); err != nil {
			return nil, err
		}
		n.enum = []any{v}
	}
	if len(r.Type) > 0 {
		var one string
		if json.Unmarshal(r.Type, &one) == nil {
			n.types = []string{one}
		} else if err := json.Unmarshal(r.Type, &n.types); err != nil {
			return nil, err
		}
	}
	// A pattern Go's regexp can't read (a lookahead) isn't checked.
	if r.Pattern != "" {
		n.pattern, _ = regexp.Compile(r.Pattern)
	}
	var err error
	if r.Properties != nil {
		n.props = make(map[string]*node, len(r.Properties))
		for name, raw := range r.Properties {
			if n.props[name], err = p.node(raw); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	for _, pat := range slices.Sorted(maps.Keys(r.Patterns)) {
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
		sub, err := p.node(r.Patterns[pat])
		if err != nil {
			return nil, err
		}
		n.patterns = append(n.patterns, patternProp{re, sub})
	}
	if len(r.Additional) > 0 {
		if n.additional, err = p.node(r.Additional); err != nil {
			return nil, err
		}
	}
	// items as a list gives each place its own schema, which isn't read.
	if len(r.Items) > 0 && r.Items[0] != '[' {
		if n.items, err = p.node(r.Items); err != nil {
			return nil, err
		}
	}
	for _, list := range []struct {
		raws []json.RawMessage
		to   *[]*node
	}{{r.AnyOf, &n.anyOf}, {r.OneOf, &n.anyOf}, {r.AllOf, &n.allOf}} {
		for _, raw := range list.raws {
			sub, err := p.node(raw)
			if err != nil {
				return nil, err
			}
			*list.to = append(*list.to, sub)
		}
	}
	return n, nil
}

var loaded sync.Map // name → func() (*Schema, error)

// Load is the schema schemas/<name>.json, read once.
func Load(name string) (*Schema, error) {
	f, _ := loaded.LoadOrStore(name, sync.OnceValues(func() (*Schema, error) {
		raw, err := schemaFiles.ReadFile("schemas/" + name + ".json")
		if err != nil {
			return nil, err
		}
		s, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return s, nil
	}))
	return f.(func() (*Schema, error))()
}

// ---- walking a schema ----

// parts are n and every schema it is made of: its $ref's, its allOf's and
// each of its anyOf's and oneOf's.
func (n *node) parts() []*node {
	var out []*node
	seen := map[*node]bool{}
	var add func(n *node)
	add = func(n *node) {
		if n == nil || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
		add(n.target)
		for _, s := range n.allOf {
			add(s)
		}
		for _, s := range n.anyOf {
			add(s)
		}
	}
	add(n)
	return out
}

func partsOf(nodes []*node) []*node {
	var out []*node
	for _, n := range nodes {
		out = append(out, n.parts()...)
	}
	return out
}

// child is the schema n itself (none of its parts) has for key, and
// whether it names the key rather than taking any.
func (n *node) child(key string) (sub *node, named bool) {
	if s, ok := n.props[key]; ok {
		return s, true
	}
	for _, p := range n.patterns {
		if p.re.MatchString(key) {
			return p.node, true
		}
	}
	return n.additional, false
}

// step is one step from the top of a file to a place in it: into a key of
// a mapping, or into an item of a list.
type step struct {
	key  string
	item bool
}

// at are the schemas of what path leads to. A key that one of the schemas
// names is only that one's: those that take any key there say nothing.
func (s *Schema) at(path []step) []*node {
	nodes := []*node{s.root}
	for _, st := range path {
		var named, other []*node
		for _, n := range partsOf(nodes) {
			if st.item {
				if n.items != nil {
					named = append(named, n.items)
				}
				continue
			}
			sub, isNamed := n.child(st.key)
			if sub == nil || sub.never {
				continue
			}
			if isNamed {
				named = append(named, sub)
			} else {
				other = append(other, sub)
			}
		}
		if nodes = named; len(nodes) == 0 {
			nodes = other
		}
	}
	return nodes
}

// names says whether the schema has the last key of path, or says
// something of the item there.
func (s *Schema) names(path []step) bool {
	last := path[len(path)-1]
	return slices.ContainsFunc(partsOf(s.at(path[:len(path)-1])), func(n *node) bool {
		if last.item {
			return n.items != nil
		}
		_, named := n.child(last.key)
		return named
	})
}

// doc is the first description the nodes have, the outer one first. What
// only one of an anyOf's choices says isn't the key's.
func doc(nodes []*node) string {
	for _, n := range nodes {
		for seen := 0; n != nil && seen < 10; seen++ {
			if n.description != "" {
				return strings.TrimSpace(n.description)
			}
			if n.target == nil && len(n.allOf) == 1 {
				n = n.allOf[0]
			} else {
				n = n.target
			}
		}
	}
	return ""
}

// typeName says what the nodes take: "string", "boolean or string",
// "list of objects".
func typeName(nodes []*node) string {
	var out []string
	for _, n := range partsOf(nodes) {
		for _, t := range n.types {
			name := t
			switch t {
			case "null":
				continue
			case "array":
				name = "list"
				if of := itemType(n); of != "" {
					name = "list of " + of + "s"
				}
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		if len(n.types) == 0 && len(n.enum) > 0 && !slices.Contains(out, "string") {
			out = append(out, "string")
		}
	}
	return orList(out)
}

// itemType is the one type the items of n have, or "" for several. It
// looks no deeper, as a list may hold lists of its own kind.
func itemType(n *node) string {
	if n.items == nil {
		return ""
	}
	one := ""
	for _, p := range n.items.parts() {
		for _, t := range p.types {
			if t == "null" || t == one {
				continue
			}
			if one != "" {
				return ""
			}
			one = t
		}
	}
	if one == "array" {
		return "list"
	}
	return one
}

func orList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// values are the values the nodes name: enforced ones (enum, true and
// false), and with suggested the defaults and examples too.
func values(nodes []*node, suggested bool) (out []string) {
	defer func() {
		slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(valueRank(a), valueRank(b)) })
	}()
	add := func(v any) {
		if s, ok := scalarText(v); ok && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, n := range partsOf(nodes) {
		for _, v := range n.enum {
			add(v)
		}
		if slices.Contains(n.types, "boolean") && len(n.enum) == 0 {
			add(true)
			add(false)
		}
		if suggested {
			add(n.deflt)
			for _, v := range n.examples {
				add(v)
			}
		}
	}
	return out
}

// scalarText is v as a YAML file would write it, when it is a scalar with
// something to write.
func scalarText(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, v != ""
	case bool:
		return strconv.FormatBool(v), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	return "", false
}

// byUse orders keys: required, then the ones a file most often has, then
// by name.
func byUse(required func(string) bool) func(a, b string) int {
	rank := func(k string) int {
		if required(k) {
			return 0
		}
		if i := slices.Index(commonKeys, strings.TrimPrefix(k, "+")); i >= 0 {
			return i + 1
		}
		return len(commonKeys) + 1
	}
	return func(a, b string) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b)) }
}

// commonKeys are the keys listed before the rest, which in a dbt config
// are over a hundred, most of them one warehouse's.
var commonKeys = []string{"version", "name", "description", "models", "sources", "tables", "columns", "data_type", "data_tests", "tests",
	"config", "materialized", "schema", "alias", "tags", "enabled", "meta", "unique_key", "partition_by", "cluster_by", "incremental_strategy", "on_schema_change", "severity"}

// commonValues are listed before a key's other values.
var commonValues = []string{"table", "view", "incremental", "ephemeral"}

func valueRank(v string) int {
	if i := slices.Index(commonValues, v); i >= 0 {
		return i
	}
	return len(commonValues)
}
