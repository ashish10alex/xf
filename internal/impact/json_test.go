package impact

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/lineage"
)

func TestJSON(t *testing.T) {
	r := &Report{
		Comparison: &Comparison{HeadRef: "feat/x", BaseRef: "origin/main", MergeBase: "52863aa0c1", HeadLabel: "working tree"},
		AtRisk: []Table{{Table: "p.marts.orders", Type: "table", Columns: []Column{{
			Column: "discount", Change: ColumnChange{Kind: Dropped},
			Readers: []Reader{{Table: "p.fin.margins", Column: "discount", DependencyType: lineage.ExactCopy}},
		}, {
			Column: "total", Change: ColumnChange{Kind: TypeChanged, From: "INT64", To: "STRING"},
			Readers: []Reader{{Table: "p.marts.daily", Column: "total", DependencyType: lineage.ExactCopy, ChangedOnBranch: true, ProbablyUpdated: true}},
		}}}, {Table: "p.marts.legacy", Type: "table", Deleted: true}},
	}
	data, err := JSON(r)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["version"] != float64(JSONVersion) || got["worst"] != "critical" {
		t.Errorf("version %v, worst %v", got["version"], got["worst"])
	}
	if c := got["comparison"].(map[string]any); c["headRef"] != "feat/x" {
		t.Errorf("comparison %v", c)
	}
	tables := got["atRisk"].([]any)
	if len(tables) != 2 {
		t.Fatalf("atRisk %v", tables)
	}
	orders := tables[0].(map[string]any)
	cols := orders["columns"].([]any)
	drop, retype := cols[0].(map[string]any), cols[1].(map[string]any)
	if orders["table"] != "p.marts.orders" || orders["severity"] != "critical" {
		t.Errorf("table %v", orders)
	}
	if drop["column"] != "discount" || drop["change"].(map[string]any)["kind"] != Dropped || drop["severity"] != "critical" {
		t.Errorf("dropped column %v", drop)
	}
	// Retyped, but its only reader is updated on this branch.
	if retype["column"] != "total" || retype["severity"] != "low" {
		t.Errorf("retyped column %v", retype)
	}
	// A deleted table nobody reads.
	if gone := tables[1].(map[string]any); gone["deleted"] != true || gone["severity"] != "low" || len(gone["columns"].([]any)) != 0 {
		t.Errorf("deleted table %v", gone)
	}
	// Lists with nothing in them are empty, not null.
	for _, k := range []string{"safe", "new", "unchecked"} {
		if l, ok := got[k].([]any); !ok || len(l) != 0 {
			t.Errorf("%s = %v, want []", k, got[k])
		}
	}

	// A column nobody reads has no readers, not null ones.
	data, _ = JSON(&Report{AtRisk: []Table{{Table: "p.a", Type: "table", Columns: []Column{{Column: "c", Change: ColumnChange{Kind: Dropped}}}}}})
	if strings.Contains(string(data), "null") {
		t.Errorf("null in %s", data)
	}

	// Nothing at risk: no worst.
	data, _ = JSON(&Report{})
	got = nil
	_ = json.Unmarshal(data, &got)
	if _, ok := got["worst"]; ok {
		t.Errorf("worst with nothing at risk: %s", data)
	}
}

func TestJSONCoverageAndWithUnset(t *testing.T) {
	base := &Report{
		BilledIn: "acme-dev",
		Coverage: &Coverage{
			Lineage:        &LineageCoverage{Source: "dataplex", Projects: []string{"acme-prod"}, Status: "ok"},
			ProjectReaders: &ProjectReadersCoverage{FromLineage: 3, Candidates: 2, Verified: 2},
			QueryHistory:   &QueryHistoryCoverage{Projects: []string{"acme-prod"}, Days: 14, BilledIn: []string{"acme-dev"}, Status: "ok"},
			Limits:         []string{"views without Dataplex lineage (e.g. created outside DDL jobs)", "non-BigQuery consumers"},
		},
	}

	withUnset := base.WithUnset("prodCompilerOptions")
	if withUnset.Unset != "prodCompilerOptions" || base.Unset != "" {
		t.Fatalf("WithUnset mutated base: base=%q copy=%q", base.Unset, withUnset.Unset)
	}
	if len(base.Coverage.NotChecked) != 0 {
		t.Fatalf("WithUnset mutated base Coverage.NotChecked: %v", base.Coverage.NotChecked)
	}
	if len(withUnset.Coverage.NotChecked) != 1 || !strings.Contains(withUnset.Coverage.NotChecked[0], "prodCompilerOptions") {
		t.Fatalf("copy Coverage.NotChecked = %v", withUnset.Coverage.NotChecked)
	}
	if len(withUnset.Coverage.Limits) != 2 {
		t.Fatalf("copy Coverage.Limits = %v", withUnset.Coverage.Limits)
	}

	data, err := JSON(withUnset)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["billedIn"] != "acme-dev" {
		t.Errorf("billedIn = %v, want acme-dev", got["billedIn"])
	}
	cov, ok := got["coverage"].(map[string]any)
	if !ok {
		t.Fatalf("missing coverage in %s", data)
	}
	if _, hasComplete := cov["complete"]; hasComplete {
		t.Errorf("coverage must not have a complete boolean: %s", data)
	}
	if lin := cov["lineage"].(map[string]any); lin["source"] != "dataplex" || lin["status"] != "ok" {
		t.Errorf("lineage = %v", lin)
	}
	if pr := cov["projectReaders"].(map[string]any); pr["fromLineage"] != float64(3) || pr["candidates"] != float64(2) || pr["verified"] != float64(2) {
		t.Errorf("projectReaders = %v", pr)
	}
	if qh := cov["queryHistory"].(map[string]any); qh["status"] != "ok" || qh["days"] != float64(14) {
		t.Errorf("queryHistory = %v", qh)
	}
}

func TestJSONCountsOpenReaderTablesOnce(t *testing.T) {
	data, err := JSON(&Report{AtRisk: []Table{{Table: "p.marts.orders", Type: "table", Columns: []Column{{Column: "discount", Change: ColumnChange{Kind: Dropped}, Readers: []Reader{
		{Table: "p.rpt.daily", Column: "total"},
		{Table: "p.rpt.daily", Column: "mean"},
		{Table: "ext.bi.margin", Column: "discount"},
		{Table: "p.rpt.moved", Column: "discount", ProbablyUpdated: true},
	}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		AtRisk []struct {
			Columns []struct {
				OpenReaders int
				Readers     []Reader
			}
		}
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if c := got.AtRisk[0].Columns[0]; c.OpenReaders != 2 || len(c.Readers) != 4 {
		t.Errorf("openReaders = %d of %d entries, want 2 of 4", c.OpenReaders, len(c.Readers))
	}
}
