package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/gitbranch"
	"github.com/ashish10alex/xf/internal/impact"
)

// The base is the branch R, I and C compare with (defaultBranch).
// b in R and on the Checks page, or a click
// on the base where they or the status line name it, lists the branches
// to compare with; a pick saves it as the project's defaultBranch and
// applies at once, as a change on the settings page does. Every page of
// the project hears it as a "base" event.

// baseBranch is the base now.
func (p *projectState) baseBranch() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.base
}

// baseEvent tells the pages the base.
type baseEvent struct {
	DefaultBranch string `json:"defaultBranch"`
}

// applyBase makes name the base and tells every page; the engine's
// markers follow it once it is told (primeChanges).
func (p *projectState) applyBase(name string) {
	p.mu.Lock()
	same := p.base == name
	p.base = name
	p.mu.Unlock()
	if same {
		return
	}
	p.hub.send("base", baseEvent{DefaultBranch: name})
	p.forgeCheck()
	p.primeChanges()
	if p.deps.ChangedActions != nil {
		go p.readComparison()
	}
}

// branchChanges is how many changes the working tree of Head has: Models
// are the tables, views and incremental tables column impact compares, and
// Others the rest (assertions, operations). None is what to say on the
// default branch with nothing changed (changes.Result.OnDefaultMessage).
type branchChanges struct {
	Head   string `json:"head"`
	Models int    `json:"models"`
	Others int    `json:"others,omitempty"`
	None   string `json:"none,omitempty"`
}

// branchChangesLocked counts the Changed Actions the engine already keeps.
// It asks for nothing, so it is nil until the merge-base has been compiled
// today, and whenever the kept ones may be behind: files changed and not
// compiled (or not watched), a failed compile, or another branch or
// merge-base checked out since. No number is better than a wrong one.
//
// A checkout's files reach the compile later than its HEAD reaches
// followComparison, so the last commit's graph can be compared as the new
// branch's. So after a move of HEAD's commit only a compile begun since
// counts, until headSettled.
func (p *projectState) branchChangesLocked() *branchChanges {
	st := p.st
	c := st.Changes
	if !p.headWatched || !p.movedAt.IsZero() && st.Started.Before(p.movedAt) {
		return nil
	}
	if c == nil || st.Graph == nil || st.ImpactSignature == "" || st.Compiling || st.Partial || st.Stale ||
		st.Err != nil || len(st.Errors) > 0 || st.WatchErr != nil || c.DefaultBranch != p.base || !p.comparesLocked() {
		return nil
	}
	v := &branchChanges{Head: c.HeadRef, Models: impact.ChangedModels(c, st.Graph), None: c.OnDefaultMessage()}
	all := len(c.Changed)
	for _, d := range c.Deleted {
		if d.RenamedTo == "" {
			all++
		}
	}
	v.Others = max(all-v.Models, 0)
	return v
}

// comparesLocked says the engine's Changed Actions are of the checkout as
// git last moved it.
func (p *projectState) comparesLocked() bool {
	b, c := p.comparing, p.st.Changes
	return b != nil && c != nil && b.HeadRef == c.HeadRef && b.BaseRef == c.BaseRef && b.MergeBase == c.MergeBase
}

// headSettle is how long after a move of HEAD's commit a file it changed may
// still start a compile: well over the 300ms the engine waits for files to
// stop changing, as git writes them before it moves HEAD.
const headSettle = 2 * time.Second

// headSettled says no compile is to come for the move at at, if none has
// begun: it changed no file the project has, as a commit doesn't.
func (p *projectState) headSettled(at time.Time) {
	p.mu.Lock()
	if p.ctx.Err() != nil || !p.movedAt.Equal(at) {
		p.mu.Unlock()
		return // closed, or moved again since
	}
	p.movedAt = time.Time{}
	v := p.stateViewLocked()
	p.mu.Unlock()
	p.hub.send("state", v)
}

// readComparison reads what the checkout compares with and tells the pages.
// It says whether git could tell. A read the project's closing cut short
// changes nothing. One that failed otherwise, or took longer than
// gitTimeout, leaves what is compared unknown, so there is no count until
// git is next read; whether HEAD moved is then told from the last commit
// known.
func (p *projectState) readComparison() (ok bool) {
	p.compareMu.Lock()
	defer p.compareMu.Unlock()
	ctx, cancel := context.WithTimeout(p.ctx, gitTimeout)
	defer cancel()
	b, err := changes.ResolveBase(ctx, p.deps.Root, p.baseBranch(), changes.HeadWorktree)
	var head string
	if err == nil {
		head, err = changes.HeadCommit(ctx, p.deps.Root)
	}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return false
	}
	if err != nil {
		b, head = changes.Base{}, p.head
	}
	if p.head != "" && head != p.head {
		at := time.Now()
		if p.settle != nil {
			p.settle.Stop()
		}
		p.movedAt, p.settle = at, time.AfterFunc(headSettle, func() { p.headSettled(at) })
	}
	p.comparing, p.head = &b, head
	v := p.stateViewLocked()
	p.mu.Unlock()
	p.hub.send("state", v)
	return err == nil
}

// followComparison reads what the checkout compares with once git moved, and
// has the engine work out the Changed Actions again: a new branch, or a
// fetch or push that moves the merge-base, may change no file, which a
// compile would follow. It doesn't ask whether the engine's are still right,
// as others may be on their way there.
func (p *projectState) followComparison() {
	if p.deps.ChangedActions != nil && p.readComparison() {
		p.primeChanges()
	}
}

// primeChanges has the engine follow the base now and work out the Changed
// Actions of the checkout now, from cached bases only, so the markers show
// when a base compiled earlier today is on disk. One request runs at a time,
// and asking meanwhile has one more follow it: the last one the engine gets
// is then always of the base as it is.
func (p *projectState) primeChanges() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.deps.ChangedActions == nil {
		return
	}
	p.primeAgain = true
	if !p.priming {
		p.priming = true
		go p.primeWhileAsked()
	}
}

func (p *projectState) primeWhileAsked() {
	for {
		p.mu.Lock()
		if !p.primeAgain || p.ctx.Err() != nil {
			p.priming = false
			p.mu.Unlock()
			return
		}
		p.primeAgain = false
		base := p.base
		p.mu.Unlock()
		ctx, cancel := context.WithTimeout(p.ctx, changedTimeout)
		_, _ = p.deps.ChangedActions(ctx, changesRequest(base, false, false))
		cancel()
	}
}

// baseRow is a branch as the base picker lists it.
type baseRow struct {
	Name string `json:"name"`
	// Base is set for the branch compared with now.
	Base bool   `json:"base,omitempty"`
	Tags string `json:"tags"`
}

// basesView is the base picker's list: the branches ?q matches, best
// first, of Total.
type basesView struct {
	Branches []baseRow `json:"branches"`
	Total    int       `json:"total"`
	Base     string    `json:"base"`
	NotGit   bool      `json:"notGit,omitempty"`
	Error    string    `json:"error,omitempty"`
}

// baseBranches lists the branches the base can be.
func (p *projectState) baseBranches(ctx context.Context) ([]gitbranch.Branch, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	l, err := p.deps.Branches.List(ctx)
	if err != nil {
		return nil, err
	}
	return frontend.BaseBranches(l.Branches, p.baseBranch()), nil
}

func (p *projectState) bases(w http.ResponseWriter, r *http.Request) {
	base := p.baseBranch()
	v := basesView{Branches: []baseRow{}, Base: base}
	if p.deps.Branches == nil || p.deps.ChangedActions == nil {
		v.Error = "changing the base is not available"
		writeJSON(w, v)
		return
	}
	all, err := p.baseBranches(r.Context())
	switch {
	case errors.Is(err, gitbranch.ErrNotGit):
		v.NotGit = true
		writeJSON(w, v)
		return
	case err != nil:
		v.Error = err.Error()
		writeJSON(w, v)
		return
	}
	now := p.deps.Now()
	v.Total = len(all)
	for _, b := range frontend.FindBranches(all, r.URL.Query().Get("q")) {
		v.Branches = append(v.Branches, baseRow{Name: b.Name, Base: b.Name == base, Tags: frontend.BaseTags(b, base, now)})
	}
	writeJSON(w, v)
}

func (p *projectState) setBase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if p.deps.Branches == nil || p.deps.ChangedActions == nil {
		writeJSON(w, okView{Message: "changing the base is not available"})
		return
	}
	if req.Name == p.baseBranch() {
		writeJSON(w, okView{OK: true, Message: "already comparing with " + req.Name})
		return
	}
	all, err := p.baseBranches(r.Context())
	if err != nil {
		writeJSON(w, okView{Message: err.Error()})
		return
	}
	if !slices.ContainsFunc(all, func(b gitbranch.Branch) bool { return b.Name == req.Name }) {
		writeJSON(w, okView{Message: "no branch " + req.Name + " to compare with"})
		return
	}
	msg := frontend.SaveBase(p.deps.SaveBranch, req.Name)
	p.applyBase(req.Name)
	writeJSON(w, okView{OK: true, Message: msg})
}
