package yamlschema

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Set are the schemas of one kind of file. dbt's files have two: dbt v2's
// and, as older files still write keys v2 moved, dbt-core's. Neither is
// right alone (each refuses keys real projects have), so a Set's problems
// are those every one of its schemas has.
type Set struct {
	schemas []*Schema
	// severity is its problems': "error" where the tool refuses the file,
	// "warning" where it may run anyway.
	severity string
	// Name says whose file it is, as the source of its problems.
	Name string
}

// dbtPaths are the folders dbt reads properties files from, by the key of
// dbt_project.yml that names them.
var dbtPaths = map[string][]string{
	"model-paths":    {"models"},
	"seed-paths":     {"seeds"},
	"snapshot-paths": {"snapshots"},
	"macro-paths":    {"macros"},
	"analysis-paths": {"analyses"},
	"test-paths":     {"tests"},
	"function-paths": {"functions"},
}

// For is the Set of file (relative to the project's root, with forward
// slashes), or nil when it has no schema. dbt says the project is a dbt
// one, else it is a Dataform one.
func For(root, file string, dbt bool) (*Set, error) {
	if !dbt {
		if file == "workflow_settings.yaml" {
			// One schema, made from what the CLI compiles and refuses.
			return load("workflow_settings", "error", "workflow_settings")
		}
		return nil, nil
	}
	ext := path.Ext(file)
	if ext != ".yml" && ext != ".yaml" {
		return nil, nil
	}
	switch file {
	case "dbt_project.yml", "packages.yml", "dependencies.yml", "selectors.yml":
		return loadDbt(strings.TrimSuffix(file, ext))
	}
	for _, dir := range propertyPaths(root) {
		if dir == "." || strings.HasPrefix(file, dir+"/") {
			return loadDbt("dbt_yml_files")
		}
	}
	return nil, nil
}

func loadDbt(name string) (*Set, error) {
	return load("dbt yaml", "warning", "dbt/"+name+"-latest-fusion", "dbt/"+name+"-latest")
}

func load(name, severity string, schemas ...string) (*Set, error) {
	set := &Set{Name: name, severity: severity}
	for _, file := range schemas {
		s, err := Load(file)
		if err != nil {
			return nil, err
		}
		set.schemas = append(set.schemas, s)
	}
	return set, nil
}

// propertyPaths are the folders root's dbt_project.yml has dbt read, or
// dbt's own defaults.
func propertyPaths(root string) []string {
	conf := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(root, "dbt_project.yml")); err == nil {
		_ = yaml.Unmarshal(raw, &conf) // what can't be read has the defaults
	}
	var out []string
	for key, dirs := range dbtPaths {
		if list, ok := conf[key].([]any); ok {
			dirs = nil
			for _, d := range list {
				if s, ok := d.(string); ok {
					dirs = append(dirs, path.Clean(filepath.ToSlash(s)))
				}
			}
		}
		out = append(out, dirs...)
	}
	return out
}

// Check says what is wrong in text: what isn't YAML, and what a schema of
// the set refuses and every other one bears out (see vouches).
func (s *Set) Check(text string) []Problem {
	lists := make([][]Problem, len(s.schemas))
	for i, schema := range s.schemas {
		lists[i] = schema.Check(text)
	}
	if len(lists) == 1 {
		return lists[0]
	}
	var out []Problem
	for i, list := range lists {
		for _, p := range list {
			if p.unknown && strings.HasPrefix(p.path, "\x00x-") {
				// By custom a place for YAML anchors. dbt reads past it, with a
				// deprecation warning (v1) or a note that it is unused (v2).
				continue
			}
			borneOut := true
			for j, other := range s.schemas {
				borneOut = borneOut && (i == j || !vouches(other, lists[j], p))
			}
			if !borneOut {
				continue
			}
			// Of two at one place, what is wrong with a key's value says
			// more than that a schema doesn't have the key.
			if at := slices.IndexFunc(out, func(o Problem) bool { return o.path == p.path }); at >= 0 {
				if out[at].unknown && !p.unknown {
					out[at] = p
				}
				continue
			}
			out = append(out, p)
		}
	}
	for i := range out {
		// Text that isn't YAML (no path) is an error to every reader.
		if out[i].path != "" {
			out[i].Severity = s.severity
		}
	}
	slices.SortStableFunc(out, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Start, b.Start))
	})
	return out
}

// vouches says whether schema, whose own problems are theirs, has p's place
// right: it names that place, and refuses nothing there. One that doesn't
// name it bears out a wrong value and a key that is a slip of another, but
// not a key that is only unknown (a project's own config) or missing (the
// one that wants it may be the older), nor anything in a test, where dbt v2
// refuses the arguments v1 takes.
func vouches(schema *Schema, theirs []Problem, p Problem) bool {
	if slices.ContainsFunc(theirs, func(o Problem) bool { return o.path == p.path }) {
		return false
	}
	if p.path == "" || p.missing || inTest(p.path) || p.unknown && p.near == "" {
		return true
	}
	return schema.names(steps(p.path))
}

func inTest(path string) bool {
	return strings.Contains(path, "\x00tests\x00") || strings.Contains(path, "\x00data_tests\x00")
}

// Complete says what can be typed at offset (in bytes) of text: what each
// schema says, one entry a name.
func (s *Set) Complete(text string, offset int) []Item {
	nodes := func(p []step) []*node {
		var out []*node
		for _, schema := range s.schemas {
			out = append(out, schema.at(p)...)
		}
		return out
	}
	return complete(nodes, text, offset)
}

// Hover is what the key at offset (in bytes) of text does, or nil.
func (s *Set) Hover(text string, offset int) *Doc {
	var out *Doc
	for _, schema := range s.schemas {
		d := schema.Hover(text, offset)
		if d == nil {
			continue
		}
		if out == nil {
			out = d
		}
		out.Text = cmp.Or(out.Text, d.Text)
	}
	return out
}
