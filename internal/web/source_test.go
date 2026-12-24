package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/session"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// newSourceTest serves testGraph's project from a temporary root holding
// files, by path relative to the root.
func newSourceTest(t *testing.T, files map[string]string) (string, *httptest.Server, *http.Client) {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(testGraph())})
	return root, ts, c
}

// postStatus posts body and decodes the answer into v whatever its status,
// which it returns.
func postStatus(t *testing.T, c *http.Client, u string, body, v any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	res, err := c.Post(u, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if v != nil && res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusBadRequest {
		if err := json.NewDecoder(res.Body).Decode(v); err != nil {
			t.Fatal(err)
		}
	}
	return res.StatusCode
}

func getStatus(t *testing.T, c *http.Client, u string) int {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSourceSave(t *testing.T) {
	root, ts, c := newSourceTest(t, map[string]string{"definitions/orders.sqlx": "config { type: \"table\" }\nSELECT 1\n"})
	path := filepath.Join(root, "definitions", "orders.sqlx")

	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx", &v)
	if v.Text != "config { type: \"table\" }\nSELECT 1\n" || v.Lang != "sqlx" || v.ReadOnly != "" || v.Hash == "" {
		t.Fatalf("source = %+v", v)
	}

	var saved sourceView
	postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "SELECT 2\n", "hash": v.Hash}, &saved)
	if got := readFile(t, path); got != "SELECT 2\n" {
		t.Fatalf("file = %q", got)
	}
	if saved.Hash == v.Hash || saved.Text != "SELECT 2\n" {
		t.Fatalf("saved = %+v", saved)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
			t.Errorf("mode = %v, want 0640 kept", fi.Mode().Perm())
		}
	}

	// A save from the text loaded before is refused: the file changed.
	var conflict conflictView
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "SELECT 3\n", "hash": v.Hash}, &conflict); st != http.StatusConflict {
		t.Fatalf("stale save: status %d, want 409", st)
	}
	if conflict.Kind != "conflict" || conflict.Current.Text != "SELECT 2\n" || conflict.Current.Hash != saved.Hash {
		t.Fatalf("conflict = %+v", conflict)
	}
	if got := readFile(t, path); got != "SELECT 2\n" {
		t.Fatalf("a refused save wrote: %q", got)
	}

	// Another program changes it: the pane's hash no longer matches.
	if err := os.WriteFile(path, []byte("SELECT 4\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "SELECT 5\n", "hash": saved.Hash}, &conflict); st != http.StatusConflict {
		t.Fatalf("save over an outside change: status %d, want 409", st)
	}
	// Overwriting is a save with the hash of what is on disk now.
	postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "SELECT 5\n", "hash": conflict.Current.Hash}, nil)
	if got := readFile(t, path); got != "SELECT 5\n" {
		t.Fatalf("overwrite: file = %q", got)
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("files left beside it: %v", entries)
	}
}

func TestSourceKeepsHowTheFileIsWritten(t *testing.T) {
	files := map[string]string{
		"definitions/orders.sqlx":    "\xEF\xBB\xBFconfig {}\r\nSELECT 1\r\n",
		"definitions/customers.sqlx": "SELECT 1 AS id",
		"definitions/sources.js":     "declare({})\n",
	}
	root, ts, c := newSourceTest(t, files)
	for name, text := range files {
		var v sourceView
		getJSON(t, c, ts.URL+"/api/source?file="+name, &v)
		if strings.Contains(v.Text, "\r") || strings.HasPrefix(v.Text, "\xEF\xBB\xBF") {
			t.Errorf("%s: text %q has CR or BOM", name, v.Text)
		}
		postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": name, "text": v.Text, "hash": v.Hash}, nil)
		if got := readFile(t, filepath.Join(root, filepath.FromSlash(name))); got != text {
			t.Errorf("%s after an unchanged save = %q, want %q", name, got, text)
		}
	}

	// An edit is written with the file's CRLF line ends and its BOM.
	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx", &v)
	postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "config {}\nSELECT 2\n", "hash": v.Hash}, nil)
	if got := readFile(t, filepath.Join(root, "definitions", "orders.sqlx")); got != "\xEF\xBB\xBFconfig {}\r\nSELECT 2\r\n" {
		t.Errorf("edited CRLF file = %q", got)
	}
}

func TestSourceMixedLineEndsAreReadOnly(t *testing.T) {
	_, ts, c := newSourceTest(t, map[string]string{"definitions/orders.sqlx": "a\r\nb\nc\n"})
	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx", &v)
	if v.ReadOnly == "" {
		t.Fatal("a file with mixed line ends can be saved")
	}
	var e errorView
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]string{"file": v.File, "text": "x", "hash": v.Hash}, &e); st == http.StatusOK {
		t.Fatal("saved a file with mixed line ends")
	}
}

// Any file in the project opens, an action's or not; nothing outside it,
// through .. or a link, and nothing in .git.
func TestSourceOnlyProjectFiles(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.sqlx"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, ts, c := newSourceTest(t, map[string]string{
		"definitions/orders.sqlx":    "SELECT 1\n",
		"includes/constants.js":      "module.exports = {}\n",
		"workflow_settings.yaml":     "defaultProject: p\n",
		"definitions/notanaction.js": "x\n",
		".git/config":                "[core]\n",
		"data/blob.bin":              "\x00\x01\x02\x03",
	})
	// customers.sqlx is an action's file, but a link out of the project.
	if err := os.Symlink(filepath.Join(outside, "secret.sqlx"), filepath.Join(root, "definitions", "customers.sqlx")); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"includes/constants.js", "workflow_settings.yaml", "definitions/notanaction.js"} {
		var v sourceView
		getJSON(t, c, ts.URL+"/api/source?file="+file, &v)
		postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": file, "text": "edited\n", "hash": v.Hash}, nil)
		if got := readFile(t, filepath.Join(root, filepath.FromSlash(file))); got != "edited\n" {
			t.Errorf("%s after a save = %q", file, got)
		}
	}
	for _, file := range []string{
		"../" + filepath.Base(outside) + "/secret.sqlx", "definitions/../definitions/orders.sqlx",
		"definitions/customers.sqlx", // the symlink
		".git/config", ".GIT/config", "/etc/passwd", "", "definitions", "definitions/",
	} {
		if st := getStatus(t, c, ts.URL+"/api/source?file="+file); st != http.StatusForbidden {
			t.Errorf("GET %q: status %d, want 403", file, st)
		}
		if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]string{"file": file, "text": "x", "hash": hashOf([]byte("secret"))}, nil); st != http.StatusForbidden {
			t.Errorf("save %q: status %d, want 403", file, st)
		}
	}
	if got := readFile(t, filepath.Join(outside, "secret.sqlx")); got != "secret" {
		t.Fatalf("wrote outside the project: %q", got)
	}
	if st := getStatus(t, c, ts.URL+"/api/source?file=data/blob.bin"); st != http.StatusUnprocessableEntity {
		t.Errorf("a binary file: status %d, want 422", st)
	}
	// A file that doesn't exist yet isn't made by a save.
	if st := getStatus(t, c, ts.URL+"/api/source?file=definitions/sources.js"); st != http.StatusNotFound {
		t.Errorf("read a file that doesn't exist: status %d, want 404", st)
	}
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]string{"file": "definitions/sources.js", "text": "x", "hash": ""}, nil); st != http.StatusNotFound {
		t.Errorf("save a file that doesn't exist: status %d, want 404", st)
	}
	if _, err := os.Stat(filepath.Join(root, "definitions", "sources.js")); err == nil {
		t.Error("definitions/sources.js was made")
	}
}

func TestSourceDeleted(t *testing.T) {
	root, ts, c := newSourceTest(t, map[string]string{"definitions/sub/orders.sqlx": "SELECT 1\n"})
	path := filepath.Join(root, "definitions", "sub", "orders.sqlx")

	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/sub/orders.sqlx", &v)

	// Delete the file and its parent directory.
	if err := os.RemoveAll(filepath.Join(root, "definitions", "sub")); err != nil {
		t.Fatal(err)
	}

	// GET answers 404 with kind "deleted".
	res, err := c.Get(ts.URL + "/api/source?file=definitions/sub/orders.sqlx")
	if err != nil {
		t.Fatal(err)
	}
	var errRes errorView
	if err := json.NewDecoder(res.Body).Decode(&errRes); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound || errRes.Kind != "deleted" {
		t.Fatalf("GET deleted: status %d, body %+v, want 404 deleted", res.StatusCode, errRes)
	}

	// Normal save refuses with 404 deleted and does not recreate the file.
	var saveErr errorView
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]any{"file": v.File, "text": "SELECT 2\n", "hash": v.Hash}, &saveErr); st != http.StatusNotFound || saveErr.Kind != "deleted" {
		t.Fatalf("save deleted: status %d, body %+v, want 404 deleted", st, saveErr)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("normal save recreated a deleted file")
	}

	// Explicit recreate writes the file and its parent folder back.
	var recreated sourceView
	postJSON(t, c, ts.URL+"/api/source/save", map[string]any{"file": v.File, "text": "SELECT 2\n", "hash": "", "recreate": true}, &recreated)
	if got := readFile(t, path); got != "SELECT 2\n" {
		t.Fatalf("recreated file = %q, want SELECT 2", got)
	}
	if recreated.Hash == "" || recreated.Text != "SELECT 2\n" {
		t.Fatalf("recreated view = %+v", recreated)
	}

	// Recreate when the file already exists again answers 409 conflict instead of clobbering it.
	if err := os.WriteFile(path, []byte("SELECT 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var conflict conflictView
	if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]any{"file": v.File, "text": "SELECT 4\n", "hash": "", "recreate": true}, &conflict); st != http.StatusConflict {
		t.Fatalf("recreate existing: status %d, want 409", st)
	}
	if conflict.Current.Text != "SELECT 3\n" {
		t.Fatalf("conflict = %+v", conflict)
	}
	if got := readFile(t, path); got != "SELECT 3\n" {
		t.Fatalf("recreate clobbered existing file: %q", got)
	}

	// Recreate still forbids paths outside the project, .git, and directories.
	for _, bad := range []string{"../escape.sqlx", ".git/hooks/evil", "/tmp/evil.sqlx", "definitions"} {
		if st := postStatus(t, c, ts.URL+"/api/source/save", map[string]any{"file": bad, "text": "x", "hash": "", "recreate": true}, nil); st != http.StatusForbidden {
			t.Errorf("recreate %q: status %d, want 403", bad, st)
		}
	}
}

func TestSourceCompleteAndRefs(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "definitions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "definitions", "orders.sqlx"), []byte("SELECT 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A compile names each action's table as refs name it.
	g := testGraph()
	for _, a := range g.Actions {
		a.CanonicalTarget = a.Target
		// The file's own action documents a column; one without a
		// description says nothing.
		if a.ID == "p.mart.orders" {
			a.Columns = []project.ColumnDescription{{Path: []string{"id"}, Description: "The order."}, {Path: []string{"note"}}}
		}
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(g)})
	// Unsaved text: what the editor holds, not what is on disk. é makes
	// UTF-16 and byte offsets differ.
	text := "-- é\nSELECT * FROM ${ref(\"customers\")} AS c JOIN $cus"
	var comp struct{ Items []completionView }
	postJSON(t, c, ts.URL+"/api/source/complete", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": len([]rune(text))}, &comp)
	var labels []string
	for _, it := range comp.Items {
		labels = append(labels, it.Label)
		if it.From != strings.LastIndex(text, "$")-1 { // é is 2 bytes, 1 unit
			t.Errorf("%s: from %d", it.Label, it.From)
		}
	}
	if !slices.Contains(labels, "customers") || !slices.Contains(labels, "orders") {
		t.Fatalf("completions = %v", labels)
	}
	for _, it := range comp.Items {
		if it.Label == "customers" && it.Insert != `${ref("customers")}` {
			t.Errorf("customers inserts %q", it.Insert)
		}
	}

	var refs struct {
		Refs []refView
		JS   [][2]int
		Own  []ownColumnView
	}
	postJSON(t, c, ts.URL+"/api/source/refs", map[string]any{"file": "definitions/orders.sqlx", "text": text}, &refs)
	if len(refs.Refs) != 1 {
		t.Fatalf("refs = %+v", refs.Refs)
	}
	if want := []ownColumnView{{Table: "orders", Name: "id", Description: "The order."}}; !slices.Equal(refs.Own, want) {
		t.Errorf("own columns = %+v, want %+v", refs.Own, want)
	}
	r := refs.Refs[0]
	units := []rune(text) // these are all one unit each
	if got := string(units[r.From:r.To]); got != `ref("customers")` || r.Project != "p" || r.Dataset != "mart" || r.Table != "customers" || r.Action != "p.mart.customers" || !r.HasTable {
		t.Errorf("ref = %+v covering %q", r, got)
	}
	if len(refs.JS) != 1 || string(units[refs.JS[0][0]:refs.JS[0][1]]) != `ref("customers")` {
		t.Errorf("js spans = %v", refs.JS)
	}

	// Only an action's file.
	if st := postStatus(t, c, ts.URL+"/api/source/refs", map[string]any{"file": "includes/x.js", "text": text}, nil); st != http.StatusForbidden {
		t.Errorf("refs of a non-action file: status %d", st)
	}

	// An emoji is 4 bytes and 2 units; é is 2 bytes and 1 unit. Every
	// offset below comes after both.
	text = "-- 🎉 café\nSELECT * FROM ${ref(\"customers\")} AS c\nJOIN ${ref(\"customers\")} AS d JOIN $cus"
	u16 := utf16.Encode([]rune(text))
	span := func(from, to int) string { return string(utf16.Decode(u16[from:to])) }
	comp.Items = nil
	postJSON(t, c, ts.URL+"/api/source/complete", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": len(u16)}, &comp)
	if len(comp.Items) == 0 {
		t.Fatal("no completions after an emoji")
	}
	for _, it := range comp.Items {
		if got := span(it.From, len(u16)); got != "$cus" {
			t.Errorf("%s: from %d replaces %q", it.Label, it.From, got)
		}
	}
	refs.Refs, refs.JS = nil, nil
	postJSON(t, c, ts.URL+"/api/source/refs", map[string]any{"file": "definitions/orders.sqlx", "text": text}, &refs)
	want := []string{`ref("customers")`, `ref("customers")`}
	var gotRefs, gotJS []string
	for _, r := range refs.Refs {
		gotRefs = append(gotRefs, span(r.From, r.To))
	}
	for _, s := range refs.JS {
		gotJS = append(gotJS, span(s[0], s[1]))
	}
	if !slices.Equal(gotRefs, want) || !slices.Equal(gotJS, want) {
		t.Errorf("after an emoji: refs cover %q, js spans cover %q", gotRefs, gotJS)
	}
}

// utf16Offsets answers as unitsAt does for every offset, asked in any
// order: out of range, in the middle of a rune, and past a CRLF.
func TestUTF16OffsetsMatchUnitsAt(t *testing.T) {
	for _, s := range []string{
		"",
		"SELECT 1\nFROM t",
		"-- é\nSELECT 'é'",
		"-- 🎉 x 😀\n${ref(\"a\")}",
		"a\r\nb é\r\n🎉\r\n",
		"é🎉e\u0301\xff",
	} {
		check := func(order string, units func(int) int, offsets []int) {
			for _, b := range offsets {
				if got, want := units(b), unitsAt(s, b); got != want {
					t.Errorf("%q %s: offset %d = %d, unitsAt says %d", s, order, b, got, want)
				}
			}
		}
		rising := []int{-3, -1}
		for b := 0; b <= len(s); b++ {
			rising = append(rising, b)
		}
		rising = append(rising, len(s)+1, len(s)+10)
		check("rising", utf16Offsets(s), rising)
		r := rand.New(rand.NewPCG(1, uint64(len(s))))
		for range 5 {
			shuffled := slices.Clone(rising)
			r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			check("shuffled", utf16Offsets(s), shuffled)
		}
		// One function, asked rising, then again from the start.
		units := utf16Offsets(s)
		check("rising twice", units, append(slices.Clone(rising), rising...))
	}
}

// An operation with hasOutput has a table, and a schema to show; one
// without has none, and says what it is so the hover can say why.
func TestSourceRefsOfOperations(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "definitions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "definitions", "orders.sqlx"), []byte("SELECT 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := project.Target{Database: "p", Schema: "mart", Name: "calendar"}
	ops := project.Target{Database: "p", Schema: "mart", Name: "cleanup"}
	actions := slices.Collect(maps.Values(testGraph().Actions))
	actions = append(actions,
		&project.Action{ID: out.ID(), Target: out, Kind: project.KindOperation, HasOutput: true, FileName: "definitions/calendar.sqlx"},
		&project.Action{ID: ops.ID(), Target: ops, Kind: project.KindOperation, FileName: "definitions/cleanup.sqlx"})
	for _, a := range actions {
		a.CanonicalTarget = a.Target
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(project.NewGraph(actions))})
	var refs struct{ Refs []refView }
	postJSON(t, c, ts.URL+"/api/source/refs", map[string]any{"file": "definitions/orders.sqlx",
		"text": `SELECT * FROM ${ref("calendar")}, ${ref("cleanup")}`}, &refs)
	got := map[string]refView{}
	for _, r := range refs.Refs {
		got[r.Table] = r
	}
	if r := got["calendar"]; !r.HasTable || r.Kind != "operation" {
		t.Errorf("operation with output: %+v", r)
	}
	if r := got["cleanup"]; r.HasTable || r.Kind != "operation" || r.ConsoleURL != "" {
		t.Errorf("operation without output: %+v", r)
	}
	if r := got["calendar"]; r.ConsoleURL != out.ConsoleURL() {
		t.Errorf("operation with output: console URL %q, want %q", r.ConsoleURL, out.ConsoleURL())
	}
}

func TestSourceDiagnostics(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "definitions", "orders.sqlx")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// The file is the table's compiled query, so a dry run's [line:column]
	// lands on the same place in it.
	if err := os.WriteFile(path, []byte("SELECT id\nFROM `p.raw.orders`"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := newFakeEngine(testGraph())
	dry := func(ctx context.Context, project, location, sql string) (*warehouse.Check, error) {
		if strings.Contains(sql, "SELECT id") {
			return nil, &warehouse.APIError{Status: 400, Message: "Unrecognized name: id; Did you mean order_id? at [1:8]"}
		}
		return &warehouse.Check{}, nil
	}
	s, ts, c := newTest(t, frontend.Deps{Root: root, Engine: eng, DryRun: dry})

	var v struct {
		Hash        string
		Diagnostics []diagnosticView
	}
	getJSON(t, c, ts.URL+"/api/source/diagnostics?file=definitions/orders.sqlx", &v)
	if len(v.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", v.Diagnostics)
	}
	d := v.Diagnostics[0]
	if d.Line != 0 || d.Start != 7 || d.End != 9 || d.Severity != "error" || !strings.Contains(d.Message, "Unrecognized name: id") || d.Fix != "order_id" {
		t.Errorf("diagnostic = %+v", d)
	}
	if v.Hash != hashOf([]byte("SELECT id\nFROM `p.raw.orders`")) {
		t.Errorf("hash = %s", v.Hash)
	}

	// A compile error in the file is shown instead of dry runs, keeping its
	// headline single-line and its raw stack in Detail.
	g := testGraph()
	stackPath := filepath.ToSlash(path)
	eng.states <- engine.State{Graph: g, Compiles: 2, Errors: []project.CompilationError{{
		FileName: "definitions/orders.sqlx",
		Message:  "Unexpected token",
		Stack:    stackPath + ":1\nSELECT id\n       ^^\n\nSyntaxError: Unexpected token\n    at new Script (node:vm:1:1)",
	}}}
	waitFor(t, s.only().hasErrors)
	getJSON(t, c, ts.URL+"/api/source/diagnostics?file=definitions/orders.sqlx", &v)
	if len(v.Diagnostics) != 1 || v.Diagnostics[0].Message != "SyntaxError: Unexpected token" || v.Diagnostics[0].Start != 7 || v.Diagnostics[0].End != 9 || !strings.Contains(v.Diagnostics[0].Detail, "node:vm") || v.Diagnostics[0].Source != "dataform compile" {
		t.Errorf("diagnostics with a compile error = %+v", v.Diagnostics)
	}
}

// A dbt model's dry-run errors are placed through its Jinja: a missing
// table lands on the ref() that named it.
func TestSourceDiagnosticsDbt(t *testing.T) {
	root := t.TempDir()
	src := "{{ config(materialized='table') }}\n\nselect id\nfrom {{ ref('orders') }}"
	path := filepath.Join(root, "models", "m.sql")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m := project.Target{Database: "p", Schema: "d", Name: "m"}
	a := &project.Action{ID: m.ID(), Target: m, CanonicalTarget: m, Kind: project.KindTable, FileName: "models/m.sql", RawOps: true,
		Query: "\n\nselect id\nfrom `p`.`d`.`orders`"}
	dry := func(ctx context.Context, project, location, sql string) (*warehouse.Check, error) {
		return nil, &warehouse.APIError{Status: 404, Message: "Not found: Table p:d.orders was not found in location EU"}
	}
	s, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(project.NewGraph([]*project.Action{a})), DryRun: dry})
	s.only().tool = "dbt"
	var v struct{ Diagnostics []diagnosticView }
	getJSON(t, c, ts.URL+"/api/source/diagnostics?file=models/m.sql", &v)
	if len(v.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v", v.Diagnostics)
	}
	if d := v.Diagnostics[0]; d.Line != 3 || d.Start != 5 || d.End != 24 || d.Source != "bigquery dry run" {
		t.Errorf("diagnostic = %+v", d)
	}
}

func TestSourceAutosaveFloor(t *testing.T) {
	for _, tt := range []struct{ set, want int }{{0, 0}, {-1, 0}, {100, 500}, {1500, 1500}} {
		s, ts, c := newTestProject(t, &Project{Deps: frontend.Deps{Engine: newFakeEngine(testGraph())}, SourceAutosaveMs: tt.set})
		var boot projectBoot
		getJSON(t, c, ts.URL+"/api/boot?project="+s.startKey, &struct{ Project *projectBoot }{&boot})
		if boot.SourceAutosaveMs != tt.want {
			t.Errorf("sourceAutosaveMs %d: page gets %d, want %d", tt.set, boot.SourceAutosaveMs, tt.want)
		}
	}
}

func TestSourceDefinition(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"definitions/orders.sqlx":    "SELECT 1\n",
		"definitions/customers.sqlx": "SELECT 1 AS id\n",
		"definitions/sources.js":     "// é\ndeclare({ schema: \"raw\", name: \"orders\" });\n",
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := testGraph()
	for _, a := range g.Actions {
		a.CanonicalTarget = a.Target
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(g)})
	// Unsaved text; é makes UTF-16 and byte columns differ.
	text := "/* é */ WITH x AS (SELECT 1), base AS (SELECT * FROM ${ref(\"customers\")} JOIN ${ref(\"raw\", \"orders\")})\nSELECT * FROM base"
	units := []rune(text)
	def := func(at string, nth int) []locationView {
		t.Helper()
		i := 0
		for range nth {
			i += strings.Index(string(units[i:]), at) + 1
		}
		var res struct{ Locations []locationView }
		postJSON(t, c, ts.URL+"/api/source/definition", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": i}, &res)
		return res.Locations
	}

	if got := def("customers", 1); len(got) != 1 || got[0] != (locationView{File: "definitions/customers.sqlx", Action: "p.mart.customers"}) {
		t.Errorf("ref(customers) = %+v", got)
	}
	// A declaration in a JavaScript file: the line naming it, after é.
	if got := def("\"orders", 1); len(got) != 1 || got[0] != (locationView{File: "definitions/sources.js", Line: 1, Col: 32, Action: "p.raw.orders"}) {
		t.Errorf("ref(raw, orders) = %+v", got)
	}
	// A CTE in the unsaved text, in UTF-16 columns.
	if got := def("base", 2); len(got) != 1 || got[0] != (locationView{File: "definitions/orders.sqlx", Line: 0, Col: len([]rune(text[:strings.Index(text, "base")])), Action: "p.mart.orders"}) {
		t.Errorf("CTE base = %+v", got)
	}
	if got := def("SELECT", 1); len(got) != 0 {
		t.Errorf("a keyword = %+v", got)
	}
}

func TestSourceInclude(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"definitions/orders.sqlx": "SELECT 1\n",
		"includes/parameters.js":  "// é first.\nconst START = \"2025-03-29\";\nmodule.exports = { START };\n",
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(testGraph())})
	// é before the island makes UTF-16 and byte offsets differ.
	text := "-- é\nSELECT '${parameters.START}'"
	at := len([]rune(text[:strings.Index(text, "START")])) + 2
	var res struct{ Include *includeView }
	postJSON(t, c, ts.URL+"/api/source/include", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": at}, &res)
	want := includeView{From: at - 2 - len("parameters."), To: at - 2 + len("START"), Code: `const START = "2025-03-29"`, Doc: "é first.",
		locationView: locationView{File: "includes/parameters.js", Line: 1, Col: 6}}
	if res.Include == nil || *res.Include != want {
		t.Fatalf("got %+v, want %+v", res.Include, want)
	}
	res.Include = nil
	postJSON(t, c, ts.URL+"/api/source/include", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": 3}, &res)
	if res.Include != nil {
		t.Errorf("off a name: %+v", res.Include)
	}
}

// TestSourceConfigKey answers a config key's hover, in UTF-16 offsets.
func TestSourceConfigKey(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "definitions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "definitions", "orders.sqlx"), []byte("SELECT 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(testGraph())})
	text := "config {\n  description: \"é\",\n  type: \"view\",\n  uniqueKey: [\"id\"]\n}"
	at := len([]rune(text[:strings.Index(text, "uniqueKey")])) + 3
	var res struct{ Key *configKeyView }
	postJSON(t, c, ts.URL+"/api/source/configkey", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": at}, &res)
	k := res.Key
	if k == nil || k.Path != "uniqueKey" || k.From != at-3 || k.To != at-3+len("uniqueKey") || k.ConfigType != "view" || !k.Unread || k.Doc == "" {
		t.Fatalf("got %+v", k)
	}
	res.Key = nil
	postJSON(t, c, ts.URL+"/api/source/configkey", map[string]any{"file": "definitions/orders.sqlx", "text": text, "offset": 2}, &res)
	if res.Key != nil {
		t.Errorf("off a key: %+v", res.Key)
	}
}

func TestSourceSymbols(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"definitions/orders.sqlx": "SELECT 1\n",
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := testGraph()
	_, ts, c := newTest(t, frontend.Deps{Root: root, Engine: newFakeEngine(g)})

	// Unsaved text with CTEs, refs, and a literal BigQuery table
	text := "WITH base AS (\n  SELECT * FROM ${ref(\"customers\")}\n  JOIN `p.raw.orders` ON true\n)\nSELECT * FROM base\n"
	var res struct{ Symbols []symbolView }
	postJSON(t, c, ts.URL+"/api/source/symbols", map[string]any{"file": "definitions/orders.sqlx", "text": text}, &res)

	if len(res.Symbols) != 3 {
		t.Fatalf("symbols count = %d, want 3; got: %+v", len(res.Symbols), res.Symbols)
	}

	// ReferencesFirst: refs and tables first, then CTEs
	wantKinds := []string{"ref", "bq_table", "cte"}
	for i, w := range wantKinds {
		if res.Symbols[i].Kind != w {
			t.Errorf("symbol[%d].Kind = %q, want %q", i, res.Symbols[i].Kind, w)
		}
	}

	if res.Symbols[0].Name != `ref("customers")` || res.Symbols[0].Line != 2 {
		t.Errorf("symbol[0] = %+v", res.Symbols[0])
	}
	if res.Symbols[1].Name != "p.raw.orders" || res.Symbols[1].Line != 3 {
		t.Errorf("symbol[1] = %+v", res.Symbols[1])
	}
	if res.Symbols[2].Name != "base" || res.Symbols[2].Line != 1 {
		t.Errorf("symbol[2] = %+v", res.Symbols[2])
	}

	// Non-action file is forbidden
	if st := postStatus(t, c, ts.URL+"/api/source/symbols", map[string]any{"file": "includes/x.js", "text": "SELECT 1"}, nil); st != http.StatusForbidden {
		t.Errorf("symbols of a non-action file: status %d", st)
	}
}

// The source view's base is the file as git's index has it: what the pane
// marks the changes since.
func TestSourceGitBase(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if gitBase(filepath.Join(t.TempDir(), "x.sqlx")) != nil {
		t.Error("a file outside a repository has a base")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	git("init", "-q")
	tracked := write("definitions/orders.sqlx", "SELECT 1\r\nFROM a\r\n")
	write(".gitignore", "ignored.sqlx\n")
	git("add", "definitions/orders.sqlx", ".gitignore")
	write("definitions/orders.sqlx", "SELECT 2\r\nFROM a\r\n")

	if b := gitBase(tracked); b == nil || *b != "SELECT 1\nFROM a\n" {
		t.Errorf("tracked file's base = %v, want the index's text with \\n line ends", b)
	}
	if b := gitBase(write("definitions/new.sqlx", "SELECT 3\n")); b == nil || *b != "" {
		t.Errorf("untracked file's base = %v, want empty", b)
	}
	if b := gitBase(write("ignored.sqlx", "SELECT 4\n")); b != nil {
		t.Errorf("ignored file's base = %q, want none", *b)
	}
}

// settleIndex makes root's index older than baseSettle, as an index is
// when its files' bases may be kept.
func settleIndex(t *testing.T, root string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(root, ".git", "index"), old, old); err != nil {
		t.Fatal(err)
	}
}

// A base kept from the index goes when the index is rewritten: staging the
// file shows its new text.
func TestSourceGitBaseKeptUntilIndexChanges(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	path := filepath.Join(root, "orders.sqlx")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("SELECT 1\n")
	git("add", "orders.sqlx")
	settleIndex(t, root)
	for range 2 {
		if b := gitBase(path); b == nil || *b != "SELECT 1\n" {
			t.Fatalf("base = %v, want SELECT 1", b)
		}
	}
	write("SELECT 2\n")
	git("add", "orders.sqlx")
	if b := gitBase(path); b == nil || *b != "SELECT 2\n" {
		t.Errorf("base after git add = %v, want SELECT 2", b)
	}
	settleIndex(t, root)
	if b := gitBase(path); b == nil || *b != "SELECT 2\n" {
		t.Errorf("base after the index settled = %v, want SELECT 2", b)
	}
}

// Reading bases leaves .git/index alone, even when a file's stat data is
// stale, as after a save: an index.lock taken while Dataform copies the
// project stops the compile.
func TestSourceGitBaseLeavesIndexAlone(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	tracked, untracked := filepath.Join(root, "orders.sqlx"), filepath.Join(root, "new.sqlx")
	for _, p := range []string{tracked, untracked} {
		if err := os.WriteFile(p, []byte("SELECT 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("add", "orders.sqlx")
	index := filepath.Join(root, ".git", "index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	later := before.ModTime().Add(5 * time.Second)
	if err := os.Chtimes(tracked, later, later); err != nil {
		t.Fatal(err)
	}
	gitBase(tracked)
	gitBase(untracked)
	after, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Errorf(".git/index was rewritten: %v -> %v", before.ModTime(), after.ModTime())
	}
}

// indexOf finds the index as git does: in the nearest .git folder, or in
// the git dir a .git file names.
func TestIndexOf(t *testing.T) {
	root := t.TempDir()
	mk := func(p string) string {
		t.Helper()
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mk("repo/.git")
	mk("repo/.git/worktrees/wt")
	sub := mk("repo/definitions/sub")
	wt := mk("wt/definitions")
	if err := os.WriteFile(filepath.Join(root, "wt", ".git"), []byte("gitdir: ../repo/.git/worktrees/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, want string }{
		{sub, filepath.Join(root, "repo", ".git", "index")},
		{wt, filepath.Join(root, "repo", ".git", "worktrees", "wt", "index")},
		{mk("none"), ""},
	} {
		got := indexOf(c.dir)
		// With none in root, a repository the temp dir is in is git's too.
		if c.want == "" && !strings.HasPrefix(got, root) {
			continue
		}
		if got != c.want {
			t.Errorf("indexOf(%s) = %q, want %q", c.dir, got, c.want)
		}
	}
}

// Blame is of the editor's text, written as the file is (here CRLF): an
// unsaved edit is a line not committed, the others name their commit.
func TestSourceBlame(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root, ts, c := newSourceTest(t, map[string]string{"definitions/orders.sqlx": "SELECT 1\r\nFROM a\r\n"})
	gitRepo(t, root, "init", "-q")
	gitRepo(t, root, "add", ".")
	gitRepo(t, root, "commit", "-q", "-m", "orders")
	var b struct {
		Lines   []string `json:"lines"`
		Commits map[string]struct {
			Summary string `json:"summary"`
		} `json:"commits"`
	}
	postJSON(t, c, ts.URL+"/api/source/blame", map[string]string{"file": "definitions/orders.sqlx", "text": "SELECT 2\nFROM a\n"}, &b)
	if len(b.Lines) != 2 || b.Lines[0] != "" || b.Commits[b.Lines[1]].Summary != "orders" {
		t.Errorf("blame = %+v, want line 1 not committed and line 2 of orders", b)
	}
	if code := postStatus(t, c, ts.URL+"/api/source/blame", map[string]string{"file": "../x.sqlx", "text": ""}, nil); code != http.StatusForbidden {
		t.Errorf("blame outside the project = %d, want 403", code)
	}
}

func TestSourceImage(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"></svg>`
	_, ts, c := newSourceTest(t, map[string]string{
		"assets/logo.png": png,
		"assets/icon.svg": svg,
		"assets/data.bin": "abc\x00def",
	})

	// Raster image returns metadata with no text, instead of failing as binary.
	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=assets/logo.png", &v)
	if v.Image == nil || v.Image.MIME != "image/png" || v.Image.Size != int64(len(png)) || v.Image.Source {
		t.Fatalf("png view = %+v, want image/png without text source", v)
	}
	if v.Hash != hashOf([]byte(png)) || v.Text != "" {
		t.Errorf("png hash/text = %q / %q", v.Hash, v.Text)
	}

	// SVG returns both image metadata and editable text source, preserved on save.
	var sv sourceView
	getJSON(t, c, ts.URL+"/api/source?file=assets/icon.svg", &sv)
	if sv.Image == nil || sv.Image.MIME != "image/svg+xml" || !sv.Image.Source || sv.Text != svg {
		t.Fatalf("svg view = %+v, want image/svg+xml with source", sv)
	}
	nextSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32"></svg>`
	var saved sourceView
	postJSON(t, c, ts.URL+"/api/source/save", map[string]string{"file": sv.File, "text": nextSVG, "hash": sv.Hash}, &saved)
	if saved.Image == nil || !saved.Image.Source || saved.Image.Size != int64(len(nextSVG)) {
		t.Errorf("saved svg = %+v, want image metadata kept with updated size", saved)
	}

	// Non-image binary files are still rejected by /api/source.
	if code := getStatus(t, c, ts.URL+"/api/source?file=assets/data.bin"); code == http.StatusOK {
		t.Errorf("binary non-image status = %d, want error", code)
	}

	// /api/source/image serves image bytes with sandboxed CSP and blocks non-images/traversal.
	res, err := c.Get(ts.URL + "/api/source/image?" + url.Values{"file": {"assets/logo.png"}, "v": {v.Hash}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || string(body) != png {
		t.Errorf("/api/source/image png: %d %s %q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("CSP = %q, want sandbox", csp)
	}
	if code := getStatus(t, c, ts.URL+"/api/source/image?file=assets/data.bin"); code != http.StatusForbidden {
		t.Errorf("non-image status = %d, want 403", code)
	}
	if code := getStatus(t, c, ts.URL+"/api/source/image?file=../logo.png"); code != http.StatusForbidden {
		t.Errorf("traversal status = %d, want 403", code)
	}
}

func TestSourceBaseEndpoint(t *testing.T) {
	t.Parallel()
	root, ts, c := newSourceTest(t, map[string]string{
		"definitions/orders.sqlx": "SELECT 1\n",
		"definitions/new.sqlx":    "SELECT 2\n",
		".gitignore":              "ignored.sqlx\n",
		"ignored.sqlx":            "SELECT 3\n",
	})
	// Outside a git repo: base=cached reports neither base nor basePending,
	// and /api/source/base answers null.
	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx&base=cached", &v)
	if v.Base != nil || v.BasePending {
		t.Fatalf("non-git fast load = %+v, want nil base and basePending=false", v)
	}
	var b sourceBaseView
	getJSON(t, c, ts.URL+"/api/source/base?file=definitions/orders.sqlx", &b)
	if b.Base != nil {
		t.Fatalf("non-git /api/source/base = %q, want nil", *b.Base)
	}

	if _, err := exec.LookPath("git"); err != nil {
		return
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", ".gitignore", "definitions/orders.sqlx"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	b = sourceBaseView{}
	getJSON(t, c, ts.URL+"/api/source/base?file=definitions/orders.sqlx", &b)
	if b.Base == nil || *b.Base != "SELECT 1\n" {
		t.Fatalf("tracked /api/source/base = %+v, want SELECT 1", b)
	}
	b = sourceBaseView{}
	getJSON(t, c, ts.URL+"/api/source/base?file=definitions/new.sqlx", &b)
	if b.Base == nil || *b.Base != "" {
		t.Fatalf("untracked /api/source/base = %+v, want empty string", b)
	}
	b = sourceBaseView{}
	getJSON(t, c, ts.URL+"/api/source/base?file=ignored.sqlx", &b)
	if b.Base != nil {
		t.Fatalf("ignored /api/source/base = %q, want nil", *b.Base)
	}
	if code := getStatus(t, c, ts.URL+"/api/source/base?file=../outside.sqlx"); code != http.StatusForbidden {
		t.Errorf("traversal status = %d, want 403", code)
	}
	if code := getStatus(t, c, ts.URL+"/api/source/base?file=definitions/missing.sqlx"); code != http.StatusNotFound {
		t.Errorf("missing status = %d, want 404", code)
	}
}

func TestBootInitialSource(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("definitions/orders.sqlx", "config { type: \"table\" }\nSELECT 1\n")
	write("README.md", "# hello\n")

	// Before the first compile (no graph), /api/boot embeds SelectedFile's text.
	s, err := New(Config{
		Token: "secret",
		Project: &Project{
			Deps: frontend.Deps{
				Engine: newFakeEngine(nil),
				Root:   root,
				Resume: session.Session{Selected: "p.mart.orders", SelectedFile: "definitions/orders.sqlx"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() { ts.Close(); s.Close() })
	c := ts.Client()
	jar := &tokenJar{}
	c.Jar = jar
	jar.set(ts.URL)
	var b bootView
	getJSON(t, c, ts.URL+"/api/boot?project="+s.startKey, &b)
	if b.Project.State.HasGraph {
		t.Fatalf("expected HasGraph=false before first compile")
	}
	if b.Project.InitialSource == nil || b.Project.InitialSource.File != "definitions/orders.sqlx" ||
		!strings.Contains(b.Project.InitialSource.Text, "SELECT 1") || b.Project.InitialSource.Lang != "sqlx" {
		t.Fatalf("boot initialSource (selectedFile) = %+v, want orders.sqlx text", b.Project.InitialSource)
	}

	// Plain file in Resume.File takes precedence over SelectedFile.
	postJSON(t, c, ts.URL+"/api/session", resumeView{File: "README.md", Selected: "p.mart.orders"}, nil)
	b = bootView{}
	getJSON(t, c, ts.URL+"/api/boot?project="+s.startKey, &b)
	if b.Project.InitialSource == nil || b.Project.InitialSource.File != "README.md" || b.Project.InitialSource.Text != "# hello\n" {
		t.Fatalf("boot initialSource (plain file) = %+v, want README.md text", b.Project.InitialSource)
	}

	// An older session without SelectedFile still resolves its file from the graph.
	s2, ts2, c2 := newTestProject(t, &Project{
		Deps: frontend.Deps{
			Engine: newFakeEngine(testGraph()),
			Root:   root,
			Resume: session.Session{Selected: "p.mart.orders"},
		},
	})
	b = bootView{}
	getJSON(t, c2, ts2.URL+"/api/boot?project="+s2.startKey, &b)
	if b.Project.Resume.SelectedFile != "definitions/orders.sqlx" {
		t.Errorf("boot selectedFile fallback = %q, want definitions/orders.sqlx", b.Project.Resume.SelectedFile)
	}
	if b.Project.InitialSource == nil || b.Project.InitialSource.File != "definitions/orders.sqlx" {
		t.Fatalf("boot initialSource (graph fallback) = %+v, want orders.sqlx", b.Project.InitialSource)
	}

	// ?source=0 omits InitialSource (used by pop-outs and reconnect resyncs).
	b = bootView{}
	getJSON(t, c2, ts2.URL+"/api/boot?project="+s2.startKey+"&source=0", &b)
	if b.Project.InitialSource != nil {
		t.Fatalf("boot with source=0 returned initialSource = %+v, want nil", b.Project.InitialSource)
	}

	// Non-SVG binary images are skipped so /api/boot never hashes large assets.
	write("assets/logo.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	postJSON(t, c, ts.URL+"/api/session", resumeView{File: "assets/logo.png", Selected: "p.mart.orders"}, nil)
	b = bootView{}
	getJSON(t, c, ts.URL+"/api/boot?project="+s.startKey, &b)
	if b.Project.InitialSource != nil {
		t.Fatalf("boot initialSource for png = %+v, want nil", b.Project.InitialSource)
	}
}

// TestSessionSaveConcurrentInspectorNoRace verifies POST /api/session persists
// before close and deep-copies Session.Inspector under saveMu/p.mu so
// concurrent inspector writes never race with session.Save marshalling.
func TestSessionSaveConcurrentInspectorNoRace(t *testing.T) {
	root := t.TempDir()
	var saves atomic.Int32
	s, ts, c := newTestProject(t, &Project{
		Deps: frontend.Deps{
			Engine: newFakeEngine(testGraph()),
			Root:   root,
			Resume: session.Session{Selected: "p.mart.orders"},
		},
		SaveSession: func(sess session.Session) {
			if _, err := json.Marshal(sess); err != nil {
				t.Errorf("marshal session: %v", err)
			}
			saves.Add(1)
		},
	})
	_ = s
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 20 {
			sel := project.ActionID("p.mart.orders")
			if i%2 == 1 {
				sel = "p.raw.orders"
			}
			postJSON(t, c, ts.URL+"/api/session", resumeView{Selected: sel}, nil)
		}
	}()
	go func() {
		defer wg.Done()
		for range 20 {
			postJSON(t, c, ts.URL+"/api/inspector/state", map[string]any{
				"key": "p.mart.orders",
				"state": map[string]any{
					"depth":  2,
					"global": "WHERE 1=1",
					"rows":   map[string]any{"p.raw.orders": map[string]any{"off": false, "filter": "id > 0"}},
				},
			}, nil)
		}
	}()
	wg.Wait()
	if saves.Load() < 20 {
		t.Errorf("saves before close = %d, want at least 20", saves.Load())
	}
}

func TestSourceIfHashUnchanged(t *testing.T) {
	big := strings.Repeat("SELECT 1 AS a, 2 AS b -- padding\n", 400)
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"></svg>`
	root, ts, c := newSourceTest(t, map[string]string{
		"definitions/orders.sqlx": big,
		"assets/logo.png":         png,
		"assets/icon.svg":         svg,
	})
	path := filepath.Join(root, "definitions", "orders.sqlx")

	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx", &v)
	if v.Hash == "" || v.Text != big || v.BaseStamp != "none" {
		t.Fatalf("initial source = hash:%q len:%d baseStamp:%q", v.Hash, len(v.Text), v.BaseStamp)
	}

	readRaw := func(rawURL string) (int, []byte) {
		t.Helper()
		res, err := c.Get(rawURL)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, b
	}

	// Matching ifHash returns a tiny unchanged payload without file text.
	for _, q := range []string{
		ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash,
		ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash + "&ifBase=none",
	} {
		code, body := readRaw(q)
		if code != http.StatusOK {
			t.Fatalf("GET %s: status %d, body %s", q, code, body)
		}
		if len(body) >= 256 || bytes.Contains(body, []byte(`"text"`)) {
			t.Fatalf("GET %s: expected compact body without text, got %d bytes: %s", q, len(body), body)
		}
		var u sourceUnchangedView
		if err := json.Unmarshal(body, &u); err != nil {
			t.Fatal(err)
		}
		if !u.Unchanged || u.Hash != v.Hash || u.BaseChanged || u.Base != nil {
			t.Fatalf("GET %s: unchanged = %+v", q, u)
		}
	}

	// Modified file on disk returns the full sourceView with updated text and hash.
	next := "SELECT 2\n"
	if err := os.WriteFile(path, []byte(next), 0o640); err != nil {
		t.Fatal(err)
	}
	code, body := readRaw(ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash + "&ifBase=none")
	if code != http.StatusOK {
		t.Fatalf("modified file status %d, body %s", code, body)
	}
	if bytes.Contains(body, []byte(`"unchanged":true`)) {
		t.Fatalf("modified file returned unchanged: %s", body)
	}
	var updated sourceView
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Text != next || updated.Hash == v.Hash || updated.Hash == "" {
		t.Fatalf("updated source = %+v", updated)
	}

	// Deleted file still returns 404 deleted even when ifHash is sent.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	code, body = readRaw(ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + updated.Hash)
	var errRes errorView
	if err := json.Unmarshal(body, &errRes); err != nil {
		t.Fatal(err)
	}
	if code != http.StatusNotFound || errRes.Kind != "deleted" {
		t.Fatalf("deleted with ifHash: status %d body %+v, want 404 deleted", code, errRes)
	}

	// Forbidden paths are still rejected with 403.
	if st := getStatus(t, c, ts.URL+"/api/source?file=../secret.sqlx&ifHash="+v.Hash); st != http.StatusForbidden {
		t.Errorf("traversal with ifHash: status %d, want 403", st)
	}

	// Binary image and editable SVG also honor ifHash.
	var imgView sourceView
	getJSON(t, c, ts.URL+"/api/source?file=assets/logo.png", &imgView)
	code, body = readRaw(ts.URL + "/api/source?file=assets/logo.png&ifHash=" + imgView.Hash)
	if code != http.StatusOK || bytes.Contains(body, []byte(`"image"`)) {
		t.Fatalf("unchanged png: status %d body %s", code, body)
	}
	var imgUnchanged sourceUnchangedView
	if err := json.Unmarshal(body, &imgUnchanged); err != nil || !imgUnchanged.Unchanged || imgUnchanged.Hash != imgView.Hash {
		t.Fatalf("unchanged png decoded = %+v, err = %v", imgUnchanged, err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "logo.png"), []byte(png+"extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	var imgUpdated sourceView
	getJSON(t, c, ts.URL+"/api/source?file=assets/logo.png&ifHash="+imgView.Hash, &imgUpdated)
	if imgUpdated.Hash == imgView.Hash || imgUpdated.Image == nil {
		t.Fatalf("modified png = %+v", imgUpdated)
	}

	var svgView sourceView
	getJSON(t, c, ts.URL+"/api/source?file=assets/icon.svg", &svgView)
	code, body = readRaw(ts.URL + "/api/source?file=assets/icon.svg&ifHash=" + svgView.Hash + "&ifBase=none")
	if code != http.StatusOK || bytes.Contains(body, []byte(`"text"`)) {
		t.Fatalf("unchanged svg: status %d body %s", code, body)
	}
	var svgUnchanged sourceUnchangedView
	if err := json.Unmarshal(body, &svgUnchanged); err != nil || !svgUnchanged.Unchanged || svgUnchanged.Hash != svgView.Hash {
		t.Fatalf("unchanged svg decoded = %+v, err = %v", svgUnchanged, err)
	}
}

func TestSourceIfHashGitBaseRefresh(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root, ts, c := newSourceTest(t, map[string]string{"definitions/orders.sqlx": "SELECT 1\n"})
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", "definitions/orders.sqlx")
	settleIndex(t, root)

	// Unstaged edit: working tree is SELECT 2 while index base is SELECT 1.
	path := filepath.Join(root, "definitions", "orders.sqlx")
	if err := os.WriteFile(path, []byte("SELECT 2\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	var v sourceView
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx", &v)
	if v.Base == nil || *v.Base != "SELECT 1\n" || v.BaseStamp == "" {
		t.Fatalf("initial git source = %+v, want base SELECT 1 and non-empty baseStamp", v)
	}

	// Same content and same git index stamp: returns unchanged without text or base.
	res, err := c.Get(ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash + "&ifBase=" + url.QueryEscape(v.BaseStamp))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || bytes.Contains(body, []byte(`"text"`)) || bytes.Contains(body, []byte(`"base"`)) {
		t.Fatalf("unchanged with matching ifBase: status %d body %s", res.StatusCode, body)
	}
	var u sourceUnchangedView
	if err := json.Unmarshal(body, &u); err != nil || !u.Unchanged || u.BaseChanged {
		t.Fatalf("unchanged with matching ifBase decoded = %+v, err = %v", u, err)
	}

	// Stage the edit: working tree bytes/hash stay identical, but git index base changes.
	git("add", "definitions/orders.sqlx")
	res, err = c.Get(ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash + "&ifBase=" + url.QueryEscape(v.BaseStamp))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || bytes.Contains(body, []byte(`"text"`)) {
		t.Fatalf("staged with stale ifBase: status %d body %s", res.StatusCode, body)
	}
	u = sourceUnchangedView{}
	if err := json.Unmarshal(body, &u); err != nil {
		t.Fatal(err)
	}
	if !u.Unchanged || u.Hash != v.Hash || !u.BaseChanged || u.Base == nil || *u.Base != "SELECT 2\n" {
		t.Fatalf("staged with stale ifBase = %+v, want unchanged with baseChanged and SELECT 2", u)
	}

	// Once the new index settles, the new baseStamp lets subsequent checks skip base again.
	settleIndex(t, root)
	u = sourceUnchangedView{}
	getJSON(t, c, ts.URL+"/api/source?file=definitions/orders.sqlx&ifHash="+v.Hash+"&ifBase="+url.QueryEscape(v.BaseStamp), &u)
	if !u.Unchanged || !u.BaseChanged || u.BaseStamp == "" || u.BaseStamp == v.BaseStamp {
		t.Fatalf("settled refresh = %+v, want new baseStamp", u)
	}

	res, err = c.Get(ts.URL + "/api/source?file=definitions/orders.sqlx&ifHash=" + v.Hash + "&ifBase=" + url.QueryEscape(u.BaseStamp))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || bytes.Contains(body, []byte(`"base"`)) || bytes.Contains(body, []byte(`"text"`)) {
		t.Fatalf("matching new ifBase: status %d body %s", res.StatusCode, body)
	}
}
