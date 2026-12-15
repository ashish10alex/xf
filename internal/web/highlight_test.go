package web

import (
	"slices"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/project"
)

func TestSQLHighlightBackticks(t *testing.T) {
	query := strings.Join([]string{
		"SELECT",
		"    ASU.ATTR_CODE",
		"    , SUM(ASU.SUPPLY) AS SUPPLY",
		"FROM",
		"    `jlr-dl-edw.JLR_DL_EDW_PLO_RAW_ACCESS.ATTR_SUPPLY_V` AS ASU",
		"INNER JOIN `jlr-it-scanalytics-dev.z_aalex.0100_ADM_PER` AS AP",
		"    ON ASU.AVAIL_DATE BETWEEN AP.PER_IN_DATE AND AP.PER_OUT_DATE",
		"LEFT JOIN `my-proj.order.select_date_01` AS O ON 1 = 1",
	}, "\n")
	v := sqlOf(&project.Action{Kind: project.KindTable, Query: query}, false)

	want := map[int][2]string{
		5: {"sb", "`jlr-dl-edw.JLR_DL_EDW_PLO_RAW_ACCESS.ATTR_SUPPLY_V`"},
		6: {"sb", "`jlr-it-scanalytics-dev.z_aalex.0100_ADM_PER`"},
		8: {"sb", "`my-proj.order.select_date_01`"},
	}
	for line, tok := range want {
		if !slices.Contains(v.Lines[line], tok) {
			t.Errorf("line %d tokens = %q, want %q", line, v.Lines[line], tok)
		}
	}
	// Digits inside a backticked table name must not be lexed as a number.
	for _, tok := range v.Lines[6] {
		if tok[0] == "mi" {
			t.Errorf("line 6 has unexpected number token %q in %q", tok, v.Lines[6])
		}
	}
}

func TestSQLHighlightBacktickEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		sql   string
		line  int
		want  [][2]string
		avoid [2]string
	}{
		{
			name: "bigquery backslash escape",
			sql:  "SELECT `a\\`b`, `c\\\\` FROM `p.d.t`",
			line: 0,
			want: [][2]string{{"sb", "`a\\`b`"}, {"sb", "`c\\\\`"}, {"sb", "`p.d.t`"}},
		},
		{
			name: "databricks doubled backtick escape",
			sql:  "SELECT `a``b` FROM `cat`.`sch`.`0100_tbl`",
			line: 0,
			want: [][2]string{{"sb", "`a``b`"}, {"sb", "`cat`"}, {"sb", "`sch`"}, {"sb", "`0100_tbl`"}},
		},
		{
			name:  "backticks inside strings and comments stay strings and comments",
			sql:   "SELECT '`not_ident`' -- `also_comment`\n/* `block` */ SELECT 1",
			line:  0,
			want:  [][2]string{{"s1", "'`not_ident`'"}, {"c1", "-- `also_comment`"}},
			avoid: [2]string{"sb", "`not_ident`"},
		},
		{
			name: "unclosed backtick stops at newline",
			sql:  "SELECT `unclosed\nSELECT 1",
			line: 1,
			want: [][2]string{{"k", "SELECT"}, {"mi", "1"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain := strings.Split(tc.sql, "\n")
			lines := highlight("sql", tc.sql, len(plain))
			for _, tok := range tc.want {
				if !slices.Contains(lines[tc.line], tok) {
					t.Errorf("line %d tokens = %q, want %q", tc.line, lines[tc.line], tok)
				}
			}
			if tc.avoid[1] != "" && slices.Contains(lines[tc.line], tc.avoid) {
				t.Errorf("line %d tokens = %q, unexpected %q", tc.line, lines[tc.line], tc.avoid)
			}
		})
	}
}

func TestMarkdownSQLBackticks(t *testing.T) {
	src := "```sql\nSELECT * FROM `my-proj.ds.0100_tbl`\n```\n"
	out, err := renderMarkdown("README.md", src, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<span class="t-sb">` + "`my-proj.ds.0100_tbl`" + `</span>`
	if !strings.Contains(out, want) {
		t.Errorf("markdown SQL missing %s in:\n%s", want, out)
	}
}
