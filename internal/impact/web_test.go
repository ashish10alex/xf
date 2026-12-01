package impact

import (
	"strings"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/lineage"
)

func TestPageDataDrawsTheLedger(t *testing.T) {
	r := &Report{
		Comparison: &Comparison{HeadRef: "feat/x", BaseRef: "origin/main", MergeBase: "52863aa0c1", HeadLabel: "working tree"},
		Against:    []string{"p"},
		CheckedAt:  time.Date(2026, 10, 15, 9, 30, 0, 0, time.Local),
		AtRisk: []Table{{Table: "p.marts.orders", Type: "table", Columns: []Column{{
			Column: "discount", Change: ColumnChange{Kind: Dropped},
			Readers: []Reader{{Table: "p.fin.<margins>", Column: "discount", DependencyType: lineage.ExactCopy}},
		}}}},
		Safe: []Table{{Table: "p.marts.daily", Type: "view", Columns: []Column{}}},
	}
	d := pageData(r)
	if d.Verdict != "fix" || d.Summary != "1 to fix before merging." {
		t.Errorf("verdict %q, summary %q", d.Verdict, d.Summary)
	}
	if len(d.Rows) != 2 {
		t.Fatalf("rows %+v", d.Rows)
	}
	fix, ok := d.Rows[0], d.Rows[1]
	if fix.Number != 1 || fix.Class != "fix" || fix.Label != "Fix" || fix.Model != "<code>orders</code>" || !strings.Contains(fix.Changed, "drops <code>discount</code>") {
		t.Errorf("row 1 %+v", fix)
	}
	// A reader still to fix, its name escaped.
	wantCell := webCell{
		HTML:       "<code>fin.<wbr>&lt;margins&gt;</code> · exact copy · outside the project",
		ToFix:      true,
		Kind:       "reader",
		TargetHTML: "fin.<wbr>&lt;margins&gt;",
		Link:       "exact copy",
		NoteHTML:   "outside the project",
	}
	if len(fix.Affected) != 1 || fix.Affected[0] != wantCell {
		t.Errorf("row 1 affected %+v, want %+v", fix.Affected, wantCell)
	}
	if wantCh := []webChange{{Verb: "drops", Label: "Drops", HTML: "<code>discount</code>"}}; len(fix.Changes) != 1 || fix.Changes[0] != wantCh[0] {
		t.Errorf("row 1 changes %+v, want %+v", fix.Changes, wantCh)
	}
	if ok.Class != "ok" || ok.Label != "OK" || len(ok.Affected) != 1 || !ok.Affected[0].None || ok.Affected[0].Kind != "none" {
		t.Errorf("row 2 %+v", ok)
	}
	// The reader cites its row.
	if d.ReadersTotal != 1 || len(d.Readers) != 1 || d.Readers[0].Row != 1 || d.Readers[0].Of != "<code>orders</code>" {
		t.Errorf("readers %d %+v", d.ReadersTotal, d.Readers)
	}
}

func TestPageDataExplainsWhatWasCompared(t *testing.T) {
	cmp := &Comparison{HeadRef: "feat/x", BaseRef: "origin/develop", MergeBase: "52863aa0c1", HeadLabel: "working tree"}
	safe := []Table{{Table: "p.marts.daily", Type: "view", Columns: []Column{}}, {Table: "p.marts.weekly", Type: "table", Columns: []Column{}}}
	for name, c := range map[string]struct {
		r    *Report
		want string
	}{
		"one dataset": {&Report{Comparison: cmp, Against: []string{"p"}, Safe: safe},
			"The models came from <code>feat/x</code> diffed against <code>develop</code>, and their new columns were checked against the live tables in <code>p</code>."},
		"default targets": {&Report{Comparison: cmp, Against: []string{"p"}, Safe: safe, Unset: "prodCompilerOptions"},
			"The models came from <code>feat/x</code> diffed against <code>develop</code>, and their new columns were checked against the default target tables in <code>p</code>."},
		"two projects": {&Report{Comparison: &Comparison{HeadRef: "feat", BaseRef: "main", HeadLabel: "pushed commit abc1234"}, Against: []string{"p", "q"},
			Safe: []Table{{Table: "p.a.t", Type: "table", Columns: []Column{}}, {Table: "q.b.u", Type: "table", Columns: []Column{}}}},
			"The models came from the pushed <code>feat</code> diffed against <code>main</code>, and their new columns were checked against the live tables in <code>p</code>, <code>q</code>."},
		"no projects known": {&Report{Comparison: cmp, Safe: safe},
			"The models came from <code>feat/x</code> diffed against <code>develop</code>, and their new columns were checked against the live tables in BigQuery."},
		"nothing changed": {&Report{Comparison: cmp, Against: []string{"p"}}, ""},
	} {
		if got := pageData(c.r).Explain; got != c.want {
			t.Errorf("%s: %q\nwant %q", name, got, c.want)
		}
	}
}

func TestPageDataWithNothingChanged(t *testing.T) {
	if d := pageData(&Report{}); d.Verdict != "ok" || len(d.Rows) != 0 {
		t.Errorf("%+v", d)
	}
}

func TestInlineHTML(t *testing.T) {
	for md, want := range map[string]string{
		"drops `a`, `b`":                        "drops <code>a</code>, <code>b</code>",
		"**`r` · derived**":                     "<strong><code>r</code> · derived</strong>",
		"+2 more in *Every reader*":             "+2 more in <em>Every reader</em>",
		"No access \\| denied <script>":         "No access | denied &lt;script&gt;",
		`"Already changed on ` + "`main`" + `"`: "&#34;Already changed on <code>main</code>&#34;",
	} {
		if got := string(inlineHTML(md)); got != want {
			t.Errorf("inlineHTML(%q) = %q, want %q", md, got, want)
		}
	}
}

func TestPageDataStructuredOnBaseSQLFallbackAndPassThrough(t *testing.T) {
	r := &Report{
		Comparison: &Comparison{HeadRef: "feat/y", BaseRef: "origin/develop", MergeBase: "abc1234", HeadLabel: "working tree"},
		Against:    []string{"p"},
		AtRisk: []Table{{
			Table:      "p.whs.0100_INVENTORY_AVAIL_TO_WHS",
			Type:       "incremental",
			SchemaFrom: SchemaFromSQL,
			Columns: []Column{{
				Column: "DWELLGRT15",
				Change: ColumnChange{
					Kind:          Dropped,
					OnBase:        true,
					BreaksRun:     BreaksRunTable,
					BaseBreaksRun: BreaksRunTable,
				},
				Readers: []Reader{
					{Table: "p.whs_projector_access.0500_AVAILABLE_2_RETAIL", Column: "DWELLGRT15", DependencyType: lineage.ExactCopy, FilePath: "definitions/r1.sqlx", PassThrough: true},
					{Table: "p.whs_projector_access.0500_INV_AVAIL_TO_WHS", Column: "DWELLGRT15", DependencyType: lineage.ExactCopy, FilePath: "definitions/r2.sqlx"},
					{Table: "p.whs.0200_STKCVR_WHSNODES_WHSPRJ", DependencyType: lineage.TableOnly, FilePath: "definitions/r3.sqlx"},
				},
			}},
		}},
	}
	d := pageData(r)
	if len(d.Rows) != 1 {
		t.Fatalf("rows %+v", d.Rows)
	}
	row := d.Rows[0]
	if row.Class != "low" || row.Label != "Low" {
		t.Errorf("row style %s/%s, want low/Low", row.Class, row.Label)
	}
	wantCh := webChange{Verb: "drops", Label: "Drops", HTML: "<code>DWELLGRT15</code>", OnBase: "origin/develop", Muted: true}
	if len(row.Changes) != 1 || row.Changes[0] != wantCh {
		t.Errorf("changes = %+v, want [%+v]", row.Changes, wantCh)
	}
	if wantNote := "Types not checked — BigQuery denied the dry run"; row.SchemaNote != wantNote {
		t.Errorf("schemaNote = %q, want %q", row.SchemaNote, wantNote)
	}
	if len(row.Affected) != 4 {
		t.Fatalf("affected len = %d: %+v", len(row.Affected), row.Affected)
	}
	own := row.Affected[0]
	if own.Kind != "ownRun" || own.ToFix || own.Tone != "muted" || own.Badge != "fails · as on origin/develop" || own.TargetHTML != "Own incremental run" {
		t.Errorf("ownRun = %+v", own)
	}
	if !strings.Contains(own.NoteHTML, "<code>DWELLGRT15</code>") || strings.Contains(own.NoteHTML, " · ") {
		t.Errorf("ownRun NoteHTML = %q", own.NoteHTML)
	}
	pt := row.Affected[1]
	if pt.Kind != "reader" || pt.ToFix || pt.Tone != "muted" || !pt.PassThrough || pt.Link != "exact copy" || pt.NoteHTML != "not changed here" {
		t.Errorf("pass-through reader = %+v", pt)
	}
	for i, a := range row.Affected[1:] {
		if a.ToFix {
			t.Errorf("OnBase reader[%d] should not be ToFix: %+v", i, a)
		}
	}
}

func TestPageDataStructuredMixedActionableAndOnBaseReaders(t *testing.T) {
	r := &Report{
		Comparison: &Comparison{HeadRef: "feat/z", BaseRef: "origin/main", MergeBase: "abc1234", HeadLabel: "working tree"},
		AtRisk: []Table{{
			Table: "p.marts.orders",
			Type:  "incremental",
			Columns: []Column{
				{
					Column: "amount",
					Change: ColumnChange{Kind: Dropped, BreaksRun: BreaksRunUniqueKey},
					Readers: []Reader{
						{Table: "p.marts.breaking", Column: "amount", DependencyType: lineage.ExactCopy, FilePath: "definitions/b.sqlx", Checked: CheckedReads},
						{Table: "p.marts.clear", Column: "amount", DependencyType: lineage.Other, FilePath: "definitions/c.sqlx", ChangedOnBranch: true, Checked: CheckedClear},
					},
				},
				{
					Column: "old_col",
					Change: ColumnChange{Kind: Dropped, OnBase: true},
					Readers: []Reader{
						{Table: "p.marts.base_only", Column: "old_col", DependencyType: lineage.ExactCopy, FilePath: "definitions/o.sqlx"},
					},
				},
			},
		}},
	}
	d := pageData(r)
	if len(d.Rows) != 1 {
		t.Fatalf("rows %+v", d.Rows)
	}
	row := d.Rows[0]
	if len(row.Changes) != 2 || row.Changes[0].OnBase != "" || row.Changes[1].OnBase != "origin/main" || !row.Changes[1].Muted {
		t.Errorf("changes = %+v", row.Changes)
	}
	// ownRun + 3 readers (breaking first as actionable ToFix, then clear & base_only)
	if len(row.Affected) != 4 {
		t.Fatalf("affected = %+v", row.Affected)
	}
	if row.Affected[0].Kind != "ownRun" || !row.Affected[0].ToFix || row.Affected[0].Tone != "error" || row.Affected[0].Badge != "fails every time" {
		t.Errorf("ownRun = %+v", row.Affected[0])
	}
	if row.Affected[1].TargetHTML != "breaking" || !row.Affected[1].ToFix || row.Affected[1].Tone != "error" || row.Affected[1].ColumnsHTML != "<code>amount</code>" {
		t.Errorf("breaking reader = %+v", row.Affected[1])
	}
	byTarget := map[string]webCell{}
	for _, a := range row.Affected[1:] {
		byTarget[a.TargetHTML] = a
	}
	if c := byTarget["clear"]; c.ToFix || c.Tone != "ok" {
		t.Errorf("clear reader = %+v", c)
	}
	if o := byTarget["base_<wbr>only"]; o.ToFix || o.Tone != "muted" {
		t.Errorf("base_only reader = %+v", o)
	}
}
