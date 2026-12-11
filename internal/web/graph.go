package web

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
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
	// MoreUp and MoreDown count what it reads and what reads it that the
	// view leaves out.
	MoreUp   int `json:"moreUp,omitempty"`
	MoreDown int `json:"moreDown,omitempty"`
}

// graphResponse is a view of the graph laid out, or why there is none.
type graphResponse struct {
	View  frontend.GraphView `json:"view"`
	Nodes []graphNode        `json:"nodes"`
	Edges []frontend.DepEdge `json:"edges"`
	// Schemas lists every dataset in the project, sorted, so each keeps
	// the same distinct colour across every view.
	Schemas    []string `json:"schemas,omitempty"`
	Cols       int      `json:"cols"`
	Rows       float64  `json:"rows"`
	Assertions int      `json:"assertions"`
	Error      string   `json:"error,omitempty"`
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
	seen := make(map[string]struct{})
	for _, a := range g.Actions {
		if a.Target.Schema != "" {
			seen[a.Target.Schema] = struct{}{}
		}
	}
	schemas := make([]string, 0, len(seen))
	for s := range seen {
		schemas = append(schemas, s)
	}
	slices.Sort(schemas)
	out := graphResponse{View: d.View, Nodes: make([]graphNode, len(d.Nodes)), Edges: nonNil(d.Edges), Schemas: schemas, Cols: d.Cols, Rows: d.Rows, Assertions: d.Assertions}
	for i, n := range d.Nodes {
		a := g.Actions[n.ID]
		out.Nodes[i] = graphNode{actionRef: p.refOf(a), Col: n.Col, Row: n.Row, Schema: a.Target.Schema, Tags: a.Tags, Assertion: frontend.IsAssertion(a), MoreUp: n.MoreUp, MoreDown: n.MoreDown}
	}
	writeJSON(w, out)
}

// graphTag is a tag the page's tag picker lists, with how many actions
// have it.
type graphTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// graphIndex answers GET /api/graph/index: every tag, for the page's tag
// picker. Its search is the palette's (POST /api/find).
func (p *projectState) graphIndex(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Tags []graphTag `json:"tags"`
	}{Tags: []graphTag{}}
	g := p.graph()
	if g == nil {
		writeJSON(w, out)
		return
	}
	count := map[string]int{}
	for _, a := range g.Actions {
		for _, t := range a.Tags {
			count[t]++
		}
	}
	for t, n := range count {
		out.Tags = append(out.Tags, graphTag{Name: t, Count: n})
	}
	slices.SortFunc(out.Tags, func(x, y graphTag) int { return cmp.Compare(x.Name, y.Name) })
	writeJSON(w, out)
}

// graphColumns answers GET /api/graph/columns?id: the action's columns as
// pane 2's columns tab shows them, from its dry run (started here when
// none is kept) with its config's descriptions. While the dry run runs
// they are Pending; a "detail" event says when it is done.
func (p *projectState) graphColumns(w http.ResponseWriter, r *http.Request) {
	p.checkCreds()
	p.mu.Lock()
	g := p.st.Graph
	var a *project.Action
	if g != nil {
		a = g.Actions[project.ActionID(r.URL.Query().Get("id"))]
	}
	if a == nil || a.Kind == project.KindUnknown {
		p.mu.Unlock()
		writeJSON(w, columnsView{Fields: []warehouse.Column{}, Reason: "no such action in this compile"})
		return
	}
	// As the panes do: defer to prod first says where it reads from.
	ready, starts := p.deferStartsLocked([]*project.Action{a})
	da := p.deferredLocked(a)
	starts = append(starts, p.startLookupsLocked(g, []*project.Action{da}, ready)...)
	v := p.columnsLocked(g, da, true)
	if !ready {
		v.Pending = true
	}
	p.mu.Unlock()
	for _, start := range starts {
		go start()
	}
	writeJSON(w, v)
}
