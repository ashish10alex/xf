package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/cost"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestCostRefusesBadFlagsBeforeLookingForAProject(t *testing.T) {
	t.Chdir(t.TempDir()) // no project here: getting that far would also exit 2, with another message
	for _, args := range [][]string{
		{"--fail-over", "lots"},
		{"--fail-over", "0"},
		{"--fail-over-delta", "lots"},
		{"--fail-over-delta", "0"},
		{"--usd-per-tib", "0"},
		{"--usd-per-tib", "cheap"},
		{"--usd-per-tib", ""},
		{"--web", "--fail-over", "10GB"},
		{"--web", "--fail-over-delta", "10GB"},
		{"--web", "--fail-on-unfiltered"},
		{"--web", "--fail-on-unestimated"},
		{"--web", "--json"},
		{"--web", "--pushed"},
		{"--color", "sometimes"},
		{"--no-such-flag"},
		{"stray"},
	} {
		if code := runCost(args); code != costFailed {
			t.Errorf("xf cost %v exited %d, want %d", args, code, costFailed)
		}
	}
	if code := runCost([]string{"--help"}); code != costOK {
		t.Errorf("xf cost --help exited %d", code)
	}
}

func TestUseColor(t *testing.T) {
	// A file is no terminal: auto leaves it plain, so a redirect or a CI
	// log gets no escapes.
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	for _, tc := range []struct {
		when string
		vars map[string]string
		want bool
	}{
		{"auto", nil, false},
		{"always", map[string]string{"NO_COLOR": "1"}, true}, // asked for by name
		{"never", nil, false},
	} {
		if got, err := useColor(tc.when, f, env(tc.vars)); err != nil || got != tc.want {
			t.Errorf("useColor(%q, %v) = %v, %v; want %v", tc.when, tc.vars, got, err, tc.want)
		}
	}
	if _, err := useColor("sometimes", f, env(nil)); err == nil {
		t.Error("--color sometimes was taken")
	}
}

func TestWriteCostReport(t *testing.T) {
	report := &cost.Report{Actions: []cost.Action{{Name: "p.d.orders", Type: "table", Estimate: &cost.Estimate{Bytes: 1 << 30}}}}
	dir := t.TempDir()
	for _, tc := range []struct {
		name   string
		asJSON bool
		want   func() []byte
	}{
		{"sub/cost.md", false, func() []byte { return []byte(cost.Markdown(report, cost.Options{})) }},
		{"sub/cost.json", true, func() []byte { data, _ := cost.JSON(report, cost.Options{}); return data }},
	} {
		path := filepath.Join(dir, tc.name)
		if err := writeCostReport(path, report, cost.Options{}, tc.asJSON); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != string(tc.want()) {
			t.Errorf("%s (json %v) got %q, %v; want %q", tc.name, tc.asJSON, got, err, tc.want())
		}
	}
}

func TestClusterKeyColumnsAndPastUnfiltered(t *testing.T) {
	if got := clusterKeyColumns([]string{"EVENT_DATE", "TO_DATE(EVENT_TS)", `DATE_TRUNC('DAY', CREATED_AT)`, `SUBSTRING("USER_ID", 1, 5)`, "TO_DATE(EVENT_DATE)"}); !slices.Equal(got, []string{"EVENT_DATE", "EVENT_TS", "CREATED_AT", "USER_ID"}) {
		t.Errorf("clusterKeyColumns = %v", got)
	}
	raw := &project.Action{ID: "shop.raw.events", Target: project.Target{Database: "shop", Schema: "raw", Name: "events"}, Kind: project.KindDeclaration}
	bad := &project.Action{
		ID: "shop.marts.bad", Target: project.Target{Database: "shop", Schema: "marts", Name: "bad"}, Kind: project.KindTable,
		DependencyTargets: []project.Target{raw.Target},
		Query:             "SELECT 'event_date' AS lbl -- event_date\nFROM shop.raw.events",
	}
	good := &project.Action{
		ID: "shop.marts.good", Target: project.Target{Database: "shop", Schema: "marts", Name: "good"}, Kind: project.KindTable,
		DependencyTargets: []project.Target{raw.Target},
		Query:             "SELECT id FROM shop.raw.events WHERE event_date >= current_date()",
	}
	g := project.NewGraph([]*project.Action{raw, bad, good})
	lookups := 0
	got, unread := pastUnfiltered(context.Background(), g, []*project.Action{bad, good}, func(_ context.Context, t project.Target) ([]string, error) {
		lookups++
		if t.Name == "events" {
			return []string{"event_date"}, nil
		}
		return nil, nil
	})
	if len(unread) != 0 {
		t.Errorf("unread = %+v, want none", unread)
	}
	if lookups != 1 {
		t.Errorf("lookups = %d, want 1 (cached per upstream table)", lookups)
	}
	if len(got[bad.ID]) != 1 || got[bad.ID][0].Column != "event_date" {
		t.Errorf("bad unfiltered = %+v, want event_date warning", got[bad.ID])
	}
	if len(got[good.ID]) != 0 {
		t.Errorf("good unfiltered = %+v, want none", got[good.ID])
	}
	// Columns that can't be read aren't none; a table that isn't there has none.
	for status, want := range map[int]int{403: 1, 404: 0} {
		_, unread := pastUnfiltered(context.Background(), g, []*project.Action{bad}, func(context.Context, project.Target) ([]string, error) {
			return nil, &warehouse.APIError{Status: status, Message: "no"}
		})
		if len(unread[bad.ID]) != want {
			t.Errorf("HTTP %d: unread = %+v, want %d", status, unread, want)
		}
	}
}

type tableErr struct {
	warehouse.Warehouse
	err error
}

func (w tableErr) Table(context.Context, string, string, string) (*warehouse.Table, error) {
	return nil, w.err
}

// A table that isn't there has no partitioning; one that can't be read isn't
// known to have none.
func TestPartitionLookupErrors(t *testing.T) {
	for status, unread := range map[int]bool{404: false, 400: false, 403: true, 503: true} {
		lookup := partitionLookup(func(context.Context) (warehouse.Warehouse, error) {
			return tableErr{err: &warehouse.APIError{Status: status, Message: "no"}}, nil
		})
		if p, err := lookup(context.Background(), warehouse.TableRef{}); p != nil || (err != nil) != unread {
			t.Errorf("HTTP %d: %v, %v; want an error: %v", status, p, err, unread)
		}
	}
}
