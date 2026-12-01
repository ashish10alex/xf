package web

import (
	"testing"

	"github.com/ashish10alex/xf/internal/frontend"
)

// The page gets a view laid out, each action as a list row shows it, and
// an index of the actions and tags for its search and tag picker.
func TestGraphView(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	_, ts, c := newScratchTest(t, frontend.Deps{}, bq)

	var v graphResponse
	postJSON(t, c, ts.URL+"/api/graph", frontend.GraphView{Base: frontend.GraphBase{Kind: frontend.GraphTable, Root: "p.mart.orders"}}, &v)
	if v.Error != "" || len(v.Nodes) != 2 || len(v.Edges) != 1 {
		t.Fatalf("view = %+v", v)
	}
	at := map[string]graphNode{}
	for _, n := range v.Nodes {
		at[string(n.ID)] = n
	}
	orders, raw := at["p.mart.orders"], at["p.raw.orders"]
	if orders.Col != raw.Col+1 || orders.Schema != "mart" || orders.Label != "mart.orders" {
		t.Errorf("nodes = %+v", v.Nodes)
	}
	if e := v.Edges[0]; e.Up != "p.raw.orders" || e.Down != "p.mart.orders" {
		t.Errorf("edge = %+v", e)
	}
	if v.View.Base.Root != "p.mart.orders" || v.View.Clicked == nil {
		t.Errorf("view = %+v", v.View)
	}

	var idx struct {
		Actions []graphIndexAction `json:"actions"`
		Tags    []graphTag         `json:"tags"`
	}
	getJSON(t, c, ts.URL+"/api/graph/index", &idx)
	if len(idx.Actions) < 2 || idx.Tags == nil {
		t.Errorf("index = %+v", idx)
	}
}
