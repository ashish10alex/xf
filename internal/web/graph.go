package web

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
)

// The dependency graph page (ADR 0047): frontend.BuildDepGraph works out
// what a view shows and where; these answer the page with it, each
// action as a list row would show it.

// graphNode is an action of the graph, at its place.
type graphNode struct {
	actionRef
	Col int     `json:"col"`
	Row float64 `json:"row"`
	// Schema is the dataset (or schema) the action builds in, which the
	// page colours it by.
	Schema    string   `json:"schema"`
	Tags      []string `json:"tags,omitempty"`
	Assertion bool     `json:"assertion,omitempty"`
}

// graphResponse is a view of the graph laid out, or why there is none.
type graphResponse struct {
	View       frontend.GraphView `json:"view"`
	Nodes      []graphNode        `json:"nodes"`
	Edges      []frontend.DepEdge `json:"edges"`
	Cols       int                `json:"cols"`
	Rows       float64            `json:"rows"`
	Assertions int                `json:"assertions"`
	Error      string             `json:"error,omitempty"`
}

// graphView answers POST /api/graph with the view asked for.
func (p *projectState) graphView(w http.ResponseWriter, r *http.Request) {
	var v frontend.GraphView
	if !readJSON(w, r, &v) {
		return
	}
	g := p.graph()
	if g == nil {
		writeJSON(w, graphResponse{View: v, Nodes: []graphNode{}, Edges: []frontend.DepEdge{}, Error: "the project hasn't compiled yet"})
		return
	}
	d := frontend.BuildDepGraph(g, v)
	out := graphResponse{View: d.View, Nodes: make([]graphNode, len(d.Nodes)), Edges: nonNil(d.Edges), Cols: d.Cols, Rows: d.Rows, Assertions: d.Assertions}
	for i, n := range d.Nodes {
		a := g.Actions[n.ID]
		out.Nodes[i] = graphNode{actionRef: p.refOf(a), Col: n.Col, Row: n.Row, Schema: a.Target.Schema, Tags: a.Tags, Assertion: frontend.IsAssertion(a)}
	}
	writeJSON(w, out)
}

// graphIndexAction is an action the page's search finds.
type graphIndexAction struct {
	ID        project.ActionID `json:"id"`
	Label     string           `json:"label"`
	Short     string           `json:"short"`
	Assertion bool             `json:"assertion,omitempty"`
}

// graphTag is a tag the page's tag picker lists, with how many actions
// have it.
type graphTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// graphIndex answers GET /api/graph/index: every action, for the page's
// search, and every tag, for its tag picker.
func (p *projectState) graphIndex(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Actions []graphIndexAction `json:"actions"`
		Tags    []graphTag         `json:"tags"`
	}{Actions: []graphIndexAction{}, Tags: []graphTag{}}
	g := p.graph()
	if g == nil {
		writeJSON(w, out)
		return
	}
	count := map[string]int{}
	for _, a := range g.Actions {
		if a.Kind == project.KindUnknown {
			continue
		}
		ref := p.refOf(a)
		out.Actions = append(out.Actions, graphIndexAction{ID: a.ID, Label: ref.Label, Short: ref.Short, Assertion: frontend.IsAssertion(a)})
		for _, t := range a.Tags {
			count[t]++
		}
	}
	slices.SortFunc(out.Actions, func(x, y graphIndexAction) int { return cmp.Compare(x.Label, y.Label) })
	for t, n := range count {
		out.Tags = append(out.Tags, graphTag{Name: t, Count: n})
	}
	slices.SortFunc(out.Tags, func(x, y graphTag) int { return cmp.Compare(x.Name, y.Name) })
	writeJSON(w, out)
}
