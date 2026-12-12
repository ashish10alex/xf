package yamlschema

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func dbtSet(t *testing.T, file string) *Set {
	t.Helper()
	s, err := For(t.TempDir(), file, true)
	if err != nil || s == nil {
		t.Fatalf("no schemas for %s: %v", file, err)
	}
	return s
}

func told(list []Problem) string {
	var out []string
	for _, p := range list {
		out = append(out, fmt.Sprintf("%d:%d-%d %s: %s", p.Line, p.Start, p.End, p.Severity, p.Message))
	}
	return strings.Join(out, "\n")
}

// What a properties file gets wrong is marked where it is, and nothing
// else is: an editor that marks what dbt runs is worse than none.
func TestDbtCheck(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	for _, c := range []struct{ name, text, want string }{
		{"a typo in a key", "models:\n  - name: a\n    colums:\n      - name: b\n", `2:4-10 warning: unknown key "colums": did you mean "columns"?`},
		{"a typo in a needed key is told once", "models:\n  - nme: a\n", `1:4-7 warning: unknown key "nme": did you mean "name"?`},
		{"a typo in a config", "models:\n  - name: a\n    config:\n      materialised: table\n", `3:6-18 warning: unknown key "materialised": did you mean "materialized"?`},
		{"a list that isn't one", "models:\n  name: a\n", `1:2-9 warning: should be a list of objects, not an object`},
		{"a value of the wrong type", "models:\n  - name: a\n    config:\n      enabled: maybe\n", `3:15-20 warning: should be a boolean, not a string`},
		{"a value not in the list", "models:\n  - name: a\n    access: pubic\n", `2:12-17 warning: "pubic" isn't one of private, protected, public`},
		{"a value in a flow mapping", "sources:\n  - name: a\n    freshness:\n      warn_after: {count: 12, period: hours}\n", `3:38-43 warning: "hours" isn't one of day, hour, minute`},
		{"a missing key", "unit_tests:\n  - name: a\n    model: b\n    given: []\n", `1:4-8 warning: needs "expect"`},
		{"a key twice", "models:\n  - name: a\n    name: b\n", `2:4-8 warning: "name" is already on line 2`},
		{"not YAML", "models:\n  - name: a\n    description: x: y\n", `2:4-21 error: not valid YAML: mapping values are not allowed in this context`},
		{"a tab", "models:\n\t- name: a\n", `1:1-10 error: not valid YAML: a tab can't indent YAML: use spaces`},
		{"columns count in UTF-16 units", "models:\n  - {name: \"😀\", colums: []}\n", `1:17-23 warning: unknown key "colums": did you mean "columns"?`},

		{"dbt v1's keys", "version: 2\nmodels:\n  - name: a\n    meta: {owner: me}\n    docs: {show: false}\n    tests:\n      - unique\n      - dbt_utils.equality:\n          compare_model: ref('b')\n    columns:\n      - name: b\n        meta: {pii: true}\n        tags: [x]\n        tests:\n          - accepted_values:\n              values: [1, 2]\n", ""},
		{"dbt v2's keys", "models:\n  - name: a\n    config: {meta: {owner: me}}\n    data_tests:\n      - relationships:\n          arguments: {to: ref('b'), field: id}\n    columns:\n      - name: b\n        config: {tags: [x]}\n", ""},
		{"a project's own config", "models:\n  - name: a\n    config: {our_own_key: 1}\n", ""},
		{"Jinja for any type", "models:\n  - name: a\n    config:\n      enabled: \"{{ target.name == 'prod' }}\"\n", ""},
		{"YAML 1.1's booleans, as dbt reads them", "models:\n  - name: a\n    config: {enabled: yes}\n", ""},
		{"a place for anchors", "x-common: &c\n  config: {tags: [x]}\nmodels:\n  - name: a\n    <<: *c\n", ""},
		{"an empty file", "", ""},
		{"comments alone", "# nothing yet\n", ""},
	} {
		if got := told(s.Check(c.text)); got != c.want {
			t.Errorf("%s:\n%s\ngot  %s\nwant %s", c.name, c.text, got, c.want)
		}
	}
}

func TestDbtProjectCheck(t *testing.T) {
	s := dbtSet(t, "dbt_project.yml")
	for _, c := range []struct{ name, text, want string }{
		{"a typo in a path", "name: a\nmodel-path: [models]\n", `1:0-10 warning: unknown key "model-path": did you mean "model-paths"?`},
		{"a typo in a folder's config", "name: a\nmodels:\n  a:\n    +materialzed: table\n", `3:4-16 warning: unknown key "+materialzed": did you mean "+materialized"?`},
		{"folders and their configs", "name: a\nmodels:\n  a:\n    marts:\n      +materialized: table\n      +schema: marts\n    +enabled: \"{{ var('on', true) }}\"\nvars:\n  any: [1, two]\n", ""},
	} {
		if got := told(s.Check(c.text)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.name, got, c.want)
		}
	}
}

// The example projects' files, which dbt compiles, have nothing marked.
func TestExamplesAreClean(t *testing.T) {
	n := 0
	for _, root := range []string{"dbt", "dbt-databricks", "dbt-hooks", "dbt-snowflake", "dbt-broken"} {
		root = filepath.Join("..", "..", "examples", root)
		err := filepath.WalkDir(root, func(file string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			s, err := For(root, filepath.ToSlash(rel), true)
			if err != nil || s == nil {
				return err
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			n++
			if got := s.Check(string(raw)); len(got) > 0 {
				t.Errorf("%s:\n%s", file, told(got))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 8 {
		t.Errorf("checked %d files, want the examples' dbt_project.yml and properties files", n)
	}
}

// labelsAt completes text at its |.
func labelsAt(t *testing.T, s *Set, text string) (labels []string, items []Item) {
	t.Helper()
	at := strings.LastIndexByte(text, '|')
	items = s.Complete(text[:at]+text[at+1:], at)
	for _, i := range items {
		labels = append(labels, i.Label)
	}
	return labels, items
}

func TestDbtComplete(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	for _, c := range []struct {
		name, text string
		has, hasnt []string
	}{
		{"the top", "|", []string{"models", "sources", "exposures"}, []string{"name"}},
		{"a list's item", "models:\n  - |", []string{"name", "columns"}, []string{"models"}},
		{"a list at its key's column", "models:\n- name: a\n  |", []string{"columns"}, []string{"name", "models"}},
		{"keys above and below are taken", "models:\n  - name: a\n    |\n    description: x\n  - columns: []\n", []string{"columns"}, []string{"name", "description"}},
		{"the next item has its own", "sources:\n  - name: a\n    tables:\n      - name: b\n      - |", []string{"name", "columns"}, []string{"tables"}},
		{"back out of a list", "models:\n  - name: a\n    columns:\n      - name: b\n    |", []string{"config"}, []string{"data_type", "columns"}},
		{"a test's name", "models:\n  - name: a\n    data_tests:\n      - |", []string{"unique", "not_null", "relationships"}, nil},
		{"a list in brackets", "models:\n  - name: a\n    data_tests: [unique, |]", []string{"not_null"}, []string{"relationships"}},
		{"a value", "models:\n  - name: a\n    config:\n      materialized: |", []string{"table", "view", "incremental"}, []string{"name"}},
		{"a quoted value", "models:\n  - name: a\n    config:\n      materialized: \"t|\"", []string{"table"}, nil},
		{"a boolean", "models:\n  - name: a\n    config:\n      enabled: |", []string{"true", "false"}, nil},
		{"Windows line ends", "models:\r\n  - name: a\r\n    |\r\n", []string{"columns"}, []string{"name"}},
	} {
		labels, _ := labelsAt(t, s, c.text)
		for _, want := range c.has {
			if !slices.Contains(labels, want) {
				t.Errorf("%s: no %q in %v", c.name, want, labels)
			}
		}
		for _, not := range c.hasnt {
			if slices.Contains(labels, not) {
				t.Errorf("%s: %q in %v", c.name, not, labels)
			}
		}
	}
	for _, text := range []string{
		"models:\n  - name: a\n    description: so|",
		"models:\n  - name: a\n    description: >\n      fo|",
		"models:\n  - name: a # th|",
		"# mo|",
		"models:\n  - name: a\n    description:|",
	} {
		if labels, _ := labelsAt(t, s, text); len(labels) > 0 {
			t.Errorf("%q completes %v, want nothing", text, labels)
		}
	}
}

// A completion writes what the key takes next, where it goes.
func TestDbtCompleteInserts(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	insert := func(text, label string) string {
		_, items := labelsAt(t, s, text)
		for _, i := range items {
			if i.Label == label {
				at := strings.LastIndexByte(text, '|')
				return text[i.From:at] + " → " + i.Insert
			}
		}
		return "none"
	}
	for _, c := range []struct{ text, label, want string }{
		{"models:\n  - na|", "name", "na → name: "},
		{"models:\n  - name: a\n    col|", "columns", "col → columns:\n      - "},
		{"models:\n  - name: a\n    con|", "config", "con → config:\n      "},
		{"models:\n  - name: a\n    des|: x", "description", "des → description"},
		{"models:\n  - name: a\n    config:\n      materialized: in|", "incremental", "in → incremental"},
	} {
		if got := insert(c.text, c.label); got != c.want {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
	if labels, _ := labelsAt(t, dbtSet(t, "dbt_project.yml"), "models:\n  a:\n    +mat|"); !slices.Contains(labels, "+materialized") || slices.Contains(labels, "materialized") {
		t.Errorf("a folder's configs = %v, want +materialized and not materialized", labels[:min(9, len(labels))])
	}
}

func TestDbtHover(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	text := "models:\n  - name: a\n    access: public\n    config:\n      our_own: 1\n"
	d := s.Hover(text, strings.Index(text, "access")+2)
	if d == nil || d.Key != "access" || d.Type != "string" || !slices.Equal(d.Values, []string{"private", "protected", "public"}) || text[d.From:d.To] != "access" {
		t.Errorf("hover on access = %+v", d)
	}
	for _, word := range []string{"public", "our_own"} {
		if d := s.Hover(text, strings.Index(text, word)+1); d != nil {
			t.Errorf("hover on %s = %+v, want none", word, d)
		}
	}
}

// Which files have schemas follows dbt_project.yml's paths.
func TestFor(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dbt_project.yml"), []byte("name: a\nmodel-paths: [transform/models]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		file string
		dbt  bool
		want bool
	}{
		{"dbt_project.yml", true, true},
		{"packages.yml", true, true},
		{"dependencies.yml", true, true},
		{"selectors.yml", true, true},
		{"transform/models/marts/_marts.yml", true, true},
		{"models/schema.yml", true, false},
		{"seeds/seeds.yaml", true, true},
		{"macros/m.yml", true, true},
		{"profiles.yml", true, false},
		{".github/workflows/ci.yml", true, false},
		{"models/a.sql", true, false},
		{"models/schema.yml", false, false},
		{"definitions/actions.yaml", false, false},
	} {
		s, err := For(root, c.file, c.dbt)
		if err != nil {
			t.Fatal(err)
		}
		if (s != nil) != c.want {
			t.Errorf("%s (dbt %v) has a schema: %v, want %v", c.file, c.dbt, s != nil, c.want)
		}
	}
}

// Aliases that hold themselves, or ever more aliases, end.
func TestAliasesEnd(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	s.Check("models: &a\n  - name: b\n    columns: *a\n")
	var b strings.Builder
	b.WriteString("x-0: &a0 [{name: n}]\n")
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&b, "x-%d: &a%d [*a%d, *a%d, *a%d, *a%d]\n", i, i, i-1, i-1, i-1, i-1)
	}
	b.WriteString("models: *a29\n")
	s.Check(b.String())
}

// Every cursor place in a file is safe to complete at and hover over.
func TestAnyOffset(t *testing.T) {
	s := dbtSet(t, "models/schema.yml")
	text := "models:\r\n  - name: \"a: b\"\n\n    description: |-\n      é # x\n   -\n- - x: [1, {a: b}]\n\t\n  'q': &z !!str v\n:"
	for i := range len(text) + 1 {
		s.Complete(text, i)
		s.Hover(text, i)
		Place(text, i)
		s.Check(text[:i])
	}
}
