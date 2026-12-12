package web

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/yamlschema"
)

// The source pane's YAML (ADR 0051): a Dataform project's
// workflow_settings.yaml and a dbt project's files are completed, checked
// and explained from their JSON Schemas, with no compile and no warehouse,
// so it works on the text as it is typed.

// yamlSet are the schemas of file, or nil when it has none; err says the
// pane may not touch it.
func (p *projectState) yamlSet(file string) (*yamlschema.Set, error) {
	if langOf(file) != "yaml" {
		return nil, nil
	}
	if _, err := p.sourcePath(file); err != nil {
		return nil, err
	}
	return yamlschema.For(p.deps.Root, file, p.tool == "dbt")
}

// sourceYAML answers with what is wrong in a YAML file's text by its
// schemas; schema is false for one that has none.
func (p *projectState) sourceYAML(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	if !readSourceJSON(w, r, &req) {
		return
	}
	set, err := p.yamlSet(req.File)
	if err != nil {
		sourceError(w, err)
		return
	}
	out := []diagnosticView{}
	if set != nil {
		for _, d := range set.Check(req.Text) {
			out = append(out, diagnosticView{Line: d.Line, Start: d.Start, End: d.End, Severity: d.Severity, Message: d.Message, Source: set.Name})
		}
	}
	writeJSON(w, struct {
		Schema      bool             `json:"schema"`
		Diagnostics []diagnosticView `json:"diagnostics"`
	}{set != nil, out})
}

// yamlCompletions are what can be typed at offset (in bytes) of a YAML
// file: its schemas' keys and values, and in dbt the project's own names.
func (p *projectState) yamlCompletions(set *yamlschema.Set, text string, offset int) []completionView {
	out := []completionView{}
	units := utf16Offsets(text)
	if p.tool == "dbt" {
		for _, c := range dbtNameCompletions(p.graph(), text, offset) {
			c.From = units(c.From)
			out = append(out, c)
		}
		if len(out) > 0 {
			return out
		}
	}
	for _, i := range set.Complete(text, offset) {
		kind := "configKey"
		if i.Kind == "value" {
			kind = "configValue"
		}
		out = append(out, completionView{Label: i.Label, Detail: i.Detail, Doc: i.Doc, Insert: i.Insert, From: units(i.From), Kind: kind})
	}
	return out
}

// yamlRef is a ref's name being typed, as a test's to: and an exposure's
// depends_on have it.
var yamlRef = regexp.MustCompile(`\bref\(\s*['"]([\w.]*)$`)

// yamlNamed are the kinds a properties file's lists name, by the list.
var yamlNamed = map[string]func(project.ActionKind) bool{
	"models": func(k project.ActionKind) bool {
		switch k {
		case project.KindSeed, project.KindSnapshot, project.KindTest, project.KindAnalysis, project.KindExposure:
			return false
		}
		return true
	},
	"seeds":     func(k project.ActionKind) bool { return k == project.KindSeed },
	"snapshots": func(k project.ActionKind) bool { return k == project.KindSnapshot },
}

// dbtNameCompletions are the project's models where the text at offset
// names one: in ref('…'), as a unit test's model, or as the name of an
// entry of models:, seeds: or snapshots:.
func dbtNameCompletions(g *project.Graph, text string, offset int) []completionView {
	if g == nil {
		return nil
	}
	line := text[strings.LastIndexByte(text[:offset], '\n')+1 : offset]
	takes, from := func(project.ActionKind) bool { return true }, 0
	if m := yamlRef.FindStringSubmatch(line); m != nil {
		from = offset - len(m[1])
		takes = func(k project.ActionKind) bool {
			return k != project.KindTest && k != project.KindAnalysis && k != project.KindExposure
		}
	} else {
		keys, at, ok := yamlschema.Place(text, offset)
		if !ok || !typingName.MatchString(text[at:offset]) {
			return nil
		}
		from = at
		switch {
		case slices.Equal(keys, []string{"unit_tests", "", "model"}):
			takes = yamlNamed["models"]
		case len(keys) == 3 && keys[1] == "" && keys[2] == "name" && yamlNamed[keys[0]] != nil:
			takes = yamlNamed[keys[0]]
		default:
			return nil
		}
	}
	var out []completionView
	seen := map[string]bool{}
	for _, a := range g.Actions {
		n := a.DbtName
		if n == nil || n.Source != "" || !n.Latest || a.Disabled || seen[n.Name] || !takes(a.Kind) {
			continue
		}
		seen[n.Name] = true
		out = append(out, completionView{Label: n.Name, Detail: a.Kind.String(), Insert: n.Name, From: from, Kind: "dependency"})
	}
	slices.SortFunc(out, func(a, b completionView) int { return strings.Compare(a.Label, b.Label) })
	return out
}

var typingName = regexp.MustCompile(`^\w*$`)

// yamlKey is the key at offset (in UTF-16 units) of a YAML file, as a hover
// shows it, or nil.
func yamlKey(set *yamlschema.Set, text string, offset int) *configKeyView {
	d := set.Hover(text, byteAt(text, offset))
	if d == nil {
		return nil
	}
	return &configKeyView{From: unitsAt(text, d.From), To: unitsAt(text, d.To), Path: d.Key, Kind: d.Type, Doc: d.Text, Values: d.Values}
}
