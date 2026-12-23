package cost

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// TestMergeBaseDryRunsOverlapTheBranchs: the merge-base's dry runs start
// while the branch's run, but only once each of the branch's has started,
// and count towards the same limit.
func TestMergeBaseDryRunsOverlapTheBranchs(t *testing.T) {
	for _, c := range []struct {
		models             int
		wantHead, wantBase int
	}{
		{2, 2, 2},
		{dryRunBatch - 1, dryRunBatch - 1, 1},
		{dryRunBatch + 5, dryRunBatch, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			var heads, bases []*project.Action
			for i := range c.models {
				name := fmt.Sprintf("m%d", i)
				heads = append(heads, action(name, project.KindTable, "select 'branch' as "+name))
				bases = append(bases, action(name, project.KindTable, "select 'base' as "+name))
			}
			var mu sync.Mutex
			onHead, onBase := 0, 0
			release := make(chan struct{})
			deps := Deps{
				Base: func(context.Context) (*project.Graph, error) { return graph(bases...), nil },
				DryRun: func(_ context.Context, _, _, sql string) (*warehouse.Check, error) {
					mu.Lock()
					bytes := 3 * gib
					if strings.Contains(sql, "'base'") {
						onBase++
						bytes = gib
					} else {
						onHead++
					}
					mu.Unlock()
					<-release
					return precise(bytes), nil
				},
			}
			type result struct {
				r   *Report
				err error
			}
			done := make(chan result, 1)
			go func() {
				r, err := Run(context.Background(), changed(changes.ReasonSQL, heads...), Head{Graph: graph(heads...)}, deps, func(Progress) {})
				done <- result{r, err}
			}()
			synctest.Wait() // no dry run ends
			mu.Lock()
			if onHead != c.wantHead || onBase != c.wantBase {
				t.Errorf("%d models: %d of the branch's and %d of the merge-base's dry runs at once, want %d and %d", c.models, onHead, onBase, c.wantHead, c.wantBase)
			}
			mu.Unlock()
			close(release)
			res := <-done
			if res.err != nil {
				t.Fatal(res.err)
			}
			for _, a := range res.r.Actions {
				if d, ok := a.Delta(); !ok || d != 2*gib {
					t.Errorf("%s: change %d, %v", a.Name, d, ok)
				}
			}
			if len(res.r.Actions) != c.models || onHead != c.models || onBase != c.models {
				t.Errorf("%d actions, %d and %d dry runs", len(res.r.Actions), onHead, onBase)
			}
		})
	}
}

// TestCancelWhileTheMergeBaseCompiles: a canceled check returns though the
// merge-base's dry runs are still waiting for its compile.
func TestCancelWhileTheMergeBaseCompiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := action("m", project.KindTable, "select 1")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := Run(ctx, changed(changes.ReasonSQL, a), Head{Graph: graph(a)}, Deps{
				Base: func(ctx context.Context) (*project.Graph, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				},
				DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) { return precise(gib), nil },
			}, func(Progress) {})
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; err != context.Canceled {
			t.Errorf("err = %v, want %v", err, context.Canceled)
		}
	})
}
