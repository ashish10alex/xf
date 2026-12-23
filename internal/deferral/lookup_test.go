package deferral

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// fakeBQ is BigQuery holding tables by "db.schema" and the views made.
type fakeBQ struct {
	mu       sync.Mutex
	datasets map[string][]warehouse.LabelledTable
	prod     map[string]error // "db.schema.name" → nil (exists) or an error
	views    map[string]*warehouse.ViewInfo
	graphs   map[string]error // property graphs, as prod
	asked    []string         // the job projects graphs were looked up in
	lists    int
	created  []warehouse.ViewSpec
	updated  []warehouse.ViewSpec
	deleted  []string
}

func (f *fakeBQ) ListTablesLabelled(_ context.Context, db, schema string) ([]warehouse.LabelledTable, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	ts, ok := f.datasets[db+"."+schema]
	if !ok {
		return nil, &warehouse.APIError{Status: http.StatusNotFound, Message: "not found"}
	}
	return ts, nil
}

func (f *fakeBQ) ListRoutines(context.Context, string, string) ([]string, error) { return nil, nil }

func (f *fakeBQ) Exists(_ context.Context, db, schema, name string, _ bool) (bool, error) {
	err, ok := f.prod[db+"."+schema+"."+name]
	if !ok {
		return false, nil
	}
	return err == nil, err
}

func (f *fakeBQ) GraphExists(_ context.Context, job, db, schema, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, job)
	err, ok := f.graphs[db+"."+schema+"."+name]
	return ok && err == nil, err
}

func (f *fakeBQ) View(_ context.Context, db, schema, name string) (*warehouse.ViewInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.views[db+"."+schema+"."+name], nil
}

func (f *fakeBQ) CreateView(_ context.Context, v warehouse.ViewSpec) error {
	f.created = append(f.created, v)
	return nil
}

func (f *fakeBQ) UpdateView(_ context.Context, v warehouse.ViewSpec) error {
	f.updated = append(f.updated, v)
	return nil
}

func (f *fakeBQ) DeleteTable(_ context.Context, db, schema, name string) error {
	f.deleted = append(f.deleted, db+"."+schema+"."+name)
	return nil
}

func lookupsOf(f *fakeBQ) *Lookups {
	return NewLookups(func(context.Context) (BigQuery, error) { return f, nil }, nil)
}

func TestResolve(t *testing.T) {
	dev, prod := fixture()
	f := &fakeBQ{
		datasets: map[string][]warehouse.LabelledTable{"dev-proj.sales_dev": {{ID: "payments", Type: "VIEW"}}},
		prod:     map[string]error{"prod-proj.sales.customers": nil},
		views:    map[string]*warehouse.ViewInfo{"dev-proj.sales_dev.payments": {LastModified: time.UnixMilli(1000)}},
	}
	l := lookupsOf(f)
	changed := func(id project.ActionID) bool { return id == "dev-proj.sales_dev.customers" }
	d, err := Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(prod), l, changed)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entries) != 1 || !d.Entries[0].Read() || !d.Entries[0].Stale || d.Entries[0].Prod.Name != "customers" {
		t.Fatalf("entries %+v", d.Entries)
	}
	if len(d.BuiltInDev) != 1 || d.BuiltInDev[0].Dev.Name != "payments" || d.BuiltInDev[0].LastModified != 1000 {
		t.Fatalf("built in dev %+v", d.BuiltInDev)
	}
	if _, err := Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(prod), l, nil); err != nil || f.lists != 1 {
		t.Errorf("a second Resolve lists nothing again: %d lists, %v", f.lists, err)
	}
	if l.MarkUnreadable([]project.Target{tgt("prod-proj", "sales", "customers")}) {
		d, _ = Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(prod), l, nil)
		if d.Entries[0].Status != Unreadable {
			t.Errorf("a denied prod table is unreadable: %+v", d.Entries)
		}
	} else {
		t.Error("MarkUnreadable says it is new")
	}
}

// A view reads a property graph, which BigQuery lists with neither tables
// nor routines: it is looked up as a graph, in the project of the dry runs.
func TestResolvePropertyGraph(t *testing.T) {
	compile := func(db string) *project.Graph {
		graph := tgt(db, "sales", "g")
		g := project.NewGraph([]*project.Action{
			act(graph, tgt("c", "sales", "g"), project.KindPropertyGraph),
			act(tgt(db, "sales", "v"), tgt("c", "sales", "v"), project.KindView, graph),
		})
		g.DefaultDatabase = "jobs"
		return g
	}
	forbidden := &warehouse.APIError{Status: http.StatusForbidden}
	for _, tt := range []struct {
		name       string
		graphs     map[string]error
		want       Status // "" when built in dev
		wantFailed bool
	}{
		{"built in dev", map[string]error{"dev.sales.g": nil, "prod.sales.g": nil}, "", false},
		{"in prod", map[string]error{"prod.sales.g": nil}, Deferred, false},
		{"in neither", nil, MissingEverywhere, false},
		{"no access to prod", map[string]error{"prod.sales.g": forbidden}, Unreadable, false},
		{"dev can't be looked up", map[string]error{"dev.sales.g": errors.New("no network")}, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeBQ{graphs: tt.graphs}
			l := lookupsOf(f)
			resolve := func() (*Deferral, error) {
				return Resolve(context.Background(), compile("dev"), []project.ActionID{"dev.sales.v"}, NewProdTargets(compile("prod")), l, nil)
			}
			d, err := resolve()
			if (err != nil) != tt.wantFailed {
				t.Fatalf("err %v", err)
			}
			if err != nil {
				return
			}
			if tt.want == "" {
				if len(d.Entries) != 0 || len(d.BuiltInDev) != 1 {
					t.Fatalf("got %+v, want it built in dev", d)
				}
			} else if len(d.Entries) != 1 || d.Entries[0].Status != tt.want || !d.Entries[0].NoProxy() {
				t.Fatalf("got %+v, want %s, with no proxy", d.Entries, tt.want)
			}
			asked := len(f.asked)
			if f.asked[0] != "jobs" || f.lists != 0 {
				t.Errorf("asked in %v with %d listings", f.asked, f.lists)
			}
			if _, err := resolve(); err != nil || len(f.asked) != asked {
				t.Errorf("a second Resolve asks nothing again: %v %v", f.asked, err)
			}
			l.Clear(false)
			if _, err := resolve(); err != nil || len(f.asked) == asked {
				t.Errorf("a run may have built it, so it is asked again after Clear: %v %v", f.asked, err)
			}
		})
	}
}

func TestResolveProxyCountsAsMissingAndForbiddenProd(t *testing.T) {
	dev, prod := fixture()
	f := &fakeBQ{
		datasets: map[string][]warehouse.LabelledTable{"dev-proj.sales_dev": {{ID: "customers", Labels: map[string]string{ProxyLabel: "true"}}}},
		prod:     map[string]error{"prod-proj.sales.payments": &warehouse.APIError{Status: http.StatusForbidden}, "prod-proj.sales.customers": nil},
	}
	l := lookupsOf(f)
	d, err := Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(prod), l, nil)
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]Status{}
	for _, e := range d.Entries {
		statuses[e.Dev.Name] = e.Status
	}
	if statuses["customers"] != Deferred || statuses["payments"] != Unreadable {
		t.Errorf("statuses %v", statuses)
	}
	proxies, err := Proxies(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, l)
	if err != nil || len(proxies) != 1 || proxies[0].Name != "customers" {
		t.Errorf("proxies %v %v", proxies, err)
	}
}

// A run reads prod through what it reads live in dev: views and property
// graphs, but not the tables built from them.
func TestProxiesUnderViewsAndGraphs(t *testing.T) {
	dt := func(name string) project.Target { return tgt("p", "dev", name) }
	raw := tgt("p", "dev_raw", "raw")
	a := func(name string, kind project.ActionKind, deps ...project.Target) *project.Action {
		return act(dt(name), dt(name), kind, deps...)
	}
	g := project.NewGraph([]*project.Action{
		act(raw, raw, project.KindTable),
		a("view", project.KindView, raw), a("graph", project.KindPropertyGraph, dt("view")),
		a("table", project.KindTable, raw), a("unbuilt", project.KindView, raw),
		a("by_view", project.KindTable, dt("view")), a("by_graph", project.KindView, dt("graph")),
		a("by_table", project.KindView, dt("table")), a("by_unbuilt", project.KindView, dt("unbuilt")),
	})
	f := &fakeBQ{datasets: map[string][]warehouse.LabelledTable{
		"p.dev":     {{ID: "view"}, {ID: "table"}},
		"p.dev_raw": {{ID: "raw", Labels: map[string]string{ProxyLabel: "true"}}},
	}}
	for _, tt := range []struct {
		selected []project.ActionID
		want     bool
	}{
		{[]project.ActionID{"p.dev.by_view"}, true},
		{[]project.ActionID{"p.dev.by_graph"}, true},
		{[]project.ActionID{"p.dev.by_table"}, false},
		{[]project.ActionID{"p.dev.by_unbuilt"}, false},
		{[]project.ActionID{"p.dev.by_view", "p.dev.view", "p.dev_raw.raw"}, false}, // builds them all
	} {
		got, err := Proxies(context.Background(), g, tt.selected, lookupsOf(f))
		if err != nil || (len(got) == 1 && got[0] == raw) != tt.want || len(got) > 1 {
			t.Errorf("%v: %v %v, want raw's %v", tt.selected, got, err, tt.want)
		}
	}
}

func TestBuiltInDev(t *testing.T) {
	f := &fakeBQ{
		datasets: map[string][]warehouse.LabelledTable{"dev-proj.sales_dev": {
			{ID: "agg"}, {ID: "proxied", Labels: map[string]string{ProxyLabel: "true"}},
		}},
		views: map[string]*warehouse.ViewInfo{"dev-proj.sales_dev.agg": {LastModified: time.UnixMilli(2000)}},
	}
	l := lookupsOf(f)
	ctx := context.Background()
	if ok, ms, err := l.BuiltInDev(ctx, tgt("dev-proj", "sales_dev", "agg")); !ok || ms != 2000 || err != nil {
		t.Errorf("a built table: %v %d %v", ok, ms, err)
	}
	for _, name := range []string{"proxied", "never_built"} {
		if ok, _, err := l.BuiltInDev(ctx, tgt("dev-proj", "sales_dev", name)); ok || err != nil {
			t.Errorf("%s isn't built in dev: %v %v", name, ok, err)
		}
	}
	if ok, _, err := l.BuiltInDev(ctx, tgt("dev-proj", "no_dataset", "agg")); ok || err != nil {
		t.Errorf("a dataset not made yet has nothing built: %v %v", ok, err)
	}
}

func TestResolveSameAsDev(t *testing.T) {
	dev, _ := fixture()
	_, err := Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(dev), lookupsOf(&fakeBQ{}), nil)
	if !errors.Is(err, ErrSameAsDev) {
		t.Errorf("err %v", err)
	}
}

func TestResolveListingFails(t *testing.T) {
	dev, prod := fixture()
	l := NewLookups(func(context.Context) (BigQuery, error) { return nil, errors.New("no credentials") }, nil)
	if _, err := Resolve(context.Background(), dev, []project.ActionID{"dev-proj.sales_dev.orders"}, NewProdTargets(prod), l, nil); err == nil {
		t.Error("a dataset that can't be listed fails the Deferral rather than guess")
	}
}

func TestEnsureProxies(t *testing.T) {
	p1, p2, p3 := tgt("p", "s", "a"), tgt("p", "s", "b"), tgt("p", "s", "c")
	f := &fakeBQ{views: map[string]*warehouse.ViewInfo{
		"d.s.b": {Labels: map[string]string{ProxyLabel: "true"}, Query: ProxyQuery(p2)},
		"d.s.c": {Labels: map[string]string{ProxyLabel: "true"}, Query: "SELECT * FROM `p.s.old`"},
	}}
	entries := []Entry{
		{Dev: tgt("d", "s", "a"), Prod: &p1, Status: Deferred},
		{Dev: tgt("d", "s", "b"), Prod: &p2, Status: Deferred},
		{Dev: tgt("d", "s", "c"), Prod: &p3, Status: Deferred},
		{Dev: tgt("d", "s", "fn"), Prod: &p3, Status: Deferred, Routine: true},
		{Dev: tgt("d", "s", "graph"), Prod: &p3, Status: Deferred, Graph: true},
		{Dev: tgt("d", "s", "gone"), Status: MissingEverywhere},
	}
	r, err := EnsureProxies(context.Background(), f, entries)
	if err != nil {
		t.Fatal(err)
	}
	if r != (ProxyResult{Created: 1, Updated: 1, Kept: 1}) || r.String() != "made 1, repointed 1 proxy views" {
		t.Errorf("result %+v %q", r, r.String())
	}
	if f.created[0].Labels[ProxyLabel] != "true" || f.created[0].Query != "SELECT * FROM `p.s.a`" || f.created[0].Table != "a" {
		t.Errorf("created %+v", f.created)
	}
}

func TestRemoveProxies(t *testing.T) {
	dev, _ := fixture()
	f := &fakeBQ{datasets: map[string][]warehouse.LabelledTable{"dev-proj.sales_dev": {
		{ID: "customers", Labels: map[string]string{ProxyLabel: "true"}}, {ID: "payments"},
	}}}
	found, err := RemoveProxies(context.Background(), f, dev, false)
	if err != nil || len(found) != 1 || len(f.deleted) != 0 {
		t.Errorf("finding removes nothing: %v %v", found, f.deleted)
	}
	removed, err := RemoveProxies(context.Background(), f, dev, true)
	if err != nil || len(removed) != 1 || len(f.deleted) != 1 || f.deleted[0] != "dev-proj.sales_dev.customers" {
		t.Errorf("removed %v deleted %v err %v", removed, f.deleted, err)
	}
}
