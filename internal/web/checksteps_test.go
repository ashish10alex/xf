package web

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/impact"
)

// The page lists a check's steps, so each one's start and last count reach
// it however fast they come, each event with the steps before it, as a page
// may miss one; the counts between are thinned out.
func TestCheckSendsItsSteps(t *testing.T) {
	deps := branchDeps(&fakeBranches{})
	deps.ColumnImpact = func(_ context.Context, _ engine.ImpactRequest, progress func(impact.Progress)) (*impact.Report, error) {
		progress(impact.Progress{}) // still working out what changed
		for done := range 51 {
			progress(impact.Progress{Phase: "Dry running", Done: done, Total: 50})
		}
		progress(impact.Progress{Phase: "Looking up readers", Total: 2})
		progress(impact.Progress{Phase: "Dry running", Done: 48, Total: 50}) // late: it moves nothing back
		return &impact.Report{CheckedAt: deps.Now()}, nil
	}
	s, ts, c := newTest(t, deps)
	p := s.only()
	p.mu.Lock()
	p.base = "develop"
	p.mu.Unlock()
	events, ok := p.hub.subscribe()
	if !ok {
		t.Fatal("no events")
	}
	var v impactView
	postJSON(t, c, ts.URL+"/api/impact", map[string]any{"token": "t"}, &v)
	p.hub.unsubscribe(events)

	var got []progressEvent
	for len(events) > 0 {
		e := <-events
		if e.name != "progress" {
			continue
		}
		var ev progressEvent
		if err := json.Unmarshal(e.data, &ev); err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
	}
	counts := slices.ContainsFunc(got, func(ev progressEvent) bool { return ev.Steps[len(ev.Steps)-1].Done == 50 })
	if !counts || len(got) > 40 {
		t.Errorf("%d events, one with the last count: %v; want fewer than came, and that one", len(got), counts)
	}
	last := got[len(got)-1]
	var steps []string
	for _, s := range last.Steps {
		steps = append(steps, fmt.Sprintf("%s %d/%d %v", s.Label, s.Done, s.Total, s.Over))
	}
	want := []string{"Fetch origin 0/0 true", "Find what changed against develop 0/0 true", "Compare models with live tables 50/50 true", "Look up who reads what changed 0/2 false"}
	if last.Token != "t" || !slices.Equal(steps, want) || last.Ahead == nil || len(last.Ahead) != 0 {
		t.Errorf("last event: token %q, steps %q, ahead %q; want %q and none ahead", last.Token, steps, last.Ahead, want)
	}
	if !slices.Equal(got[0].Ahead, []string{"Compare models with live tables", "Look up who reads what changed"}) {
		t.Errorf("first event: ahead %q", got[0].Ahead)
	}
}
