package impact

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestLikelyProd(t *testing.T) {
	action := func(kind project.ActionKind, db, schema, name string) *project.Action {
		return &project.Action{ID: project.ActionID(db + "." + schema + "." + name), Kind: kind, Target: project.Target{Database: db, Schema: schema, Name: name}}
	}
	g := project.NewGraph([]*project.Action{
		action(project.KindTable, "acme-dev", "mart", "orders"),
		action(project.KindTable, "acme-dev", "mart", "customers"),
		action(project.KindTable, "acme-dev", "mart", "brand_new"),
		action(project.KindDeclaration, "warehouse-7", "raw", "orders"),
		action(project.KindDeclaration, "vendor-data", "raw", "fx"),
		action(project.KindDeclaration, "vendor-data", "mart", "orders"),
	})
	g.DefaultDatabase = "acme-dev"
	changed := func(ids ...string) *changes.Result {
		res := &changes.Result{}
		for _, id := range ids {
			reason := changes.ReasonSQL
			if strings.HasSuffix(id, "brand_new") {
				reason = changes.ReasonNew
			}
			res.Changed = append(res.Changed, changes.Changed{ID: project.ActionID(id), Reasons: []changes.Reason{reason}})
		}
		return res
	}
	both := changed("acme-dev.mart.orders", "acme-dev.mart.customers", "acme-dev.mart.brand_new")
	for _, tc := range []struct {
		name   string
		res    *changes.Result
		others []string
		tables []string
		want   []string
	}{
		{"where the sources are", both, nil, []string{"warehouse-7.mart.orders", "warehouse-7.mart.customers"}, []string{"warehouse-7"}},
		{"named by a setting", both, []string{"acme-eu"}, []string{"acme-eu.mart.orders", "acme-eu.mart.customers", "warehouse-7.raw.orders"}, []string{"acme-eu"}},
		{"the one with the most", both, []string{"acme-eu"}, []string{"acme-eu.mart.orders", "warehouse-7.mart.orders", "warehouse-7.mart.customers"}, []string{"warehouse-7"}},
		{"two alike", both, []string{"acme-eu"}, []string{"acme-eu.mart.orders", "acme-eu.mart.customers", "warehouse-7.mart.orders", "warehouse-7.mart.customers"}, []string{"acme-eu", "warehouse-7"}},
		{"half of them isn't enough", both, nil, []string{"warehouse-7.mart.orders"}, nil},
		{"a source of the same name", changed("acme-dev.mart.orders"), nil, []string{"vendor-data.mart.orders"}, nil},
		{"only a deletion", &changes.Result{Diff: changes.Diff{Deleted: []changes.Deleted{{ID: "acme-dev.mart.old", Type: "table"}, {ID: "acme-dev.mart.check", Type: "assertion"}}}}, nil,
			[]string{"warehouse-7.mart.old"}, []string{"warehouse-7"}},
		{"only the sources there", both, nil, []string{"warehouse-7.raw.orders"}, nil},
		{"never the default project", both, []string{"acme-dev"}, []string{"acme-dev.mart.orders"}, nil},
		{"nothing changed but a new table", changed("acme-dev.mart.brand_new"), nil, []string{"warehouse-7.mart.brand_new"}, nil},
	} {
		got := LikelyProd(context.Background(), g, tc.res, tc.others, func(_ context.Context, table string) ([]warehouse.Column, error) {
			for _, have := range tc.tables {
				if have == table {
					return []warehouse.Column{f("id", "INT64")}, nil
				}
			}
			if strings.HasPrefix(table, "vendor-data.") {
				if table == "vendor-data.mart.orders" {
					t.Errorf("%s: read a declared source", tc.name)
				}
				return nil, errors.New("access denied")
			}
			return nil, nil
		})
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestUnsetHintNamesLikelyProd(t *testing.T) {
	r := &Report{Against: []string{"acme-dev"}, LikelyProd: []string{"warehouse-7"}}
	want := "Compared with the project's default targets (`acme-dev`), which may be dev tables. Set `prodCompilerOptions` to compare with prod. " +
		"`warehouse-7` has tables of the same names, so that may be `--default-database=warehouse-7`."
	if got := UnsetHint(r.WithUnset("prodCompilerOptions")); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	r.LikelyProd = []string{"acme-eu", "warehouse-7"}
	if got, want := UnsetHint(r.WithUnset("prodCompilerOptions")), "`acme-eu`, `warehouse-7` have tables of the same names: one of them may be prod's `--default-database`."; !strings.HasSuffix(got, want) {
		t.Errorf("got  %q\nwant it to end with %q", got, want)
	}
	// "" says the default targets are prod: there is nothing to suggest.
	if set := r.WithUnset(""); set.LikelyProd != nil || UnsetHint(set) != "" {
		t.Errorf("suggested %v with the setting set", set.LikelyProd)
	}
}

func TestLikelyProdLooksInTheSettingsProjectsFirst(t *testing.T) {
	var actions []*project.Action
	add := func(kind project.ActionKind, db, schema, name string) {
		actions = append(actions, &project.Action{ID: project.ActionID(db + "." + schema + "." + name), Kind: kind, Target: project.Target{Database: db, Schema: schema, Name: name}})
	}
	add(project.KindTable, "acme-dev", "mart", "orders")
	for i := range maxProdProjects + 1 {
		for _, name := range []string{"a", "b"} {
			add(project.KindDeclaration, fmt.Sprintf("vendor-%d", i), "raw", name)
		}
	}
	res := &changes.Result{Diff: changes.Diff{Changed: []changes.Changed{{ID: "acme-dev.mart.orders", Reasons: []changes.Reason{changes.ReasonSQL}}}}}
	got := LikelyProd(context.Background(), project.NewGraph(actions), res, []string{"acme-eu"}, func(_ context.Context, table string) ([]warehouse.Column, error) {
		if table == "acme-eu.mart.orders" {
			return []warehouse.Column{f("id", "INT64")}, nil
		}
		return nil, nil
	})
	if !reflect.DeepEqual(got, []string{"acme-eu"}) {
		t.Errorf("got %v, want acme-eu, which a setting names", got)
	}
}
