package impact

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const (
	maxProdProjects  = 5 // projects LikelyProd looks in
	maxProdTables    = 5 // changed tables it looks for in each
	maxProdReads     = 4 // at once: the check itself is reading tables too
	likelyProdWithin = 5 * time.Second
)

// LikelyProd is the projects that may hold the prod tables of a project
// compiled with its default targets: ones it already names, as where a
// declared source is or in others (the lineage and query history settings),
// that have tables of most of the changed actions' own dataset and name. It goes by
// the tables there, never by what a project is called, and is a suggestion
// for the user to confirm (ADR 0037). It only reads table metadata, and is
// nil when nothing fits or the reads fail.
func LikelyProd(ctx context.Context, g *project.Graph, res *changes.Result, others []string, schema func(ctx context.Context, table string) ([]warehouse.Column, error)) []string {
	var tables []string // dataset.name
	own := map[string]bool{strings.ToLower(g.DefaultDatabase): true}
	add := func(database, table string) {
		own[strings.ToLower(database)] = true
		if len(tables) < maxProdTables && !slices.Contains(tables, table) {
			tables = append(tables, table)
		}
	}
	for _, c := range res.Changed {
		if a := g.Actions[c.ID]; a != nil && !c.IsNew() && producesTable(a) {
			add(a.Target.Database, a.Target.Schema+"."+a.Target.Name)
		}
	}
	for _, d := range res.Deleted {
		if database, table, ok := strings.Cut(string(d.ID), "."); ok && tableTypes[d.Type] {
			add(database, table)
		}
	}
	uses := map[string]int{}
	declared := map[string]bool{}
	for _, a := range g.Actions {
		if a.Kind == project.KindDeclaration {
			uses[a.Target.Database]++
			declared[strings.ToLower(string(a.ID))] = true
		}
	}
	for _, p := range others { // before any number of sources
		uses[p] += len(g.Actions) + 1
	}
	var projects []string
	for p := range uses {
		if p != "" && !own[strings.ToLower(p)] {
			projects = append(projects, p)
		}
	}
	if len(tables) == 0 || len(projects) == 0 {
		return nil
	}
	slices.SortFunc(projects, func(a, b string) int { return cmp.Or(cmp.Compare(uses[b], uses[a]), cmp.Compare(a, b)) })
	projects = projects[:min(len(projects), maxProdProjects)]

	ctx, cancel := context.WithTimeout(ctx, likelyProdWithin)
	defer cancel()
	found := make([]int, len(projects))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, maxProdReads)
	for i, p := range projects {
		for _, t := range tables {
			// A source of the project isn't a table it builds in prod.
			if declared[strings.ToLower(p+"."+t)] {
				continue
			}
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				if cols, err := schema(ctx, p+"."+t); err == nil && len(cols) > 0 {
					mu.Lock()
					found[i]++
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	most := slices.Max(found)
	if most*2 <= len(tables) {
		return nil
	}
	var out []string
	for i, p := range projects {
		if found[i] == most {
			out = append(out, p)
		}
	}
	return out
}
