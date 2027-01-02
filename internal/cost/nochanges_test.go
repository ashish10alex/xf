package cost

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/project"
)

// On the default branch with nothing changed nothing was estimated, so no
// form of the report may read as a pass.
func TestNothingChangedOnTheDefaultBranchIsNotAPass(t *testing.T) {
	const onMain = "You're on main, so there are no branch changes to check. Switch to a branch, or edit a model and run this again."
	run := func(onDefault bool) *Report {
		res := changed(changes.ReasonSQL)
		res.OnDefaultBranch, res.DefaultBranch = onDefault, "main"
		r, err := Run(context.Background(), res, Head{Graph: graph(action("orders", project.KindTable, "select 1"))}, Deps{}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := run(true)
	if r.Empty() != onMain {
		t.Errorf("empty = %q", r.Empty())
	}
	if line, verdict := Summary(r, Options{}); line != onMain || verdict != "" {
		t.Errorf("summary = %q, %q", line, verdict)
	}
	if md := Markdown(r, Options{}); !strings.Contains(md, onMain) || strings.Contains(md, "Nothing to estimate") {
		t.Errorf("markdown:\n%s", md)
	}
	raw, err := JSON(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		NoChanges string
		Actions   []any
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.NoChanges != onMain || out.Actions == nil || len(out.Actions) != 0 {
		t.Errorf("JSON %s, %v", raw, err)
	}
	gate := Options{Threshold: 1 << 40}
	if !r.HasGate(gate) {
		t.Fatal("no gate")
	}
	for name, out := range map[string]string{"gate": GateLine(r, gate), "text": Text(r, gate), "markdown": Markdown(r, gate)} {
		if strings.Contains(out, "passed") || strings.Contains(out, "Total scanned") {
			t.Errorf("%s:\n%s", name, out)
		}
	}

	// A branch that changes nothing with a query says what it did.
	if line, verdict := Summary(run(false), Options{}); !strings.HasPrefix(line, "Nothing to estimate") || verdict != VerdictOK {
		t.Errorf("on a branch: %q, %q", line, verdict)
	}
}

// Past runs (Databricks, Snowflake) say the same as an estimate.
func TestNoPastRunsOnTheDefaultBranch(t *testing.T) {
	for _, c := range []struct{ noChanges, want string }{
		{"You're on main.", "You're on main."},
		{"", "Nothing to show: the branch changes no model."},
	} {
		r := &Report{NoChanges: c.noChanges, PastRuns: &PastRuns{Source: "Snowflake Query History", Runs: []PastRun{}}}
		line, verdict := Summary(r, Options{})
		if r.Empty() != c.want || line != c.want || verdict != "" {
			t.Errorf("summary = %q, %q; empty = %q", line, verdict, r.Empty())
		}
		for name, out := range map[string]string{"text": Text(r, Options{}), "markdown": Markdown(r, Options{})} {
			if !strings.Contains(out, c.want) || c.noChanges != "" && strings.Contains(out, "Nothing to show") {
				t.Errorf("%s:\n%s", name, out)
			}
		}
	}
}
