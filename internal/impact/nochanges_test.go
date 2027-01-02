package impact

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const onMain = "You're on main, so there are no branch changes to check. Switch to a branch, or edit a model and run this again."

func onMainResult() *changes.Result {
	return &changes.Result{BaseRef: "origin/main", DefaultBranch: "main", OnDefaultBranch: true, MergeBase: "abcdef123456", HeadRef: "main", Head: changes.HeadWorktree}
}

// On the default branch with nothing changed nothing was checked, so no
// form of the report may read as a pass.
func TestNothingChangedOnTheDefaultBranchIsNotAPass(t *testing.T) {
	g := graph(t, "SELECT 1 AS a", "SELECT 1")
	r, err := Run(context.Background(), onMainResult(), g, Deps{Readers: emptyReaders{}}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(raw, &back); err != nil || back.NoChanges != onMain || back.ChangedCount != 0 {
		t.Errorf("JSON %s, %v", raw, err)
	}
	text := FormatText(r, TextOptions{Color: true})
	for name, out := range map[string]string{"text": strings.Join(strings.Fields(text), " "), "markdown": Markdown(r)} {
		if !strings.Contains(out, onMain) {
			t.Errorf("%s doesn't say so:\n%s", name, out)
		}
		for _, pass := range []string{"Nothing to fix", "No table, view or incremental table changed", "✅"} {
			if strings.Contains(out, pass) {
				t.Errorf("%s says %q:\n%s", name, pass, out)
			}
		}
	}
	if strings.Contains(text, ansiGreen) {
		t.Errorf("the text is green: %q", text)
	}
	if d := pageData(r); d.Verdict != "none" || d.Summary == "" || len(d.Rows) != 0 {
		t.Errorf("page %+v", d)
	}
	steps := BuildPipeline(r, BuildLedger(r))
	if last := fmt.Sprintf("%+v", steps[len(steps)-1]); !strings.Contains(last, "Nothing to check") || !strings.Contains(last, onMain) ||
		strings.Contains(last, "lear") || strings.Contains(last, "OK") {
		t.Errorf("pipeline ends %s", last)
	}
}

// Edits on the default branch are checked as a branch's are.
func TestEditsOnTheDefaultBranchAreChecked(t *testing.T) {
	res := onMainResult()
	res.Changed = []changes.Changed{{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}}
	cols := []warehouse.Column{f("a", "INT64")}
	r, err := Run(context.Background(), res, graph(t, "SELECT 1 AS a", "SELECT 1"), Deps{
		Schema: func(context.Context, string) ([]warehouse.Column, error) { return cols, nil },
		DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
			return &warehouse.Check{Schema: cols}, nil
		},
		Readers: emptyReaders{},
	}, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if d := pageData(r); r.NoChanges != "" || r.ChangedCount != 1 || d.Verdict != "ok" || strings.Contains(Markdown(r), "You're on main") {
		t.Errorf("report %+v, page %+v", r, d)
	}
}

func TestChangedModels(t *testing.T) {
	g := graph(t, "SELECT 1 AS a", "SELECT 1")
	res := &changes.Result{Diff: changes.Diff{
		Changed: []changes.Changed{{ID: "p.marts.orders"}, {ID: "p.marts.daily"}, {ID: "p.marts.cleanup"}},
		Deleted: []changes.Deleted{
			{ID: "p.marts.old_orders", Type: "table", RenamedTo: "p.marts.orders"}, // the same change as orders
			{ID: "p.marts.gone", Type: "view"},
			{ID: "p.marts.gone_assertions_uniqueKey_0", Type: "assertion"},
		},
	}}
	if got := ChangedModels(res, g); got != 3 {
		t.Errorf("changed models = %d, want orders, daily and gone", got)
	}
}

// deniedReaders may not search the lineage of two projects.
type deniedReaders struct{ emptyReaders }

func (deniedReaders) ColumnLinks(context.Context, string, string) ([]lineage.ColumnLink, error) {
	return nil, &lineage.AccessError{Project: "acme-prod"}
}

func (deniedReaders) TableOnlyReaders(context.Context, string, map[string]bool) ([]lineage.ColumnLink, error) {
	return nil, &lineage.AccessError{Project: "acme-bi"}
}

func TestDeniedLineageOffersARequestForAnAdmin(t *testing.T) {
	res := &changes.Result{BaseRef: "origin/main", MergeBase: "abcdef123456", HeadRef: "feat", Head: changes.HeadWorktree, Diff: changes.Diff{
		Changed: []changes.Changed{{ID: "p.marts.orders", FileName: "definitions/orders.sqlx", Type: "table", Reasons: []changes.Reason{changes.ReasonSQL}}},
	}}
	asked := 0
	run := func(readers Readers) *Report {
		r, err := Run(context.Background(), res, graph(t, "SELECT 1 AS a", "SELECT 1"), Deps{
			Schema: func(context.Context, string) ([]warehouse.Column, error) {
				return []warehouse.Column{f("a", "INT64"), f("discount", "NUMERIC")}, nil
			},
			DryRun: func(context.Context, string, string, string) (*warehouse.Check, error) {
				return &warehouse.Check{Schema: []warehouse.Column{f("a", "INT64")}}, nil
			},
			Readers:     readers,
			AuthStops:   true, // only a refused login stops, not a 403
			AuthAccount: func(context.Context) string { asked++; return "ana@acme.example" },
		}, func(Progress) {})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := pageData(run(deniedReaders{})).Access
	if a == nil {
		t.Fatal("nothing said about the lineage not searched")
	}
	if a.Text != "xf may not search Data Lineage in acme-bi, acme-prod, so some readers may be missing from this report." {
		t.Errorf("text = %q", a.Text)
	}
	for _, want := range []string{"Projects: acme-bi, acme-prod", "roles/datalineage.viewer", "datalineage.googleapis.com", "My account: ana@acme.example"} {
		if !strings.Contains(a.Request, want) {
			t.Errorf("the request lacks %q:\n%s", want, a.Request)
		}
	}
	asked = 0
	if r := run(emptyReaders{}); asked != 0 || r.AuthAccount != "" {
		t.Errorf("the account was asked for %d times with nothing denied", asked)
	}
	if a := pageData(run(emptyReaders{})).Access; a != nil {
		t.Errorf("access asked for though every search was let through: %+v", a)
	}
}
