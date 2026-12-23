package diagnose

import (
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ashish10alex/xf/internal/project"
)

// A dry run's error is a place in the CREATE PROPERTY GRAPH statement
// Dataform makes of a graph.yaml, whose text isn't in the file. So the error
// is placed by what it names: the entity or relationship whose line of the
// statement it is on, and in it the column.

// graphName is the column an error names.
var graphName = regexp.MustCompile("(?:Unrecognized name: |Column '|Name )`?([\\w.]+)")

// placeInGraph is the offset in src, a's graph.yaml, of the error msg about
// ddl. exact is false when it is only the entity or relationship the error is
// in, or the file's top.
func placeInGraph(a *project.Action, src []byte, ddl, msg string) (off int, exact bool) {
	var doc yaml.Node
	if yaml.Unmarshal(src, &doc) != nil || len(doc.Content) == 0 {
		return 0, false
	}
	models := yamlGet(doc.Content[0], "semantic_model", "semanticModel")
	if models == nil || len(models.Content) == 0 {
		return 0, false
	}
	model := models.Content[0]
	at := func(n *yaml.Node) int {
		o := scriptOffset(string(src), n.Line, n.Column)
		if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			o++
		}
		return min(o, len(src))
	}

	if m := notFoundName.FindStringSubmatch(msg); m != nil {
		name := project.ActionID(strings.Replace(m[1], ":", ".", 1))
		for _, t := range a.GraphTables {
			if t.Edge || t.Source.ID() != name {
				continue
			}
			source := yamlGet(graphItem(model, t), "source")
			for _, key := range []string{"ref", "name"} {
				if n := yamlGet(source, key); n != nil {
					source = n
				}
			}
			if source != nil && source.Kind == yaml.ScalarNode {
				return at(source), true
			}
		}
		return 0, false
	}

	m := errorAt.FindStringSubmatch(msg)
	if m == nil {
		return 0, false
	}
	line, _ := strconv.Atoi(m[1])
	col, _ := strconv.Atoi(m[2])
	t := graphTableAt(a.GraphTables, ddl, line)
	if t == nil {
		return 0, false
	}
	item := graphItem(model, *t)
	if item == nil {
		return 0, false
	}
	// An error that names no column is about the word it points at.
	name := wordAt(ddl, scriptOffset(ddl, line, col))
	if m := graphName.FindStringSubmatch(msg); m != nil {
		name = m[1]
	}
	if name != "" {
		word := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
		for _, n := range graphColumns(model, item, *t) {
			if !word.MatchString(n.Value) {
				continue
			}
			start := at(n)
			if loc := word.FindIndex(src[start:]); loc != nil {
				return start + loc[0], true
			}
		}
	}
	if n := yamlGet(item, "name"); n != nil {
		return at(n), false
	}
	return at(item), false
}

// graphTableAt is the table that line (from 1) of ddl is about. Dataform
// starts each on a line of its own, "  `project.dataset.table` AS Name …",
// and an expression may take more lines.
func graphTableAt(tables []project.GraphTable, ddl string, line int) *project.GraphTable {
	next := 0
	var at *project.GraphTable
	for i, l := range strings.Split(ddl, "\n") {
		if i == line {
			break
		}
		if next < len(tables) && strings.HasPrefix(l, "  `"+string(tables[next].Source.ID())+"` AS ") {
			at = &tables[next]
			next++
		}
	}
	return at
}

// graphItem is the entity or relationship of model that t is made from.
func graphItem(model *yaml.Node, t project.GraphTable) *yaml.Node {
	list := yamlGet(model, "entities", "datasets")
	if t.Edge {
		list = yamlGet(model, "relationships")
	}
	if list == nil {
		return nil
	}
	for _, item := range list.Content {
		if n := yamlGet(item, "name"); n != nil && strings.Trim(n.Value, "`") == t.Name {
			return item
		}
	}
	return nil
}

// graphColumns are the scalars of item that name columns, or properties
// for a metric, in the order BigQuery reads what they compile to.
func graphColumns(model, item *yaml.Node, t project.GraphTable) []*yaml.Node {
	var out []*yaml.Node
	list := func(n *yaml.Node) {
		switch {
		case n == nil:
		case n.Kind == yaml.ScalarNode:
			out = append(out, n)
		default:
			out = append(out, n.Content...)
		}
	}
	if t.Edge {
		list(yamlGet(item, "from_columns", "fromColumns"))
		list(yamlGet(item, "to_columns", "toColumns"))
		return out
	}
	list(yamlGet(item, "primary_key", "primaryKey"))
	if fields := yamlGet(item, "fields"); fields != nil {
		for _, f := range fields.Content {
			if n := yamlGet(f, "expression"); n != nil {
				out = append(out, n)
			} else if n := yamlGet(f, "name"); n != nil {
				out = append(out, n)
			} else if f.Kind == yaml.ScalarNode {
				out = append(out, f)
			}
		}
	}
	if metrics := yamlGet(model, "metrics"); metrics != nil {
		for _, m := range metrics.Content {
			e, n := yamlGet(m, "entity"), yamlGet(m, "expression")
			if e != nil && n != nil && strings.EqualFold(strings.Trim(e.Value, "`"), t.Name) {
				out = append(out, n)
			}
		}
	}
	return out
}

// yamlGet is the value of the first of keys that n, a mapping, has.
func yamlGet(n *yaml.Node, keys ...string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for _, key := range keys {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
	}
	return nil
}

// wordAt is the identifier that starts at or holds off in text.
func wordAt(text string, off int) string {
	start, end := min(off, len(text)), min(off, len(text))
	for start > 0 && isWordByte(text[start-1]) {
		start--
	}
	for end < len(text) && isWordByte(text[end]) {
		end++
	}
	return text[start:end]
}
