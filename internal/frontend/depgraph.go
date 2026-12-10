package frontend

import (
	"cmp"
	"slices"

	"github.com/ashish10alex/xf/internal/project"
)

// xf web's dependency graph page (ADR 0047) draws a project's actions and
// what reads what, as the Dataform Tools extension's dependency graph does.
// Which actions a view shows and where each one sits are worked out here;
// the page only draws them.

// Graph view kinds: the whole project, an action with what it reads and
// what reads it, an action with everything upstream or downstream of it,
// or the actions with a tag and what they read.
const (
	GraphFull  = "full"
	GraphTable = "table"
	GraphUp    = "up"
	GraphDown  = "down"
	GraphTag   = "tag"
)

// GraphBase is what a view starts from.
type GraphBase struct {
	Kind string           `json:"kind"`
	Root project.ActionID `json:"root,omitempty"`
	Tag  string           `json:"tag,omitempty"`
}

// GraphView is a base, the actions clicked on top of it in click order
// (each adds what it reads and what reads it), and whether assertions
// show. Hidden, a path through assertions is drawn as one dashed edge.
type GraphView struct {
	Base       GraphBase          `json:"base"`
	Clicked    []project.ActionID `json:"clicked"`
	Assertions bool               `json:"assertions"`
}

// DepNode is an action the view shows, at its place: Col counts from the
// left, the actions read before those that read them; Row is its height
// in rows, fractional where an action sits between others.
type DepNode struct {
	ID  project.ActionID `json:"id"`
	Col int              `json:"col"`
	Row float64          `json:"row"`
	// MoreUp and MoreDown count its edges the view leaves out: what it
	// reads, and what reads it. Clicking it in the view adds them.
	MoreUp   int `json:"moreUp,omitempty"`
	MoreDown int `json:"moreDown,omitempty"`
}

// DepEdge says Down reads Up. Via names the hidden assertions a dashed
// edge stands for. Bends are the edge's places in the columns between
// Up's and Down's: an edge across columns goes round the actions there.
type DepEdge struct {
	Up    project.ActionID `json:"up"`
	Down  project.ActionID `json:"down"`
	Via   []string         `json:"via,omitempty"`
	Bends []DepBend        `json:"bends,omitempty"`
}

// DepBend is an edge's place in a column it crosses.
type DepBend struct {
	Col int     `json:"col"`
	Row float64 `json:"row"`
}

// DepGraph is a view laid out. View is the view shown, which may differ
// from the one asked for: with assertions hidden, a view rooted on one
// moves to what it checks (else to the whole project), and clicks on them
// are dropped; a root no longer in the project gives the whole project.
type DepGraph struct {
	View  GraphView `json:"view"`
	Nodes []DepNode `json:"nodes"`
	Edges []DepEdge `json:"edges"`
	// Cols and Rows are the graph's size, in columns and rows.
	Cols int     `json:"cols"`
	Rows float64 `json:"rows"`
	// Assertions counts the project's assertions, shown or not.
	Assertions int `json:"assertions"`
}

// IsAssertion reports whether the graph treats a as an assertion: a
// Dataform assertion or a dbt test.
func IsAssertion(a *project.Action) bool {
	return a.Kind == project.KindAssertion || a.Kind == project.KindTest
}

// depEdge is an edge of the graph before layout.
type depEdge struct {
	up, down project.ActionID
	via      []string
}

// BuildDepGraph lays out view of g.
func BuildDepGraph(g *project.Graph, view GraphView) DepGraph {
	ids := make([]project.ActionID, 0, len(g.Actions))
	for id := range g.Actions {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y project.ActionID) int { return compareTargets(g.Actions[x], g.Actions[y]) })
	var edges []depEdge
	asserts := 0
	for _, id := range ids {
		if IsAssertion(g.Actions[id]) {
			asserts++
		}
		for _, d := range g.Dependencies(id) {
			edges = append(edges, depEdge{up: d.ID, down: id})
		}
	}
	if !view.Assertions {
		view = adjustForHidden(g, view, edges)
		ids, edges = hideAssertions(g, ids, edges)
	}
	if view.Base.Kind != GraphTag && view.Base.Kind != GraphFull && g.Actions[view.Base.Root] == nil {
		view.Base = GraphBase{Kind: GraphFull}
	}
	if view.Base.Kind == "" {
		view.Base.Kind = GraphFull
	}
	view.Clicked = slices.DeleteFunc(slices.Clone(view.Clicked), func(id project.ActionID) bool { return g.Actions[id] == nil })
	all := edges
	ids, edges = viewOf(g, view, ids, edges)
	out := layoutGraph(ids, edges)
	countHidden(out.Nodes, all, edges)
	out.View = view
	out.Assertions = asserts
	if view.Clicked == nil {
		out.View.Clicked = []project.ActionID{}
	}
	return out
}

// countHidden sets each node's MoreUp and MoreDown: the edges of all
// touching it that the view's edges leave out.
func countHidden(nodes []DepNode, all, shown []depEdge) {
	key := func(e depEdge) [2]project.ActionID { return [2]project.ActionID{e.up, e.down} }
	drawn := make(map[[2]project.ActionID]bool, len(shown))
	for _, e := range shown {
		drawn[key(e)] = true
	}
	up, down := map[project.ActionID]int{}, map[project.ActionID]int{}
	for _, e := range all {
		if e.up == e.down || drawn[key(e)] {
			continue
		}
		down[e.up]++
		up[e.down]++
	}
	for i := range nodes {
		nodes[i].MoreUp, nodes[i].MoreDown = up[nodes[i].ID], down[nodes[i].ID]
	}
}

func compareTargets(a, b *project.Action) int {
	return cmp.Or(
		cmp.Compare(a.Target.Schema, b.Target.Schema),
		cmp.Compare(a.Target.Name, b.Target.Name),
		cmp.Compare(a.Target.Database, b.Target.Database),
	)
}

// adjacency maps each action to the ones an edge goes to from it:
// downstream to its readers, else upstream to what it reads.
func adjacency(edges []depEdge, downstream bool) map[project.ActionID][]project.ActionID {
	m := map[project.ActionID][]project.ActionID{}
	for _, e := range edges {
		if downstream {
			m[e.up] = append(m[e.up], e.down)
		} else {
			m[e.down] = append(m[e.down], e.up)
		}
	}
	return m
}

// nearestShown are the actions nearest start that aren't hidden, walking
// only through hidden ones, in the order they are found.
func nearestShown(start project.ActionID, adj map[project.ActionID][]project.ActionID, hidden map[project.ActionID]bool) []project.ActionID {
	var found []project.ActionID
	seen := map[project.ActionID]bool{start: true}
	stack := []project.ActionID{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, next := range adj[cur] {
			if seen[next] {
				continue
			}
			seen[next] = true
			if hidden[next] {
				stack = append(stack, next)
			} else {
				found = append(found, next)
			}
		}
	}
	return found
}

func assertionIDs(g *project.Graph) map[project.ActionID]bool {
	hidden := map[project.ActionID]bool{}
	for id, a := range g.Actions {
		if IsAssertion(a) {
			hidden[id] = true
		}
	}
	return hidden
}

// hideAssertions drops the assertions and their edges, and joins what each
// one read to what read it with a dashed edge, unless an edge joins them.
func hideAssertions(g *project.Graph, ids []project.ActionID, edges []depEdge) ([]project.ActionID, []depEdge) {
	hidden := assertionIDs(g)
	if len(hidden) == 0 {
		return ids, edges
	}
	shown := slices.DeleteFunc(slices.Clone(ids), func(id project.ActionID) bool { return hidden[id] })
	var kept []depEdge
	has := map[[2]project.ActionID]bool{}
	for _, e := range edges {
		if !hidden[e.up] && !hidden[e.down] {
			kept = append(kept, e)
			has[[2]project.ActionID{e.up, e.down}] = true
		}
	}
	up, down := adjacency(edges, false), adjacency(edges, true)
	bridges := map[[2]project.ActionID]int{}
	for _, id := range ids {
		if !hidden[id] {
			continue
		}
		name := g.Actions[id].Target.Name
		for _, u := range nearestShown(id, up, hidden) {
			for _, d := range nearestShown(id, down, hidden) {
				k := [2]project.ActionID{u, d}
				if u == d || has[k] {
					continue
				}
				if i, ok := bridges[k]; ok {
					if !slices.Contains(kept[i].via, name) {
						kept[i].via = append(kept[i].via, name)
					}
					continue
				}
				bridges[k] = len(kept)
				kept = append(kept, depEdge{up: u, down: d, via: []string{name}})
			}
		}
	}
	return shown, kept
}

// adjustForHidden keeps a view meaningful with assertions hidden: clicked
// assertions are dropped, and a view rooted on one moves to what it
// checks when that is one action, else to the whole project.
func adjustForHidden(g *project.Graph, v GraphView, edges []depEdge) GraphView {
	hidden := assertionIDs(g)
	v.Clicked = slices.DeleteFunc(slices.Clone(v.Clicked), func(id project.ActionID) bool { return hidden[id] })
	if v.Base.Kind == GraphFull || v.Base.Kind == GraphTag || !hidden[v.Base.Root] {
		return v
	}
	if parents := nearestShown(v.Base.Root, adjacency(edges, false), hidden); len(parents) == 1 {
		v.Base.Root = parents[0]
	} else {
		v.Base = GraphBase{Kind: GraphFull}
	}
	return v
}

// viewOf is the actions and edges view shows, in ids' order.
func viewOf(g *project.Graph, v GraphView, ids []project.ActionID, edges []depEdge) ([]project.ActionID, []depEdge) {
	if v.Base.Kind == GraphFull {
		return ids, edges
	}
	nodes := map[project.ActionID]bool{}
	keep := make([]bool, len(edges))
	near := func(id project.ActionID) {
		nodes[id] = true
		for i, e := range edges {
			if e.up == id || e.down == id {
				keep[i], nodes[e.up], nodes[e.down] = true, true, true
			}
		}
	}
	walk := func(root project.ActionID, downstream bool) {
		out := map[project.ActionID][]int{}
		for i, e := range edges {
			from := e.down
			if downstream {
				from = e.up
			}
			out[from] = append(out[from], i)
		}
		stack := []project.ActionID{root}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if nodes[cur] {
				continue
			}
			nodes[cur] = true
			for _, i := range out[cur] {
				keep[i] = true
				next := edges[i].up
				if downstream {
					next = edges[i].down
				}
				stack = append(stack, next)
			}
		}
	}
	switch v.Base.Kind {
	case GraphTable:
		near(v.Base.Root)
	case GraphUp:
		walk(v.Base.Root, false)
	case GraphDown:
		walk(v.Base.Root, true)
	case GraphTag:
		// An action with the tag comes with what it reads, as the
		// extension's edges carry their reader's tags.
		tagged := func(id project.ActionID) bool {
			a := g.Actions[id]
			return a != nil && slices.Contains(a.Tags, v.Base.Tag)
		}
		for i, e := range edges {
			if tagged(e.down) {
				keep[i], nodes[e.up], nodes[e.down] = true, true, true
			}
		}
		for _, id := range ids {
			if tagged(id) {
				nodes[id] = true
			}
		}
	}
	for _, id := range v.Clicked {
		near(id)
	}
	var outIDs []project.ActionID
	for _, id := range ids {
		if nodes[id] {
			outIDs = append(outIDs, id)
		}
	}
	var outEdges []depEdge
	for i, e := range edges {
		if keep[i] {
			outEdges = append(outEdges, e)
		}
	}
	return outIDs, outEdges
}
