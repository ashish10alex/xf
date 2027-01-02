package engine

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/deferral"
	"github.com/ashish10alex/xf/internal/project"
)

type fakeDeferrer struct {
	stale   func(project.ActionID) bool // the last request's
	ons     []bool
	forgets int
}

func (f *fakeDeferrer) Deferral(_ context.Context, req DeferralRequest, g *project.Graph, changed func(project.ActionID) bool, on bool) (*DeferralResult, error) {
	f.ons, f.stale = append(f.ons, on), changed
	if !on {
		return &DeferralResult{Proxies: []project.Target{{Database: "d", Schema: "s", Name: "t"}}}, nil
	}
	return &DeferralResult{Deferral: &deferral.Deferral{}}, nil
}

func (f *fakeDeferrer) Forget()                             { f.forgets++ }
func (f *fakeDeferrer) Unreadable(ts []project.Target) bool { return len(ts) > 0 }

func TestSetDeferTellsClientsAndSaves(t *testing.T) {
	g := project.NewGraph([]*project.Action{{ID: "d.s.t", Target: project.Target{Database: "d", Schema: "s", Name: "t"}, Kind: project.KindTable}})
	fd := &fakeDeferrer{}
	var saved []bool
	e := New(Config{Compile: func(context.Context) (*project.Graph, error) { return g, nil }, Defer: fd, SaveDefer: func(on bool) { saved = append(saved, on) }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	<-e.FirstCompile()
	if e.State().Defer {
		t.Fatal("off until a client turns it on")
	}
	states, unsub := e.Subscribe()
	defer unsub()
	<-states
	e.SetDefer(true)
	select {
	case st := <-states:
		if !st.Defer {
			t.Errorf("state %+v", st)
		}
	case <-time.After(time.Second):
		t.Fatal("no state sent")
	}
	e.SetDefer(true) // no change: not saved again
	if len(saved) != 1 || !saved[0] {
		t.Errorf("saved %v", saved)
	}

	res, err := e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}})
	if err != nil || res.Deferral == nil || fd.ons[len(fd.ons)-1] != true {
		t.Errorf("on: %+v %v", res, err)
	}
	e.ForgetFailedDryRuns()
	if fd.forgets != 1 {
		t.Errorf("a run's forgetting drops the lookups: %d", fd.forgets)
	}

	e.SetDefer(false)
	res, err = e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}})
	if err != nil || res.Deferral != nil || len(res.Proxies) != 0 {
		t.Errorf("off, without proxies asked for: nothing is looked up: %+v %v", res, err)
	}
	res, _ = e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}, Proxies: true})
	if len(res.Proxies) != 1 || fd.ons[len(fd.ons)-1] != false {
		t.Errorf("off, the proxies: %+v", res)
	}
}

func TestDeferralOnForOneRequest(t *testing.T) {
	g := project.NewGraph([]*project.Action{{ID: "d.s.t", Target: project.Target{Database: "d", Schema: "s", Name: "t"}, Kind: project.KindTable}})
	fd := &fakeDeferrer{}
	saved := 0
	e := New(Config{Compile: func(context.Context) (*project.Graph, error) { return g, nil }, Defer: fd, SaveDefer: func(bool) { saved++ }})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	<-e.FirstCompile()
	on, off := true, false
	res, err := e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}, On: &on})
	if err != nil || res.Deferral == nil || fd.ons[len(fd.ons)-1] != true {
		t.Errorf("on for the request: %+v %v", res, err)
	}
	if e.State().Defer || saved != 0 {
		t.Errorf("the switch is left off and not saved: %v %d", e.State().Defer, saved)
	}
	e.SetDefer(true)
	res, err = e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}, On: &off})
	if err != nil || res.Deferral != nil {
		t.Errorf("off for the request, though the switch is on: %+v %v", res, err)
	}
	if !e.State().Defer {
		t.Error("the switch stays on")
	}
}

func TestDeferralWithoutDeferrer(t *testing.T) {
	e := New(Config{})
	if _, err := e.Deferral(context.Background(), DeferralRequest{}); !errors.Is(err, ErrNoDefer) {
		t.Errorf("err %v", err)
	}
	e.SetDefer(true)
	if e.State().Defer {
		t.Error("an engine that can't defer stays off")
	}
}

// Changes worked out against another base say nothing about this request's.
// While another client's base is the one followed, only a run works its own
// out: nothing would keep them for the page's next request.
func TestDeferralAgainstItsOwnBase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := project.NewGraph([]*project.Action{{ID: "d.s.t", Target: project.Target{Database: "d", Schema: "s", Name: "t"}, Kind: project.KindTable}})
		for _, c := range []struct {
			name, followed, shown, asks string
			fresh                       bool
			known                       bool
			worked                      bool // the changes were worked out
		}{
			{name: "no base named", followed: "main", shown: "main", known: true},
			{name: "its own", followed: "main", shown: "main", asks: "main", known: true},
			{name: "another client's", followed: "main", shown: "main", asks: "develop"},
			{name: "another client's, for a run", followed: "main", shown: "main", asks: "develop", fresh: true, known: true, worked: true},
			{name: "just picked", followed: "develop", shown: "main", asks: "develop", worked: true},
		} {
			fd, fc := &fakeDeferrer{}, &fakeChanges{}
			e := New(Config{Compile: func(context.Context) (*project.Graph, error) { return g, nil }, Defer: fd, DeferOn: true, Changes: fc})
			ctx, cancel := context.WithCancel(t.Context())
			if err := e.Start(ctx); err != nil {
				t.Fatal(err)
			}
			<-e.FirstCompile()
			synctest.Wait()
			e.mu.Lock()
			e.branch = c.followed
			e.state.Changes = &changes.Result{DefaultBranch: c.shown, Diff: changes.Diff{Changed: []changes.Changed{{ID: "d.s.t"}}}}
			e.mu.Unlock()
			res, err := e.Deferral(ctx, DeferralRequest{Actions: []project.ActionID{"d.s.t"}, DefaultBranch: c.asks, Fresh: c.fresh})
			synctest.Wait()
			if err != nil || res.StaleKnown != c.known || (fd.stale != nil) != c.known || (len(fc.reqs) > 0) != c.worked {
				t.Errorf("%s: %+v, %v, asked %+v", c.name, res, err, fc.reqs)
			}
			cancel()
			synctest.Wait()
		}
	})
}
