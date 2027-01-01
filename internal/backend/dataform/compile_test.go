package dataform

import (
	"slices"
	"testing"
)

func TestSplitOptions(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"--schema-suffix=ashish", []string{"--schema-suffix=ashish"}},
		{"  --schema-suffix=ashish   --vars=env=dev ", []string{"--schema-suffix=ashish", "--vars=env=dev"}},
		{`--vars="label=a b" --table-prefix='x y'`, []string{"--vars=label=a b", "--table-prefix=x y"}},
		{`--vars=""`, []string{"--vars="}},
	} {
		got, err := SplitOptions(c.in)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("SplitOptions(%q) = %q, %v", c.in, got, err)
		}
	}
	if _, err := SplitOptions(`--vars="a`); err == nil {
		t.Error("an unclosed quote is an error")
	}
}

func TestJoinOptionsReadsBack(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--default-database=acme-prod", "--vars=a=1,b=2"}, "--default-database=acme-prod --vars=a=1,b=2"},
		{[]string{"--vars=who=it is"}, `--vars="who=it is"`},
		{[]string{`--vars=who="me"`}, `--vars='who="me"'`},
		{[]string{`--vars=who=it's "me"`, "--schema-suffix=x"}, `--vars="who=it's "'"'"me"'"'"" --schema-suffix=x`},
		{[]string{"--default-database", "", "a b"}, `--default-database "" "a b"`},
	} {
		got := JoinOptions(c.args)
		if got != c.want {
			t.Errorf("JoinOptions(%q) = %s, want %s", c.args, got, c.want)
		}
		if back, err := SplitOptions(got); err != nil || !slices.Equal(back, c.args) {
			t.Errorf("%s reads back as %q, %v, want %q", got, back, err, c.args)
		}
	}
}
