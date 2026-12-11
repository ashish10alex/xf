package web

import (
	"context"
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// The page gets a view laid out, each action as a list row shows it, and
// an index of the tags for its tag picker.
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
	if !slices.Equal(v.Schemas, []string{"mart", "raw"}) {
		t.Errorf("schemas = %v, want [mart raw]", v.Schemas)
	}

	// A view showing only one dataset still receives every dataset of the
	// project so colours stay the same across views.
	var one graphResponse
	postJSON(t, c, ts.URL+"/api/graph", frontend.GraphView{Base: frontend.GraphBase{Kind: frontend.GraphTable, Root: "p.mart.customers"}}, &one)
	if !slices.Equal(one.Schemas, []string{"mart", "raw"}) {
		t.Errorf("single-dataset view schemas = %v, want [mart raw]", one.Schemas)
	}

	var idx struct {
		Tags []graphTag `json:"tags"`
	}
	getJSON(t, c, ts.URL+"/api/graph/index", &idx)
	if idx.Tags == nil {
		t.Errorf("index = %+v", idx)
	}
}

// The columns side panel gets an action's columns as pane 2 shows them:
// pending while its dry run runs, which the request starts, then the dry
// run's schema.
func TestGraphColumns(t *testing.T) {
	release := make(chan struct{})
	dry := func(ctx context.Context, project, location, sql string) (*warehouse.Check, error) {
		<-release
		return &warehouse.Check{Schema: []warehouse.Column{{Name: "id", Type: "INT64"}, {Name: "amount", Type: "NUMERIC"}}}, nil
	}
	_, ts, c := newTest(t, frontend.Deps{Engine: newFakeEngine(testGraph()), DryRun: dry})
	var v columnsView
	getJSON(t, c, ts.URL+"/api/graph/columns?id=p.mart.orders", &v)
	if !v.Pending || len(v.Fields) != 0 {
		t.Fatalf("before the dry run: %+v", v)
	}
	close(release)
	waitFor(t, func() bool {
		v = columnsView{} // omitempty leaves a field out, and the last one in
		getJSON(t, c, ts.URL+"/api/graph/columns?id=p.mart.orders", &v)
		return !v.Pending
	})
	if len(v.Fields) != 2 || v.Fields[1].Name != "id" || v.Fields[1].Type != "INT64" || v.Reason != "" {
		t.Errorf("columns = %+v", v)
	}
	v = columnsView{}
	getJSON(t, c, ts.URL+"/api/graph/columns?id=p.mart.none", &v)
	if v.Reason == "" || v.Pending {
		t.Errorf("an action not in the compile: %+v", v)
	}
}
