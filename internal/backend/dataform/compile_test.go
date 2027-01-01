package dataform

import (
	"encoding/json"
	"os"
	"path/filepath"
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

// The cases xf web's prod form is tested with too (prod-options.test.js),
// so both write and read the same options.
func TestOptionsAsThePageHasThem(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "web", "jstest", "options-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Values []struct{ Value, Written string }
		Splits []struct {
			Options string
			Args    []string // nil for options that can't be read
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases.Values) == 0 || len(cases.Splits) == 0 {
		t.Fatalf("%d values, %d splits, %v", len(cases.Values), len(cases.Splits), err)
	}
	for _, c := range cases.Values {
		arg := "--default-schema=" + c.Value
		got := JoinOptions([]string{arg})
		if got != "--default-schema="+c.Written {
			t.Errorf("%s is written %s, want %s", c.Value, got, c.Written)
		}
		if back, err := SplitOptions(got); err != nil || !slices.Equal(back, []string{arg}) {
			t.Errorf("%s reads back as %q, %v", got, back, err)
		}
	}
	for _, c := range cases.Splits {
		got, err := SplitOptions(c.Options)
		if (err != nil) != (c.Args == nil) || !slices.Equal(got, c.Args) {
			t.Errorf("%q splits into %q, %v, want %q", c.Options, got, err, c.Args)
		}
	}
}
