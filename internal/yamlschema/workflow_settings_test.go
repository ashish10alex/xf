package yamlschema

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// What these tests call accepted and refused is what `dataform compile` did
// with it (CLI 3.1.2 and 3.2.1, core 3.2.1), unless a comment says otherwise.

func workflowSettings(t *testing.T) *Schema {
	t.Helper()
	s, err := Load("workflow_settings")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWorkflowSettingsEveryKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "workflow_settings", "every_key.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, text := workflowSettings(t), string(raw)
	if got := s.Check(text); len(got) > 0 {
		t.Errorf("problems in a file that compiles: %+v", got)
	}
	// The file has every key there is, so none is left to complete, and
	// each says what it does.
	if got := s.Complete(text, len(text)); len(got) > 0 {
		t.Errorf("every_key.yaml lacks %v", workflowLabels(got))
	}
	free := []string{"vars", "defaultJobLabels", "options"} // their keys are the user's
	in, at := "", 0
	for _, line := range strings.SplitAfter(text, "\n") {
		key, _, isKey := strings.Cut(strings.TrimSpace(line), ":")
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if isKey && !strings.HasPrefix(line, "#") && (indent == 0 || !slices.Contains(free, in)) {
			if d := s.Hover(text, at+indent); d == nil || d.Key != key || d.Text == "" || d.Type == "" {
				t.Errorf("hover on %s = %+v", key, d)
			}
		}
		if isKey && strings.HasSuffix(strings.TrimSpace(line), ":") {
			in = key
		} else if indent == 0 {
			in = ""
		}
		at += len(line)
	}
}

func TestWorkflowSettingsAccepts(t *testing.T) {
	s := workflowSettings(t)
	for name, text := range map[string]string{
		"only a version":               "dataformCoreVersion: 3.2.1\n",
		"no version (a package.json)":  "defaultDataset: example\n",
		"empty version (package.json)": "dataformCoreVersion: \"\"\n",
		"quoted version":               "dataformCoreVersion: \"3.2.1\"\n",
		"prerelease":                   "dataformCoreVersion: 3.1.9-alpha.2\n",
		"location not in the list":     "defaultLocation: some-region1\n",
		"lower case location":          "defaultLocation: eu\n",
		"location no":                  "defaultLocation: no\n",
		"empty string":                 "defaultProject: \"\"\n",
		"unquoted date as a string":    "vars:\n  d: 2024-01-01\n",
		"no vars":                      "vars: {}\n",
		"vars in braces":               "vars: {a: x, b: \"1\"}\n",
		"hyphen in a suffix":           "datasetSuffix: a-b\n",
		"reservation none":             "defaultReservation: none\n",
		"reservation by name":          "defaultReservation: etl\n",
		"boolean in quotes":            "disableAssertions: \"true\"\n",
		"boolean yes":                  "disableAssertions: yes\n",
		"boolean 1":                    "disableAssertions: 1\n",
		"lineage off":                  "lineage:\n  enabled: false\n",
		"lineage in quotes":            "lineage:\n  enabled: \"yes\"\n",
		"lineage empty":                "lineage: {}\n",
		"no labels":                    "defaultJobLabels: {}\n",
		"negative label":               "defaultJobLabels:\n  n: -1\n",
		"labels near reserved ones":    "defaultJobLabels:\n  original: a\n  dataform: a\n  gcp: a\n",
		"longest label":                "defaultJobLabels:\n  " + strings.Repeat("a", 63) + ": " + strings.Repeat("b", 63) + "\n",
		"iceberg empty":                "defaultIcebergConfig: {}\n",
		"lakehouse empty":              "defaultLakehouseConfig: {}\n",
		"notebook empty":               "defaultNotebookRuntimeOptions: {}\n",
		"snapshot in the bucket":       "defaultNotebookRuntimeOptions:\n  outputBucket: gs://b\n  repositorySnapshotDestination: {}\n",
		"snapshot without a bucket":    "defaultNotebookRuntimeOptions:\n  repositorySnapshotDestination:\n    repositorySnapshotUri: gs://b/s\n",
		"extension without a mode":     "extension:\n  name: x\n",
		"extension mode by name":       "extension:\n  name: x\n  compilationMode: PROLOGUE\n",
	} {
		if got := s.Check(text); len(got) > 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestWorkflowSettingsRefuses(t *testing.T) {
	s := workflowSettings(t)
	label := func(l string) string { return "defaultJobLabels:\n  " + l + "\n" }
	for _, tt := range []struct {
		name, text string
		line       int
		mark       string // what is marked, "" when only the line matters
	}{
		{"unknown key", "defaultDataset: a\nnotAKey: x\n", 1, "notAKey"},
		{"snake case key", "default_project: x\n", 0, "default_project"},
		{"legacy dataform.json key", "defaultSchema: x\n", 0, "defaultSchema"},
		{"number for a string", "defaultProject: 123\n", 0, "123"},
		{"boolean for a string", "defaultProject: true\n", 0, "true"},
		{"list for a string", "defaultProject: [a]\n", 0, ""},
		{"map for a string", "defaultProject: {a: b}\n", 0, ""},
		{"key without a value", "defaultDataset: a\ndefaultProject:\n", 1, ""},
		{"boolean without a value", "disableAssertions:\n", 0, ""},
		{"key twice", "defaultProject: a\ndefaultProject: b\n", 1, "defaultProject"},

		{"version range", "dataformCoreVersion: ^3.2.0\n", 0, "^3.2.0"},
		{"version tag", "dataformCoreVersion: latest\n", 0, "latest"},
		{"version of two parts", "dataformCoreVersion: 3.2\n", 0, "3.2"},
		{"version of one part", "dataformCoreVersion: 3\n", 0, "3"},
		{"version with a v", "dataformCoreVersion: v3.2.1\n", 0, "v3.2.1"},
		{"version with build metadata", "dataformCoreVersion: 3.2.1+build\n", 0, "3.2.1+build"},
		{"version with a leading zero", "dataformCoreVersion: 3.02.1\n", 0, "3.02.1"},
		{"version before 3", "dataformCoreVersion: 2.9.0\n", 0, "2.9.0"},

		{"number var", "vars:\n  a: x\n  n: 1\n", 2, "1"},
		{"decimal var", "vars:\n  n: 1.5\n", 1, "1.5"},
		{"boolean var", "vars:\n  b: true\n", 1, "true"},
		{"empty var", "vars:\n  n:\n", 1, ""},
		{"list var", "vars:\n  l: [a, b]\n", 1, ""},
		{"map var", "vars:\n  m: {a: b}\n", 1, ""},
		{"vars without a value", "vars:\n", 0, ""},
		{"vars as a list", "vars: [a]\n", 0, ""},
		{"vars as a string", "vars: a\n", 0, "a"},

		{"lineage as a boolean", "lineage: true\n", 0, "true"},
		{"unknown lineage key", "lineage:\n  on: true\n", 1, "on"},
		{"lineage enabled without a value", "lineage:\n  enabled:\n", 1, ""},

		{"upper case label", label("Team: data"), 1, "Team"},
		{"upper case label value", label("team: Data"), 1, "Data"},
		{"space in a label value", label("team: a b"), 1, "a b"},
		{"decimal label value", label("n: 1.5"), 1, "1.5"},
		{"empty label value", label("team:"), 1, ""},
		{"list label value", label("team: [a]"), 1, ""},
		{"reserved label prefix", label("goog-x: a"), 1, "goog-x"},
		{"reserved label", label("origin: a"), 1, "origin"},
		{"long label", label(strings.Repeat("a", 64) + ": a"), 1, strings.Repeat("a", 64)},
		{"long label value", label("a: " + strings.Repeat("b", 64)), 1, strings.Repeat("b", 64)},
		{"labels as a list", "defaultJobLabels: [a]\n", 0, ""},

		{"unknown iceberg key", "defaultIcebergConfig:\n  bucket: b\n", 1, "bucket"},
		{"number for a bucket", "defaultIcebergConfig:\n  bucketName: 1\n", 1, "1"},
		{"unknown lakehouse key", "defaultLakehouseConfig:\n  x: c\n", 1, "x"},
		{"lakehouse as a string", "defaultLakehouseConfig: c\n", 0, "c"},
		{"unknown notebook key", "defaultNotebookRuntimeOptions:\n  bucket: gs://b\n", 1, "bucket"},
		{"snapshot with nowhere to go", "defaultNotebookRuntimeOptions:\n  repositorySnapshotDestination: {}\n", 1, ""},
		{"unknown snapshot key", "defaultNotebookRuntimeOptions:\n  outputBucket: gs://b\n  repositorySnapshotDestination:\n    uri: x\n", 3, "uri"},
		{"unknown extension key", "extension:\n  nam: x\n", 1, "nam"},
		{"number for an extension's name", "extension:\n  name: 5\n", 1, "5"},
		{"number for an extension's option", "extension:\n  name: x\n  options:\n    a: 1\n", 3, "1"},
	} {
		got := s.Check(tt.text)
		if len(got) != 1 {
			t.Errorf("%s: %d problems, want 1: %+v", tt.name, len(got), got)
			continue
		}
		p := got[0]
		if p.Line != tt.line || p.Severity != "error" || p.Message == "" {
			t.Errorf("%s: %+v, want an error on line %d", tt.name, p, tt.line)
			continue
		}
		line := utf16.Encode([]rune(strings.Split(tt.text, "\n")[p.Line]))
		if tt.mark == "" {
			continue // a value that isn't there may be marked past the line's end
		}
		if p.Start < 0 || p.Start > p.End || p.End > len(line) {
			t.Errorf("%s: columns %d to %d of a line of %d", tt.name, p.Start, p.End, len(line))
		} else if marked := string(utf16.Decode(line[p.Start:p.End])); marked != tt.mark {
			t.Errorf("%s: marks %q, want %q", tt.name, marked, tt.mark)
		}
	}
}

func TestWorkflowSettingsComplete(t *testing.T) {
	s := workflowSettings(t)
	for _, tt := range []struct {
		name, text string // the cursor is at |
		want, not  []string
	}{
		{"keys", "|", []string{"defaultProject", "dataformCoreVersion", "vars", "defaultJobLabels", "extension"}, []string{"enabled", "warehouse"}},
		{"keys it lacks", "defaultProject: a\n|", []string{"defaultDataset"}, []string{"defaultProject"}},
		{"locations", "defaultLocation: |", []string{"US", "EU", "europe-west2", "us-central1", "asia-southeast3"}, nil},
		{"a boolean", "disableAssertions: |", []string{"true", "false"}, nil},
		{"reservation", "defaultReservation: |", []string{"none"}, nil},
		{"string without values", "defaultProject: |", nil, []string{"true", "false", "0"}},
		{"lineage", "lineage:\n  |", []string{"enabled"}, []string{"defaultProject"}},
		{"iceberg", "defaultIcebergConfig:\n  bucketName: b\n  |", []string{"tableFolderRoot", "tableFolderSubpath", "connection"}, []string{"bucketName"}},
		{"lakehouse", "defaultLakehouseConfig:\n  |", []string{"catalog", "namespace"}, nil},
		{"notebook", "defaultNotebookRuntimeOptions:\n  |", []string{"outputBucket", "runtimeTemplateName", "repositorySnapshotDestination"}, nil},
		{"snapshot", "defaultNotebookRuntimeOptions:\n  repositorySnapshotDestination:\n    |", []string{"repositorySnapshotUri"}, []string{"outputBucket"}},
		{"extension mode", "extension:\n  compilationMode: |", []string{"1", "2"}, nil},
	} {
		at := strings.Index(tt.text, "|")
		got := workflowLabels(s.Complete(tt.text[:at]+tt.text[at+1:], at))
		for _, w := range tt.want {
			if i := slices.Index(got, w); i < 0 || slices.Contains(got[i+1:], w) {
				t.Errorf("%s: want %q offered once in %v", tt.name, w, got)
			}
		}
		for _, w := range tt.not {
			if slices.Contains(got, w) {
				t.Errorf("%s: %q offered in %v", tt.name, w, got)
			}
		}
	}
}

// Every key has a sentence to show, also those deep in an object.
func TestWorkflowSettingsDocs(t *testing.T) {
	s := workflowSettings(t)
	for _, under := range []string{"", "lineage:\n  ", "defaultIcebergConfig:\n  ", "defaultLakehouseConfig:\n  ",
		"defaultNotebookRuntimeOptions:\n  ", "defaultNotebookRuntimeOptions:\n  repositorySnapshotDestination:\n    ", "extension:\n  "} {
		items := s.Complete(under, len(under))
		if len(items) == 0 {
			t.Errorf("no keys under %q", under)
		}
		for _, it := range items {
			if it.Kind != "key" || !strings.HasSuffix(it.Doc, ".") {
				t.Errorf("under %q: %+v", under, it)
			}
		}
	}
}

func workflowLabels(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Label
	}
	return out
}
