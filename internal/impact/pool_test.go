package impact

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// TestWorkerPoolDoesNotBlockOnSlowHeadItem verifies that inBatches uses a
// bounded worker pool (not lockstep batches): item 0 blocking does not stop
// workers from progressing through items past batch size.
func TestWorkerPoolDoesNotBlockOnSlowHeadItem(t *testing.T) {
	releaseZero := make(chan struct{})
	doneTail := make(chan struct{})
	items := []int{0, 1, 2, 3}
	var finishedTail atomic.Int32
	var doneAll = make(chan struct{})

	go func() {
		inBatches(context.Background(), items, 2, func(i int) {
			if i == 0 {
				<-releaseZero
				return
			}
			if finishedTail.Add(1) == 3 {
				close(doneTail)
			}
		})
		close(doneAll)
	}()

	// With lockstep batches of 2, items 2 and 3 would never start while item 0
	// is blocked; with a worker pool, worker 2 completes items 1, 2 and 3.
	<-doneTail
	close(releaseZero)
	<-doneAll
}

// TestDeletedTableSchemaLookupsRunConcurrently verifies that deleted tables'
// schema checks run concurrently in the bounded worker pool.
func TestDeletedTableSchemaLookupsRunConcurrently(t *testing.T) {
	var inFlight, maxInFlight atomic.Int32
	bothIn := make(chan struct{})
	res := &changes.Result{
		HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234",
		Diff: changes.Diff{
			Deleted: []changes.Deleted{
				{ID: "p.marts.old_a", Type: "table", FileName: "a.sqlx"},
				{ID: "p.marts.old_b", Type: "table", FileName: "b.sqlx"},
			},
		},
	}
	deps := Deps{
		Schema: func(ctx context.Context, table string) ([]warehouse.Column, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur >= 2 {
				select {
				case <-bothIn:
				default:
					close(bothIn)
				}
			} else {
				<-bothIn
			}
			inFlight.Add(-1)
			return []warehouse.Column{{Name: "id", Type: "INT64"}}, nil
		},
		Readers: emptyReaders{},
	}
	rep, err := Run(context.Background(), res, project.NewGraph(nil), deps, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("maxInFlight = %d, want >= 2 (concurrent deleted-table schema lookups)", maxInFlight.Load())
	}
	if len(rep.AtRisk) != 2 {
		t.Fatalf("AtRisk = %+v, want 2 deleted tables", rep.AtRisk)
	}
}

// TestDryRunsAtOnce: many dry runs start at once on BigQuery, where they are
// free, and few on a warehouse that bills while it runs.
func TestDryRunsAtOnce(t *testing.T) {
	const models = 40
	var actions []*project.Action
	res := &changes.Result{HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234"}
	for i := range models {
		target := project.Target{Database: "p", Schema: "marts", Name: fmt.Sprintf("m%d", i)}
		actions = append(actions, &project.Action{ID: target.ID(), Target: target, Kind: project.KindTable, Query: "SELECT 1 AS id"})
		res.Changed = append(res.Changed, changes.Changed{ID: target.ID(), Type: "table"})
	}
	g := project.NewGraph(actions)
	g.DefaultDatabase = "p"
	for _, c := range []struct {
		onDemand bool
		want     int32
	}{{false, dryRunBatch}, {true, onDemandBatch}} {
		synctest.Test(t, func(t *testing.T) {
			var inFlight atomic.Int32
			release := make(chan struct{})
			cols := []warehouse.Column{{Name: "id", Type: "INT64"}}
			deps := Deps{
				OnDemand: c.onDemand,
				Schema:   func(context.Context, string) ([]warehouse.Column, error) { return cols, nil },
				DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
					inFlight.Add(1)
					<-release
					return &warehouse.Check{Schema: cols}, nil
				},
				Readers: emptyReaders{},
			}
			done := make(chan error, 1)
			go func() {
				_, err := Run(context.Background(), res, g, deps, func(Progress) {})
				done <- err
			}()
			synctest.Wait() // every worker is in a dry run, none of which ends
			if got := inFlight.Load(); got != c.want {
				t.Errorf("on demand %v: %d dry runs at once, want %d", c.onDemand, got, c.want)
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestDryRunStartsBeforeTheSchemaIsRead: a changed table's dry run doesn't
// wait for its schema, nor, where the merge-base is compiled and the branch
// is small, does the merge-base's; but a table that may not exist, or a dry
// run that bills, waits.
func TestDryRunStartsBeforeTheSchemaIsRead(t *testing.T) {
	model := func(i int, sql string) *project.Action {
		target := project.Target{Database: "p", Schema: "marts", Name: fmt.Sprintf("m%d", i)}
		return &project.Action{ID: target.ID(), Target: target, Kind: project.KindTable, Query: sql}
	}
	const many = dryRunBatch/2 + 1
	for _, c := range []struct {
		name     string
		models   int
		deps     Deps
		reason   changes.Reason
		headRuns int
		baseRuns int
	}{
		{"merge-base compiled", 1, Deps{BaseReady: true}, changes.ReasonSQL, 1, 1},
		{"merge-base not compiled", 1, Deps{}, changes.ReasonSQL, 1, 0},
		{"many models", many, Deps{BaseReady: true}, changes.ReasonSQL, many, 0},
		{"new", 1, Deps{BaseReady: true}, changes.ReasonNew, 0, 0},
		{"on demand", 1, Deps{BaseReady: true, OnDemand: true}, changes.ReasonSQL, 0, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			var heads, bases []*project.Action
			res := &changes.Result{HeadRef: "feat", BaseRef: "main", MergeBase: "abc1234"}
			for i := range c.models {
				heads = append(heads, model(i, "SELECT 1 AS id"))
				bases = append(bases, model(i, "SELECT 1 AS id, 2 AS gone"))
				res.Changed = append(res.Changed, changes.Changed{ID: heads[i].ID, Type: "table", Reasons: []changes.Reason{c.reason}})
			}
			g, base := project.NewGraph(heads), project.NewGraph(bases)
			g.DefaultDatabase, base.DefaultDatabase = "p", "p"
			var headRuns, baseRuns atomic.Int32
			release := make(chan struct{})
			before := []warehouse.Column{{Name: "id", Type: "INT64"}, {Name: "gone", Type: "INT64"}}
			deps := c.deps
			deps.Base = func(context.Context) (*project.Graph, error) { return base, nil }
			deps.Schema = func(context.Context, string) ([]warehouse.Column, error) {
				<-release
				return before, nil
			}
			deps.DryRun = func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
				if strings.Contains(sql, "gone") {
					baseRuns.Add(1)
					return &warehouse.Check{Schema: before}, nil
				}
				headRuns.Add(1)
				return &warehouse.Check{Schema: before[:1]}, nil
			}
			deps.Readers = emptyReaders{}
			var rep *Report
			done := make(chan error, 1)
			go func() {
				var err error
				rep, err = Run(context.Background(), res, g, deps, func(Progress) {})
				done <- err
			}()
			synctest.Wait() // every schema read is waiting
			if h, b := int(headRuns.Load()), int(baseRuns.Load()); h != c.headRuns || b != c.baseRuns {
				t.Errorf("%s: %d dry runs and %d of the merge-base before the schema, want %d and %d", c.name, h, b, c.headRuns, c.baseRuns)
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			// Nothing is dry run twice, and the drop is found either way.
			if h := int(headRuns.Load()); h != c.models || len(rep.AtRisk) != c.models {
				t.Errorf("%s: %d dry runs, at risk %+v", c.name, h, rep.AtRisk)
			}
			if b := int(baseRuns.Load()); b > c.models {
				t.Errorf("%s: %d dry runs of the merge-base", c.name, b)
			}
		})
	}
}

type emptyReaders struct{}

func (emptyReaders) ColumnLinks(context.Context, string, string) ([]lineage.ColumnLink, error) {
	return nil, nil
}
func (emptyReaders) TableOnlyReaders(context.Context, string, map[string]bool) ([]lineage.ColumnLink, error) {
	return nil, nil
}
func (emptyReaders) TableReaders(context.Context, string) ([]lineage.ColumnLink, error) {
	return nil, nil
}
