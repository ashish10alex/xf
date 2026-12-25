package lineage

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMaskSQL(t *testing.T) {
	for _, tc := range []struct{ name, sql, want string }{
		{"strings and numbers", `SELECT a FROM t WHERE email = 'jo@acme.com' AND id IN (12, 3.5, 1e9, 0xFF)`, "SELECT a FROM t WHERE email = ? AND id IN (?, ?, ?, ?)"},
		{"double quoted and triple quoted", `SELECT "jo" , """a 'b' c""", r'\d+' FROM t`, "SELECT ? , ?, ? FROM t"},
		{"comments", "SELECT a -- for jo@acme.com\n/* card 4111 */ , b # 42\nFROM t", "SELECT a , b FROM t"},
		{"names keep their digits", "SELECT col_2, x1 FROM `acme-prod-2611.marts.orders_2024`", "SELECT col_2, x1 FROM `acme-prod-2611.marts.orders_2024`"},
		{"escaped quote", `SELECT a FROM t WHERE n = 'O\'Neil' AND b = 'x'`, "SELECT a FROM t WHERE n = ? AND b = ?"},
		{"escaped quote in a raw string", `SELECT r'O\'Neil', 'secret' FROM t WHERE x = "s2"`, "SELECT ?, ? FROM t WHERE x = ?"},
		{"raw and bytes prefixes", `SELECT rb'a\'b', BR"c\"d", r'''e\'''f''', b"""g\"""h""", 'z' FROM t`, "SELECT ?, ?, ?, ?, ? FROM t"},
		{"escaped backslash ends the string", `SELECT 'a\\', b FROM t WHERE c = 'd'`, "SELECT ?, b FROM t WHERE c = ?"},
		{"escaped backtick in a name", "SELECT `a\\`b`, 'secret', 42 FROM `t`", "SELECT `a\\`b`, ?, ? FROM `t`"},
		{"quotes and comments inside a name", "SELECT `it's -- 7`, 'secret' FROM t", "SELECT `it's -- 7`, ? FROM t"},
		{"unclosed string", "SELECT a, 'secret FROM t", "SELECT a, ?"},
		{"unclosed name", "SELECT a, `b 'secret' 42", "SELECT a,"},
		{"unclosed comment", "SELECT a /* secret 42", "SELECT a"},
		{"backslash at the end", `SELECT 'a\`, "SELECT ?"},
		{"unquoted project with digits", "SELECT a FROM acme-prod-2611.marts.orders", "SELECT a FROM acme-prod-?.marts.orders"},
		{"numbers", "SELECT -1.5e-7, .25, 1.0E+3, x.2024_a FROM t LIMIT 10", "SELECT -?-?, .?, ?+?, x.? FROM t LIMIT ?"},
		{"control and format characters", "SELECT a\x00\x1b[31m, \u202eb\u200b,\r\n\tc FROM t", "SELECT a[?, b, c FROM t"},
		{"text beyond ASCII", "SELECT `größe`, 'Zoë' AS né FROM t", "SELECT `größe`, ? AS né FROM t"},
		{"comment ended by a carriage return", "SELECT a -- c\rWHERE b = '''x\nsecret''' AND c = 'jo@acme.com'", "SELECT a WHERE b = ? AND c = ?"},
		{"invalid UTF-8 after a backslash", "SELECT '\\\xff', 'secret' FROM t", "SELECT ?, ? FROM t"},
		{"exponent right after the point", "SELECT 1.e42, 2.E+308, 3.e-7 FROM `t`", "SELECT ?, ?+?, ?-? FROM `t`"},
		{"dataset after a project with digits", "SELECT a FROM acme-2611.events.e", "SELECT a FROM acme-?.events.e"},
		{"invalid UTF-8", "SELECT a\xff, 'b\xfe' FROM t", "SELECT a, ? FROM t"},
	} {
		if got := maskSQL(tc.sql); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestExcerptSQL(t *testing.T) {
	filler := strings.Repeat("some_column, ", 60)
	sql := "SELECT " + filler + "COALESCE(promo_code, 'none') AS promo, " + filler + "last_one FROM t"

	sql = maskSQL(sql)
	got := excerptSQL(sql, "promo_code", "t")
	if !strings.Contains(got, "COALESCE(promo_code, ?) AS promo") {
		t.Errorf("excerpt misses the column's use: %q", got)
	}
	if !strings.HasPrefix(got, "…some_column") || !strings.HasSuffix(got, "…") {
		t.Errorf("excerpt isn't cut between words and marked at both ends: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > maxExcerptRunes+2 {
		t.Errorf("excerpt is %d runes", n)
	}
	if got := excerptSQL(sql, "last_one"); !strings.HasSuffix(got, "last_one FROM t") {
		t.Errorf("excerpt at the end: %q", got)
	}
	if got := excerptSQL(sql, "absent"); !strings.HasPrefix(got, "SELECT some_column") {
		t.Errorf("a column it doesn't name should give its start: %q", got)
	}
	if got := excerptSQL("SELECT address.zip FROM t", "address.zip"); got != "SELECT address.zip FROM t" {
		t.Errorf("short SQL should be whole: %q", got)
	}
	wide := strings.Repeat("`größe`, ", 60)
	got = excerptSQL("SELECT "+wide+"promo_code, "+wide+"z FROM t", "promo_code")
	if !strings.Contains(got, "promo_code") || !utf8.ValidString(got) {
		t.Errorf("excerpt after multi-byte names: %q", got)
	}
}
