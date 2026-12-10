package frontend

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/project"
)

// depGraphFixture is a small project:
//
//	raw ─► stg ─► orders ─► report
//	 │             ▲  │
//	 └──► chk ─────┘  └──► orders_check (asserts orders)
//	src ─► other            (tagged: "daily" on orders, other)
//	lonely
//
// chk is an assertion orders reads; orders_check asserts orders.
func depGraphFixture() *project.Graph {
	tg := func(name string) project.Target { return project.Target{Database: "p", Schema: "d", Name: name} }
	act := func(kind project.ActionKind, name string, tags []string, deps ...string) *project.Action {
		a := &project.Action{ID: tg(name).ID(), Target: tg(name), Kind: kind, Tags: tags}
		for _, d := range deps {
			a.DependencyTargets = append(a.DependencyTargets, tg(d))
		}
		return a
	}
	return project.NewGraph([]*project.Action{
		act(project.KindDeclaration, "raw", nil),
		act(project.KindView, "stg", nil, "raw"),
		act(project.KindAssertion, "chk", nil, "raw"),
		act(project.KindTable, "orders", []string{"daily"}, "stg", "chk"),
		act(project.KindTable, "report", nil, "orders"),
		act(project.KindAssertion, "orders_check", nil, "orders"),
		act(project.KindDeclaration, "src", nil),
		act(project.KindTable, "other", []string{"daily"}, "src"),
		act(project.KindTable, "lonely", nil),
	})
}

func id(name string) project.ActionID { return project.ActionID("p.d." + name) }

func names(ns []DepNode) []string {
	var out []string
	for _, n := range ns {
		out = append(out, strings.TrimPrefix(string(n.ID), "p.d."))
	}
	slices.Sort(out)
	return out
}

func edgeNames(es []DepEdge) []string {
	var out []string
	for _, e := range es {
		s := strings.TrimPrefix(string(e.Up), "p.d.") + ">" + strings.TrimPrefix(string(e.Down), "p.d.")
		if len(e.Via) > 0 {
			s += " via " + strings.Join(e.Via, ",")
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// Each view shows what the extension's graph shows for it, assertions
// hidden or not.
func TestDepGraphViews(t *testing.T) {
	g := depGraphFixture()
	cases := []struct {
		name  string
		view  GraphView
		nodes []string
		edges []string
	}{
		{"full, assertions hidden: a dashed edge stands for chk",
			GraphView{Base: GraphBase{Kind: GraphFull}},
			[]string{"lonely", "orders", "other", "raw", "report", "src", "stg"},
			[]string{"orders>report", "raw>orders via chk", "raw>stg", "src>other", "stg>orders"}},
		{"full, assertions shown",
			GraphView{Base: GraphBase{Kind: GraphFull}, Assertions: true},
			[]string{"chk", "lonely", "orders", "orders_check", "other", "raw", "report", "src", "stg"},
			[]string{"chk>orders", "orders>orders_check", "orders>report", "raw>chk", "raw>stg", "src>other", "stg>orders"}},
		{"table: what it reads and what reads it",
			GraphView{Base: GraphBase{Kind: GraphTable, Root: id("stg")}},
			[]string{"orders", "raw", "stg"},
			[]string{"raw>stg", "stg>orders"}},
		{"up: everything upstream",
			GraphView{Base: GraphBase{Kind: GraphUp, Root: id("report")}},
			[]string{"orders", "raw", "report", "stg"},
			[]string{"orders>report", "raw>orders via chk", "raw>stg", "stg>orders"}},
		{"down: everything downstream",
			GraphView{Base: GraphBase{Kind: GraphDown, Root: id("stg")}, Assertions: true},
			[]string{"orders", "orders_check", "report", "stg"},
			[]string{"orders>orders_check", "orders>report", "stg>orders"}},
		{"tag: the tagged actions and what they read",
			GraphView{Base: GraphBase{Kind: GraphTag, Tag: "daily"}},
			[]string{"orders", "other", "raw", "src", "stg"},
			[]string{"raw>orders via chk", "src>other", "stg>orders"}},
		{"a click adds what the action reads and what reads it",
			GraphView{Base: GraphBase{Kind: GraphTable, Root: id("report")}, Clicked: []project.ActionID{id("orders")}},
			[]string{"orders", "raw", "report", "stg"},
			[]string{"orders>report", "raw>orders via chk", "stg>orders"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := BuildDepGraph(g, c.view)
			if n := names(got.Nodes); !slices.Equal(n, c.nodes) {
				t.Errorf("nodes = %v, want %v", n, c.nodes)
			}
			if e := edgeNames(got.Edges); !slices.Equal(e, c.edges) {
				t.Errorf("edges = %v, want %v", e, c.edges)
			}
			if got.Assertions != 2 {
				t.Errorf("assertions = %d, want 2", got.Assertions)
			}
		})
	}
}

// With assertions hidden, a view on one moves to what it checks, or to
// the whole project when it checks more than one; clicks on one are
// dropped; a root no longer in the project gives the whole project.
func TestDepGraphAdjustsView(t *testing.T) {
	g := depGraphFixture()
	got := BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphTable, Root: id("orders_check")}, Clicked: []project.ActionID{id("chk"), id("stg")}})
	if got.View.Base.Root != id("orders") || !slices.Equal(got.View.Clicked, []project.ActionID{id("stg")}) {
		t.Errorf("view = %+v, want rooted on orders with stg clicked", got.View)
	}
	got = BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphUp, Root: id("gone")}})
	if got.View.Base.Kind != GraphFull {
		t.Errorf("a root not in the project: view = %+v, want the whole project", got.View)
	}
	shown := BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphTable, Root: id("chk")}, Assertions: true})
	if shown.View.Base.Root != id("chk") || !slices.Equal(names(shown.Nodes), []string{"chk", "orders", "raw"}) {
		t.Errorf("assertions shown: view = %+v, nodes %v", shown.View, names(shown.Nodes))
	}
	if got.View.Clicked == nil {
		t.Error("clicked is nil: the page reads a list")
	}
}

// Each action sits right of everything it reads; an edge across columns
// bends once in each column between; no two in a column overlap.
func TestDepGraphLayout(t *testing.T) {
	g := depGraphFixture()
	got := BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphFull}, Assertions: true})
	at := map[project.ActionID]DepNode{}
	for _, n := range got.Nodes {
		at[n.ID] = n
	}
	for _, e := range got.Edges {
		u, d := at[e.Up], at[e.Down]
		if d.Col <= u.Col {
			t.Errorf("%s (col %d) reads %s (col %d): want it to the right", e.Down, d.Col, e.Up, u.Col)
		}
		if len(e.Bends) != d.Col-u.Col-1 {
			t.Errorf("%s>%s spans %d columns with %d bends", e.Up, e.Down, d.Col-u.Col, len(e.Bends))
		}
	}
	// stg and chk read raw and are read by orders: raw goes just left of
	// them, and src just left of other, not in the first column.
	if at[id("raw")].Col != 0 || at[id("orders")].Col != 2 || at[id("report")].Col != 3 {
		t.Errorf("columns raw %d orders %d report %d, want 0 2 3", at[id("raw")].Col, at[id("orders")].Col, at[id("report")].Col)
	}
	if at[id("src")].Col != at[id("other")].Col-1 || at[id("other")].Col != 1 {
		t.Errorf("src col %d other col %d", at[id("src")].Col, at[id("other")].Col)
	}
	byCol := map[int][]float64{}
	for _, n := range got.Nodes {
		byCol[n.Col] = append(byCol[n.Col], n.Row)
	}
	for c, rows := range byCol {
		slices.Sort(rows)
		for i := 1; i < len(rows); i++ {
			if rows[i]-rows[i-1] < gapNodes-1e-9 {
				t.Errorf("column %d: rows %v overlap", c, rows)
			}
		}
	}
	if got.Cols != 4 {
		t.Errorf("cols = %d, want 4", got.Cols)
	}
}

// Crossing edges are uncrossed: two chains whose ends start crossed come
// out side by side.
func TestDepGraphUncrosses(t *testing.T) {
	tg := func(name string) project.Target { return project.Target{Database: "p", Schema: "d", Name: name} }
	act := func(name string, deps ...string) *project.Action {
		a := &project.Action{ID: tg(name).ID(), Target: tg(name), Kind: project.KindTable}
		for _, d := range deps {
			a.DependencyTargets = append(a.DependencyTargets, tg(d))
		}
		return a
	}
	// Two chains, a0→b1→a2 and b0→a1→b2: sorted by name, each column
	// starts a then b, so the first order crosses them twice.
	g := project.NewGraph([]*project.Action{act("a0"), act("b0"), act("a1", "b0"), act("b1", "a0"), act("a2", "b1"), act("b2", "a1")})
	got := BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphFull}})
	row := map[string]float64{}
	for _, n := range got.Nodes {
		row[strings.TrimPrefix(string(n.ID), "p.d.")] = n.Row
	}
	// Each chain stays on its own side: a0's chain above b0's, or below.
	above := row["a0"] < row["b0"]
	if (row["b1"] < row["a1"]) != above || (row["a2"] < row["b2"]) != above {
		t.Errorf("rows %v: the chains cross", row)
	}
}

// A large project, 3,000 actions fifteen levels deep, lays out quickly.
func TestDepGraphLarge(t *testing.T) {
	tg := func(i int) project.Target {
		return project.Target{Database: "p", Schema: "d", Name: fmt.Sprintf("m%04d", i)}
	}
	var acts []*project.Action
	for i := range 3000 {
		a := &project.Action{ID: tg(i).ID(), Target: tg(i), Kind: project.KindTable}
		// Level i/200 reads three actions of the levels before it.
		if lvl := i / 200; lvl > 0 {
			for k := 1; k <= 3; k++ {
				j := (i*7919 + k*104729) % (lvl * 200)
				a.DependencyTargets = append(a.DependencyTargets, tg(j))
			}
		}
		acts = append(acts, a)
	}
	start := time.Now()
	got := BuildDepGraph(project.NewGraph(acts), GraphView{Base: GraphBase{Kind: GraphFull}})
	if len(got.Nodes) != 3000 {
		t.Fatalf("nodes = %d", len(got.Nodes))
	}
	t.Logf("laid out %d actions, %d edges, %d columns in %v", len(got.Nodes), len(got.Edges), got.Cols, time.Since(start))
}

// Each node counts the edges the view leaves out on each side, which a
// click on it would add; the whole project leaves none out.
func TestDepGraphCountsHidden(t *testing.T) {
	g := depGraphFixture()
	more := func(d DepGraph) map[string][2]int {
		out := map[string][2]int{}
		for _, n := range d.Nodes {
			out[strings.TrimPrefix(string(n.ID), "p.d.")] = [2]int{n.MoreUp, n.MoreDown}
		}
		return out
	}
	got := more(BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphTable, Root: id("stg")}}))
	want := map[string][2]int{"raw": {0, 1}, "stg": {0, 0}, "orders": {1, 1}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("table on stg: more = %v, want %v", got, want)
	}
	for name, m := range more(BuildDepGraph(g, GraphView{Base: GraphBase{Kind: GraphFull}, Assertions: true})) {
		if m != [2]int{} {
			t.Errorf("whole project: %s has %v more", name, m)
		}
	}
}
