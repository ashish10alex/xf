package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/frontend"
)

// branchState is a compile of testGraph whose Changed Actions have been
// worked out.
func branchState(c *changes.Result) engine.State {
	return engine.State{Graph: testGraph(), Compiles: 1, CompiledAt: time.Now(), Changes: c, ImpactSignature: "sig"}
}

// at is the comparison c's changes are of.
func at(c *changes.Result) *changes.Base {
	return &changes.Base{HeadRef: c.HeadRef, BaseRef: c.BaseRef, MergeBase: c.MergeBase}
}

func countedProject(c *changes.Result) *projectState {
	return &projectState{base: "main", st: branchState(c), comparing: at(c), headWatched: true, hub: newHub()}
}

func featChanges() *changes.Result {
	return &changes.Result{DefaultBranch: "main", BaseRef: "origin/main", MergeBase: "abc", HeadRef: "feat/orders", Head: changes.HeadWorktree,
		Diff: changes.Diff{Changed: []changes.Changed{{ID: "p.mart.orders"}, {ID: "p.mart.customers"}, {ID: "p.mart.orders_assertions_uniqueKey_0"}}}}
}

func TestBranchChangesOnlyWhenCurrent(t *testing.T) {
	p := countedProject(featChanges())
	if got := p.branchChangesLocked(); got == nil || *got != (branchChanges{Head: "feat/orders", Models: 2, Others: 1}) {
		t.Fatalf("changes = %+v", got)
	}
	for name, behind := range map[string]func(p *projectState){
		"no merge-base compiled": func(p *projectState) { p.st.Changes = nil },
		"graph replaced":         func(p *projectState) { p.st.ImpactSignature = "" },
		"compiling":              func(p *projectState) { p.st.Compiling = true },
		"stale":                  func(p *projectState) { p.st.Stale = true },
		"failed compile":         func(p *projectState) { p.st.Err = errors.New("broken") },
		"not watched":            func(p *projectState) { p.st.WatchErr = errors.New("too many files") },
		"another base":           func(p *projectState) { p.base = "develop" },
		"another branch": func(p *projectState) {
			p.comparing = &changes.Base{HeadRef: "feat/two", BaseRef: "origin/main", MergeBase: "abc"}
		},
		"merge-base moved": func(p *projectState) {
			p.comparing = &changes.Base{HeadRef: "feat/orders", BaseRef: "origin/main", MergeBase: "def"}
		},
		"git not read yet": func(p *projectState) { p.comparing = nil },
		"git not watched":  func(p *projectState) { p.headWatched = false },
		"git can't tell":   func(p *projectState) { p.comparing = &changes.Base{} },
	} {
		p := countedProject(featChanges())
		behind(p)
		if got := p.branchChangesLocked(); got != nil {
			t.Errorf("%s: a count that may be stale is shown: %+v", name, got)
		}
	}
}

func TestBranchChangesOnTheDefaultBranch(t *testing.T) {
	c := featChanges()
	c.HeadRef, c.OnDefaultBranch = "main", true
	p := countedProject(c)
	if got := p.branchChangesLocked(); got == nil || got.None != "" || got.Models != 2 {
		t.Errorf("edits on main = %+v", got)
	}
	c.Changed = nil
	if got := p.branchChangesLocked(); got == nil || got.None != c.OnDefaultMessage() || got.None == "" || got.Models != 0 {
		t.Errorf("nothing changed on main = %+v", got)
	}
}

// A checkout that moves without a file changing (a new branch, a fetch) has
// the engine work the changes out again, and the count goes meanwhile.
func TestFollowComparison(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.sqlx"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepo(t, dir, "init", "-q", "-b", "main")
	gitRepo(t, dir, "add", ".")
	gitRepo(t, dir, "commit", "-q", "-m", "a")
	gitRepo(t, dir, "checkout", "-q", "-b", "feat/orders")
	base, err := changes.ResolveBase(context.Background(), dir, "main", changes.HeadWorktree)
	if err != nil {
		t.Fatal(err)
	}

	asked := make(chan changes.Request, 8)
	s, _, _ := newTest(t, frontend.Deps{Root: dir, DefaultBranch: "main", Engine: newFakeEngine(testGraph()),
		ChangedActions: func(_ context.Context, req changes.Request) (*changes.Result, error) {
			asked <- req
			return nil, nil
		}})
	p := s.only()
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.st.Graph != nil })
	time.Sleep(50 * time.Millisecond) // the prime at open
	for len(asked) > 0 {
		<-asked
	}
	c := featChanges()
	c.HeadRef, c.BaseRef, c.MergeBase = base.HeadRef, base.BaseRef, base.MergeBase
	count := func() *branchChanges { p.mu.Lock(); defer p.mu.Unlock(); return p.branchChangesLocked() }
	p.mu.Lock()
	p.st = branchState(c)
	p.headWatched = true // as watchHead sets it
	p.mu.Unlock()

	p.followComparison(context.Background())
	if count() == nil {
		t.Error("nothing moved, but the count went")
	}
	time.Sleep(50 * time.Millisecond)
	if len(asked) != 0 {
		t.Error("nothing moved, but the engine was asked")
	}

	// A new branch at the same commit: no file changed, so no compile is
	// waited for.
	gitRepo(t, dir, "checkout", "-q", "-b", "feat/two")
	p.followComparison(context.Background())
	if got := count(); got != nil {
		t.Errorf("the last branch's count is shown: %+v", got)
	}
	select {
	case req := <-asked:
		if req.DefaultBranch != "main" || req.Compile {
			t.Errorf("asked %+v, want no compile of the merge-base", req)
		}
	case <-time.After(2 * time.Second):
		t.Error("the engine wasn't asked")
	}
	two := *c
	two.HeadRef = "feat/two"
	p.setState(branchState(&two))
	if got := count(); got == nil || got.Head != "feat/two" {
		t.Errorf("the new branch's count = %+v", got)
	}

	// A commit that brings other files: the graph is still of the old ones.
	gitRepo(t, dir, "commit", "-q", "--allow-empty", "-m", "b")
	p.followComparison(context.Background())
	if got := count(); got != nil {
		t.Errorf("a count of the last commit's graph is shown: %+v", got)
	}
}

// git moves HEAD before the file watcher starts a compile, so the last
// commit's graph gets compared as the new branch's. That count never shows.
func TestBranchChangesWaitForACompileSinceTheMove(t *testing.T) {
	moved := time.Now()
	started := func(after time.Duration) engine.State {
		st := branchState(featChanges())
		st.Started = moved.Add(after)
		return st
	}
	p := countedProject(featChanges())
	p.movedAt = moved
	count := func() *branchChanges { return p.branchChangesLocked() }

	p.st = started(-time.Minute)
	if got := count(); got != nil {
		t.Errorf("the old graph's count under the new branch's name: %+v", got)
	}
	p.st = started(time.Second)
	p.st.Compiling = true
	if got := count(); got != nil {
		t.Errorf("shown while the compile runs: %+v", got)
	}
	p.st.Compiling = false
	if count() == nil {
		t.Error("not back after a compile begun since the move")
	}

	// A move that changed no file starts no compile: the graph still holds.
	p.st = started(-time.Minute)
	p.headSettled(moved.Add(-time.Second)) // an earlier move's
	if got := count(); got != nil {
		t.Errorf("shown before this move settled: %+v", got)
	}
	p.headSettled(moved)
	if count() == nil {
		t.Error("not back once no compile came")
	}
}
