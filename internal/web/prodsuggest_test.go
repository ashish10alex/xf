package web

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/frontend"
)

func TestProdSuggest(t *testing.T) {
	releases := []dataformapi.ProdRelease{{Name: "production", GitCommitish: "main", Options: "--default-database=acme-prod", NoFlag: []string{"vars.list"}}}
	calls := 0
	for _, c := range []struct {
		name    string
		suggest func(context.Context, string) ([]dataformapi.ProdRelease, error)
		want    prodSuggestView
	}{
		{"found", func(context.Context, string) ([]dataformapi.ProdRelease, error) { calls++; return releases, nil }, prodSuggestView{Releases: releases}},
		{"none", func(context.Context, string) ([]dataformapi.ProdRelease, error) { return nil, nil }, prodSuggestView{Releases: []dataformapi.ProdRelease{}}},
		{"no access", func(context.Context, string) ([]dataformapi.ProdRelease, error) { return nil, errors.New("denied") },
			prodSuggestView{Releases: []dataformapi.ProdRelease{}, Why: "denied"}},
		{"dbt", nil, prodSuggestView{Releases: []dataformapi.ProdRelease{}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, ts, client := newTest(t, frontend.Deps{Engine: deferEngine(deferGraph(), false), SuggestProd: c.suggest})
			// What the page and the form load asks GCP nothing.
			var target targetView
			getJSON(t, client, ts.URL+"/api/target", &target)
			if calls != 0 {
				t.Fatal("asked before the form opened")
			}
			var got prodSuggestView
			getJSON(t, client, ts.URL+"/api/target/suggest", &got)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			calls = 0
		})
	}
}
