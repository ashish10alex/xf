package frontend

import (
	"cmp"
	"slices"

	"github.com/ashish10alex/xf/internal/project"
)

// The dependency graph's layout is a layered one, as dagre's is: each
// action gets a column, after everything it reads and as near what reads
// it as that allows; an edge across several columns gets a bend in each
// column between, so it goes round the actions there; each column is
// ordered so edges cross less, and each action moved level with what it
// joins without overlapping another.

// Gaps between neighbours in a column, in rows: an action's box is about
// three quarters of a row high, so an edge passing beside one keeps clear.
const (
	gapNodes = 1.0
	gapBend  = 0.5
	gapBends = 0.25
	// orderSweeps and placeRounds bound the work on a large project.
	orderSweeps = 12
	placeRounds = 8
)

// vert is an action, or an edge's bend, in a column.
type vert struct {
	col  int
	bend bool
}

func layoutGraph(ids []project.ActionID, edges []depEdge) DepGraph {
	n := len(ids)
	at := make(map[project.ActionID]int, n)
	for i, id := range ids {
		at[id] = i
	}
	succ, pred := make([][]int, n), make([][]int, n)
	for _, e := range edges {
		u, d := at[e.up], at[e.down]
		if u != d {
			succ[u] = append(succ[u], d)
			pred[d] = append(pred[d], u)
		}
	}
	col := columns(n, succ, pred)

	// Each edge across columns gets a bend in each column between.
	verts := make([]vert, n, n+len(edges))
	for i := range n {
		verts[i] = vert{col: col[i]}
	}
	var up, down [][]int
	grow := func() {
		for len(up) < len(verts) {
			up, down = append(up, nil), append(down, nil)
		}
	}
	grow()
	join := func(a, b int) {
		down[a] = append(down[a], b)
		up[b] = append(up[b], a)
	}
	chains := make([][]int, len(edges))
	for i, e := range edges {
		u, d := at[e.up], at[e.down]
		if u == d || col[d] <= col[u] {
			continue // a cycle's edge: drawn straight, left out of the layout
		}
		prev := u
		for c := col[u] + 1; c < col[d]; c++ {
			verts = append(verts, vert{col: c, bend: true})
			grow()
			b := len(verts) - 1
			chains[i] = append(chains[i], b)
			join(prev, b)
			prev = b
		}
		join(prev, d)
	}

	cols := 0
	for _, c := range col {
		cols = max(cols, c+1)
	}
	layers := make([][]int, cols)
	for v, x := range verts {
		layers[x.col] = append(layers[x.col], v)
	}
	order(layers, up, down)
	row := place(layers, verts, up, down)

	out := DepGraph{Nodes: make([]DepNode, n), Edges: make([]DepEdge, 0, len(edges)), Cols: cols}
	for i, id := range ids {
		out.Nodes[i] = DepNode{ID: id, Col: col[i], Row: row[i]}
	}
	for i, e := range edges {
		de := DepEdge{Up: e.up, Down: e.down, Via: e.via}
		for _, b := range chains[i] {
			de.Bends = append(de.Bends, DepBend{Col: verts[b].col, Row: row[b]})
		}
		out.Edges = append(out.Edges, de)
	}
	for _, r := range row {
		out.Rows = max(out.Rows, r+1)
	}
	return out
}

// columns puts each action one column right of the furthest it reads,
// then moves each right to just before the nearest that reads it. Edges
// against the order (a cycle's, which neither tool allows) are left out.
func columns(n int, succ, pred [][]int) []int {
	indeg := make([]int, n)
	for v := range n {
		indeg[v] = len(pred[v])
	}
	topo := make([]int, 0, n)
	for v := range n {
		if indeg[v] == 0 {
			topo = append(topo, v)
		}
	}
	placed := make([]bool, n)
	for _, v := range topo {
		placed[v] = true
	}
	for i := 0; len(topo) < n; i++ {
		if i == len(topo) {
			// A cycle: start again from the first action not placed.
			for v := range n {
				if !placed[v] {
					topo, placed[v] = append(topo, v), true
					break
				}
			}
		}
		for _, w := range succ[topo[i]] {
			if indeg[w]--; indeg[w] == 0 && !placed[w] {
				topo, placed[w] = append(topo, w), true
			}
		}
	}
	pos := make([]int, n)
	for i, v := range topo {
		pos[v] = i
	}
	col := make([]int, n)
	for _, v := range topo {
		for _, u := range pred[v] {
			if pos[u] < pos[v] {
				col[v] = max(col[v], col[u]+1)
			}
		}
	}
	for i := n - 1; i >= 0; i-- {
		v := topo[i]
		best := -1
		for _, w := range succ[v] {
			if pos[w] > pos[v] && (best < 0 || col[w]-1 < best) {
				best = col[w] - 1
			}
		}
		if best > col[v] {
			col[v] = best
		}
	}
	return col
}

// order sorts each column by the mean place of its neighbours, sweeping
// right then left, and keeps the order with the fewest crossings.
func order(layers [][]int, up, down [][]int) {
	at := make([]int, len(up))
	set := func() {
		for _, l := range layers {
			for i, v := range l {
				at[v] = i
			}
		}
	}
	set()
	sweep := func(l []int, nb [][]int) {
		key := make(map[int]float64, len(l))
		for _, v := range l {
			if len(nb[v]) == 0 {
				key[v] = float64(at[v])
				continue
			}
			s := 0
			for _, w := range nb[v] {
				s += at[w]
			}
			key[v] = float64(s) / float64(len(nb[v]))
		}
		slices.SortStableFunc(l, func(a, b int) int { return cmp.Or(cmp.Compare(key[a], key[b]), cmp.Compare(at[a], at[b])) })
		for i, v := range l {
			at[v] = i
		}
	}
	best := crossings(layers, down, at)
	keep := func() [][]int {
		out := make([][]int, len(layers))
		for i, l := range layers {
			out[i] = slices.Clone(l)
		}
		return out
	}
	bestLayers := keep()
	for s := 0; s < orderSweeps && best > 0; s++ {
		if s%2 == 0 {
			for c := 1; c < len(layers); c++ {
				sweep(layers[c], up)
			}
		} else {
			for c := len(layers) - 2; c >= 0; c-- {
				sweep(layers[c], down)
			}
		}
		if x := crossings(layers, down, at); x < best {
			best, bestLayers = x, keep()
		}
	}
	copy(layers, bestLayers)
	set()
}

// crossings counts the edges that cross between neighbouring columns: the
// inversions of the lower ends, the edges sorted by their upper ends.
func crossings(layers [][]int, down [][]int, at []int) int {
	total := 0
	for c := 0; c+1 < len(layers); c++ {
		var ends [][2]int
		for _, v := range layers[c] {
			for _, w := range down[v] {
				ends = append(ends, [2]int{at[v], at[w]})
			}
		}
		slices.SortFunc(ends, func(a, b [2]int) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
		tree := make([]int, len(layers[c+1])+1) // a Fenwick tree of lower ends seen
		for i, e := range ends {
			seen := 0
			for j := e[1] + 1; j > 0; j -= j & -j {
				seen += tree[j]
			}
			total += i - seen // those seen with a lower end further down
			for j := e[1] + 1; j < len(tree); j += j & -j {
				tree[j]++
			}
		}
	}
	return total
}

// place gives each vert its row: level with the mean of its neighbours,
// one side then the other, spread so none overlap, keeping the order.
func place(layers [][]int, verts []vert, up, down [][]int) []float64 {
	row := make([]float64, len(verts))
	gap := func(a, b int) float64 {
		switch {
		case verts[a].bend && verts[b].bend:
			return gapBends
		case verts[a].bend || verts[b].bend:
			return gapBend
		}
		return gapNodes
	}
	for _, l := range layers {
		for i := 1; i < len(l); i++ {
			row[l[i]] = row[l[i-1]] + gap(l[i-1], l[i])
		}
	}
	// A column of one action, or a few, would sit at the top: centre each
	// on the tallest first, so the rounds start from a balanced picture.
	tall := 0.0
	for _, l := range layers {
		if len(l) > 0 {
			tall = max(tall, row[l[len(l)-1]])
		}
	}
	for _, l := range layers {
		if len(l) > 0 {
			off := (tall - row[l[len(l)-1]]) / 2
			for _, v := range l {
				row[v] += off
			}
		}
	}
	want := func(v int, nb [][]int) float64 {
		if len(nb[v]) == 0 {
			return row[v]
		}
		s := 0.0
		for _, w := range nb[v] {
			s += row[w]
		}
		return s / float64(len(nb[v]))
	}
	pack := func(l []int, nb [][]int) {
		if len(l) == 0 {
			return
		}
		d := make([]float64, len(l))
		for i, v := range l {
			d[i] = want(v, nb)
		}
		// Pushed down from the top and up from the bottom, then halfway:
		// both keep each gap, so their mean does too.
		f, b := make([]float64, len(l)), make([]float64, len(l))
		f[0] = d[0]
		for i := 1; i < len(l); i++ {
			f[i] = max(d[i], f[i-1]+gap(l[i-1], l[i]))
		}
		b[len(l)-1] = d[len(l)-1]
		for i := len(l) - 2; i >= 0; i-- {
			b[i] = min(d[i], b[i+1]-gap(l[i], l[i+1]))
		}
		for i, v := range l {
			row[v] = (f[i] + b[i]) / 2
		}
	}
	for r := range placeRounds {
		if r%2 == 0 {
			for c := 1; c < len(layers); c++ {
				pack(layers[c], up)
			}
		} else {
			for c := len(layers) - 2; c >= 0; c-- {
				pack(layers[c], down)
			}
		}
	}
	lo := 0.0
	for i, r := range row {
		if i == 0 || r < lo {
			lo = r
		}
	}
	for i := range row {
		row[i] -= lo
	}
	return row
}
