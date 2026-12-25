package impact

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/lineage"
)

func samplePipelineReport() *Report {
	return &Report{
		Comparison: &Comparison{
			HeadRef:   "fix_opstrat",
			BaseRef:   "origin/develop",
			MergeBase: "eb92ff7a1b2c",
			HeadLabel: "working tree",
		},
		ChangedCount: 5,
		Against:      []string{"jlr-it-scanalytics-prod"},
		DryRunIn:     "jlr-it-scanalytics-dev",
		CheckedAt:    time.Date(2026, 12, 16, 10, 26, 0, 0, time.UTC),
		AtRisk: []Table{
			{
				Table:       "jlr-it-scanalytics-prod.opstrat_access.0500_OPSTRAT",
				Type:        "table",
				RenamedFrom: "jlr-it-scanalytics-prod.opstrat.0500_OPSTRAT",
				FromOld:     true,
				Added:       []string{"CALENDARISED_VOLUME"},
				Columns: []Column{{
					Column: "CALENDERIZED_VOLUME",
					Change: ColumnChange{Kind: Dropped},
				}},
			},
			{
				Table:     "jlr-it-scanalytics-prod.opstrat.0500_OPSTRAT",
				Type:      "table",
				Deleted:   true,
				RenamedTo: "jlr-it-scanalytics-prod.opstrat_access.0500_OPSTRAT",
				Readers: []Reader{{
					Table:          "mmalneni@jaguarlandrover.com",
					DependencyType: lineage.TableOnly,
					Consumer: &lineage.Consumer{
						User:    "mmalneni@jaguarlandrover.com",
						Queries: 16,
						Days:    14,
					},
				}},
			},
		},
		Safe: []Table{
			{Table: "jlr-it-scanalytics-prod.opstrat.0200_OPSTRAT", Type: "table"},
			{Table: "jlr-it-scanalytics-prod.opstrat.0250_OPSTRAT", Type: "table"},
			{Table: "jlr-it-scanalytics-prod.opstrat.0300_OPSTRAT", Type: "table", Added: []string{"OPSTRAT_ID"}},
		},
		Unchecked: []Unchecked{{
			Table:  "jlr-it-scanalytics-prod.opstrat_access.0505_OPSTRAT_METADATA",
			Reason: "operation: a dry run of a script has no schema",
		}},
		Coverage: &Coverage{
			Lineage:        &LineageCoverage{Source: "dataplex", Projects: []string{"jlr-it-scanalytics-prod"}, Status: "ok"},
			QueryHistory:   &QueryHistoryCoverage{Projects: []string{"jlr-it-scanalytics-prod"}, Days: 14, Status: "ok"},
			Views:          &ViewsCoverage{Projects: []string{"jlr-it-scanalytics-prod"}, Status: "ok"},
			ProjectReaders: &ProjectReadersCoverage{Candidates: 0, Verified: 0},
			Limits:         []string{"non-BigQuery consumers"},
		},
	}
}

func TestBuildPipelineMatchesReportCountsAndCoverage(t *testing.T) {
	r := samplePipelineReport()
	l := BuildLedger(r)
	steps := BuildPipeline(r, l)
	if len(steps) != 4 {
		t.Fatalf("got %d steps, want 4", len(steps))
	}

	s1, s2, s3, s4 := steps[0], steps[1], steps[2], steps[3]
	if s1.ID != "diff" || s1.Stat != "5 models touched" || !strings.Contains(s1.BodyMD, "`fix_opstrat`") || !strings.Contains(s1.BodyMD, "`eb92ff7`") {
		t.Errorf("step 1 = %+v", s1)
	}
	if s2.ID != "schema" || s2.Stat != "4 diffed · 1 script" || !strings.Contains(s2.BodyMD, "`jlr-it-scanalytics-prod`") {
		t.Errorf("step 2 = %+v", s2)
	}
	if s3.ID != "readers" || s3.Stat != "1 model · 4 sources" || s3.Badge != "1 model checked · 1 reader" {
		t.Errorf("step 3 = %+v", s3)
	}
	if len(s3.NotCovered) != 1 || s3.NotCovered[0] != "non-BigQuery consumers" {
		t.Errorf("step 3 notCovered = %v", s3.NotCovered)
	}
	if s4.ID != "verdict" || s4.Tone != "warn" || !strings.Contains(s4.Stat, "1 review") || !strings.Contains(s4.Stat, "3 ok") {
		t.Errorf("step 4 = %+v", s4)
	}
}

func TestBuildPipelineSkipsReadersWhenAllModelsSafe(t *testing.T) {
	r := &Report{
		Comparison: &Comparison{HeadRef: "feat/safe", BaseRef: "origin/main", MergeBase: "1234567890", HeadLabel: "working tree"},
		Against:    []string{"acme-prod"},
		Safe: []Table{
			{Table: "acme-prod.marts.a", Type: "table"},
			{Table: "acme-prod.marts.b", Type: "view"},
		},
		Coverage: &Coverage{
			Lineage: &LineageCoverage{Source: "dataplex", Status: "skipped"},
		},
	}
	steps := BuildPipeline(r, BuildLedger(r))
	if len(steps) != 4 {
		t.Fatalf("got %d steps, want 4", len(steps))
	}
	if steps[2].Stat != "Skipped · no drops" || steps[2].Tone != "muted" {
		t.Errorf("step 3 = %+v", steps[2])
	}
	if steps[3].Tone != "ok" || steps[3].Stat != "2 ok" {
		t.Errorf("step 4 = %+v", steps[3])
	}
}

func TestPageDataIncludesPipeline(t *testing.T) {
	d := pageData(samplePipelineReport())
	if len(d.Pipeline) != 4 {
		t.Fatalf("pipeline len = %d, want 4", len(d.Pipeline))
	}
	if !strings.Contains(d.Pipeline[0].BodyHTML, "<code>fix_<wbr>opstrat</code>") {
		t.Errorf("step 1 BodyHTML = %q", d.Pipeline[0].BodyHTML)
	}
	if d.Pipeline[2].Badge != "1 model checked · 1 reader" {
		t.Errorf("step 3 badge = %q", d.Pipeline[2].Badge)
	}
}

func TestFormatTextVerboseShowsPipelineAndPreservesFullCountsWithAttention(t *testing.T) {
	r := samplePipelineReport()
	plainOut := Text(r, false, false)
	if strings.Contains(plainOut, "How this report was generated:") {
		t.Fatalf("non-verbose output should not include pipeline section:\n%s", plainOut)
	}

	verboseOut := FormatText(r, TextOptions{Color: false, Attention: true, Verbose: true})
	for _, want := range []string{
		"How this report was generated:",
		"1. Diff & compile",
		"5 models touched",
		"2. Dry-run vs prod",
		"4 diffed · 1 script",
		"3. Reader lookup",
		"1 model · 4 sources",
		"Dataplex 30d: 0 readers",
		"Query history 14d: 1 external",
		"Not covered: non-BigQuery consumers",
		"4. Classify risk",
		"1 review · 1 not checked · 3 ok",
		"Not shown: 3 more models",
	} {
		if !strings.Contains(verboseOut, want) {
			t.Errorf("missing %q in verbose output:\n%s", want, verboseOut)
		}
	}

	coloured := FormatText(r, TextOptions{Color: true, Verbose: true})
	if !strings.Contains(coloured, "\x1b[1mHow this report was generated:\x1b[0m") {
		t.Errorf("expected ANSI bold heading in coloured verbose output:\n%q", coloured)
	}
}

func TestPipelineNamesReadersFromLineage(t *testing.T) {
	for _, tc := range []struct {
		cov         ProjectReadersCoverage
		has, hasNot string
	}{
		{ProjectReadersCoverage{}, "Repo DAG: checked", "Repo readers from lineage"},
		{ProjectReadersCoverage{FromLineage: 3}, "Repo readers from lineage: 3", "Repo DAG: checked"},
		{ProjectReadersCoverage{FromLineage: 1, Candidates: 2, Verified: 2}, "Repo dry-run verify: 2/2", "Repo DAG: checked"},
	} {
		r := samplePipelineReport()
		r.Coverage.ProjectReaders = &tc.cov
		got := fmt.Sprintf("%+v", BuildPipeline(r, BuildLedger(r)))
		if !strings.Contains(got, tc.has) || strings.Contains(got, tc.hasNot) {
			t.Errorf("%+v: want %q and not %q in %s", tc.cov, tc.has, tc.hasNot, got)
		}
	}
}
