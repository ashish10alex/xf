package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/frontend"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestScratchMetadataAndProtection(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	root, ts, c := newScratchTest(t, frontend.Deps{}, bq)

	var a, b scratchFile
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &a)
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &b)

	// By default, scratches have no metadata and meta.json does not exist.
	metaPath := filepath.Join(root, ".xf", "tmp", "meta.json")
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("meta.json should not exist by default, stat err = %v", err)
	}
	if a.Description != "" || a.Tag != "" || a.Protected {
		t.Fatalf("default scratch metadata = %+v", a.scratchView)
	}

	// Set description, tag, and protection on a.
	var updated scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{
		"id":          a.ID,
		"description": "  Daily VIN\ncount check  ",
		"tag":         "  prod-debug  ",
		"protected":   true,
	}, &updated)
	if updated.Description != "Daily VIN count check" || updated.Tag != "prod-debug" || !updated.Protected {
		t.Fatalf("updated = %+v", updated)
	}

	// Persisted in meta.json beside the scratches with 0644 permissions, and returned by list + get.
	info, err := os.Stat(metaPath)
	if err != nil {
		t.Fatalf("stat meta.json: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Errorf("meta.json mode = %o, want 644", info.Mode().Perm())
	}
	data, err := os.ReadFile(metaPath)
	if err != nil || !strings.Contains(string(data), `"prod-debug"`) {
		t.Fatalf("meta.json = %q, %v", data, err)
	}
	var got scratchFile
	getJSON(t, c, ts.URL+"/api/scratch/file?id="+a.ID, &got)
	if got.Description != "Daily VIN count check" || got.Tag != "prod-debug" || !got.Protected {
		t.Errorf("file get = %+v", got.scratchView)
	}
	var list []scratchView
	getJSON(t, c, ts.URL+"/api/scratch", &list)
	foundA := false
	for _, s := range list {
		if s.ID == a.ID {
			foundA = true
			if s.Description != "Daily VIN count check" || s.Tag != "prod-debug" || !s.Protected {
				t.Errorf("list entry = %+v", s)
			}
		}
		if s.ID == b.ID && (s.Description != "" || s.Tag != "" || s.Protected) {
			t.Errorf("untouched scratch b has metadata = %+v", s)
		}
	}
	if !foundA {
		t.Fatalf("scratch a missing from list")
	}

	// Protected scratch is still editable.
	postJSON(t, c, ts.URL+"/api/scratch/save", map[string]any{"id": a.ID, "sql": "SELECT 42\n"}, nil)
	getJSON(t, c, ts.URL+"/api/scratch/file?id="+a.ID, &got)
	if got.SQL != "SELECT 42\n" || !got.Protected {
		t.Errorf("after save on protected scratch = %+v", got)
	}

	// Deleting a protected scratch is rejected and leaves the file intact.
	res, err := c.Post(ts.URL+"/api/scratch/delete", "application/json", strings.NewReader(`{"id":"`+a.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode == 200 {
		t.Fatalf("deleting protected scratch succeeded: %s", body)
	}
	var errView struct{ Error string }
	_ = json.Unmarshal(body, &errView)
	if !strings.Contains(errView.Error, "protected") {
		t.Errorf("delete protected error = %q, want mention of protected", errView.Error)
	}
	if _, err := os.Stat(filepath.Join(root, ".xf", "tmp", a.ID+".sql")); err != nil {
		t.Errorf("protected scratch file missing after rejected delete: %v", err)
	}

	// Partial update (unprotect only) preserves description and tag.
	var unprotected scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{"id": a.ID, "protected": false}, &unprotected)
	if unprotected.Protected || unprotected.Description != "Daily VIN count check" || unprotected.Tag != "prod-debug" {
		t.Errorf("after partial unprotect = %+v", unprotected)
	}

	// Once unprotected, delete succeeds and cleans up meta.json (removing it when empty).
	postJSON(t, c, ts.URL+"/api/scratch/delete", map[string]any{"id": a.ID}, nil)
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Errorf("meta.json should be removed when empty, stat err = %v", err)
	}

	// Rune-based limits allow 80/500 multi-byte UTF-8 characters and reject 81/501.
	var unicodeView scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{
		"id":          b.ID,
		"tag":         strings.Repeat("é", maxScratchTagRunes),
		"description": strings.Repeat("日", maxScratchDescRunes),
	}, &unicodeView)
	if unicodeView.Tag != strings.Repeat("é", maxScratchTagRunes) {
		t.Errorf("unicode tag truncated or dropped")
	}

	// Clearing all fields on b removes meta.json.
	var clearedB scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{"id": b.ID, "tag": "", "description": ""}, &clearedB)
	if clearedB.Tag != "" || clearedB.Description != "" {
		t.Errorf("cleared = %+v, want empty", clearedB)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Errorf("meta.json should be removed when all metadata cleared, stat err = %v", err)
	}

	// Validation: bad ID, nonexistent scratch, and oversized description/tag fail.
	badBodies := []string{
		`{"id":"../x","tag":"ok"}`,
		`{"id":"scratch_doesnotexist","tag":"ok"}`,
		`{"id":"` + b.ID + `","tag":"` + strings.Repeat("é", maxScratchTagRunes+1) + `"}`,
		`{"id":"` + b.ID + `","description":"` + strings.Repeat("日", maxScratchDescRunes+1) + `"}`,
	}
	for _, payload := range badBodies {
		res, err := c.Post(ts.URL+"/api/scratch/meta", "application/json", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode == 200 {
			t.Errorf("POST /api/scratch/meta %s unexpectedly succeeded", payload)
		}
	}
}

func TestScratchCorruptMetaRefusesDeleteAndWrite(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	root, ts, c := newScratchTest(t, frontend.Deps{}, bq)

	var a scratchFile
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &a)

	metaPath := filepath.Join(root, ".xf", "tmp", "meta.json")
	const corrupt = `{"scratches": { broken`
	if err := os.WriteFile(metaPath, []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}

	// Delete must fail when meta.json is corrupt so protected scratches aren't lost.
	res, err := c.Post(ts.URL+"/api/scratch/delete", "application/json", strings.NewReader(`{"id":"`+a.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("delete succeeded despite corrupt meta.json")
	}
	if _, err := os.Stat(filepath.Join(root, ".xf", "tmp", a.ID+".sql")); err != nil {
		t.Errorf("scratch file was deleted despite corrupt meta.json: %v", err)
	}

	// Metadata writes must also fail and not overwrite the corrupt file.
	res, err = c.Post(ts.URL+"/api/scratch/meta", "application/json", strings.NewReader(`{"id":"`+a.ID+`","tag":"new"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("meta update succeeded despite corrupt meta.json")
	}
	got, err := os.ReadFile(metaPath)
	if err != nil || string(got) != corrupt {
		t.Errorf("corrupt meta.json was modified: %q, %v", got, err)
	}

	// Listing still succeeds without metadata so the user isn't locked out of reading SQL.
	var list []scratchView
	getJSON(t, c, ts.URL+"/api/scratch", &list)
	if len(list) != 1 || list[0].ID != a.ID {
		t.Errorf("list with corrupt meta.json = %+v", list)
	}
}

func TestScratchMetaConcurrentWithDelete(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	root, ts, c := newScratchTest(t, frontend.Deps{}, bq)

	for range 20 {
		var f scratchFile
		postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &f)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			res, err := c.Post(ts.URL+"/api/scratch/meta", "application/json", strings.NewReader(`{"id":"`+f.ID+`","protected":true,"tag":"race"}`))
			if err == nil {
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
			}
		}()
		go func() {
			defer wg.Done()
			res, err := c.Post(ts.URL+"/api/scratch/delete", "application/json", strings.NewReader(`{"id":"`+f.ID+`"}`))
			if err == nil {
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
			}
		}()
		wg.Wait()

		// Invariant: a deleted scratch never leaves an entry in meta.json, and
		// a protected entry in meta.json always has its .sql file on disk.
		_, sqlErr := os.Stat(filepath.Join(root, ".xf", "tmp", f.ID+".sql"))
		fileExists := sqlErr == nil
		var doc scratchPropsDoc
		if data, err := os.ReadFile(filepath.Join(root, ".xf", "tmp", "meta.json")); err == nil {
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("meta.json invalid JSON after race: %v", err)
			}
		}
		props, hasProps := doc.Scratches[f.ID]
		if !fileExists && hasProps {
			t.Fatalf("orphan metadata entry left for deleted scratch %s: %+v", f.ID, props)
		}
		if props.Protected && !fileExists {
			t.Fatalf("protected scratch %s was deleted", f.ID)
		}
	}
}

func TestScratchMetadataStandaloneDir(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	dir := filepath.Join(t.TempDir(), "xf", "tmp")
	_, ts, c := newTestProject(t, &Project{
		Deps:       frontend.Deps{Root: filepath.Dir(dir), Engine: newFakeEngine(project.NewGraph(nil)), DryRun: bq.Check},
		Warehouse:  func(context.Context) (warehouse.Warehouse, error) { return bq, nil },
		ScratchDir: dir, Standalone: true, StartScratch: true,
	})

	var f scratchFile
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &f)

	var updated scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{"id": f.ID, "tag": "adhoc", "protected": true}, &updated)
	if updated.Tag != "adhoc" || !updated.Protected {
		t.Fatalf("standalone updated = %+v", updated)
	}
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
		t.Fatalf("standalone meta.json missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Errorf("standalone dir should not get .gitignore, stat err = %v", err)
	}

	res, err := c.Post(ts.URL+"/api/scratch/delete", "application/json", strings.NewReader(`{"id":"`+f.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("standalone protected scratch was deleted")
	}
}

func TestScratchOrderPersistence(t *testing.T) {
	bq, _ := fakeScratchBQ(t)
	root, ts, c := newScratchTest(t, frontend.Deps{}, bq)
	metaPath := filepath.Join(root, ".xf", "tmp", "meta.json")

	var a, b, d scratchFile
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &a)
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &b)
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &d)

	listIDs := func() []string {
		var list []scratchView
		getJSON(t, c, ts.URL+"/api/scratch", &list)
		ids := make([]string, len(list))
		for i, s := range list {
			ids[i] = s.ID
		}
		return ids
	}

	// Arrange scratches into [b, d, a] (with duplicate and missing ID ignored).
	var resp struct {
		Order []string `json:"order"`
	}
	postJSON(t, c, ts.URL+"/api/scratch/order", map[string]any{
		"order": []string{b.ID, "scratch_missing1", d.ID, b.ID, a.ID},
	}, &resp)
	want := []string{b.ID, d.ID, a.ID}
	if strings.Join(resp.Order, ",") != strings.Join(want, ",") {
		t.Fatalf("order response = %v, want %v", resp.Order, want)
	}
	if got := listIDs(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("list after reorder = %v, want %v", got, want)
	}

	// Editing and saving a scratch keeps its arranged position (does not jump to top).
	postJSON(t, c, ts.URL+"/api/scratch/save", map[string]any{"id": a.ID, "sql": "SELECT 99\n"}, nil)
	if got := listIDs(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("list after saving %s = %v, want %v", a.ID, got, want)
	}

	// Updating metadata preserves order, and reordering preserves metadata.
	var updated scratchView
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{
		"id": b.ID, "description": "step 0", "tag": "etracker", "protected": true,
	}, &updated)
	if got := listIDs(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("list after meta update = %v, want %v", got, want)
	}
	want2 := []string{a.ID, b.ID, d.ID}
	postJSON(t, c, ts.URL+"/api/scratch/order", map[string]any{"order": want2}, &resp)
	var gotB scratchFile
	getJSON(t, c, ts.URL+"/api/scratch/file?id="+b.ID, &gotB)
	if gotB.Description != "step 0" || gotB.Tag != "etracker" || !gotB.Protected {
		t.Fatalf("reorder dropped metadata on b: %+v", gotB.scratchView)
	}
	if got := listIDs(); strings.Join(got, ",") != strings.Join(want2, ",") {
		t.Fatalf("list after second reorder = %v, want %v", got, want2)
	}

	// A newly created scratch appears at the top ahead of ordered scratches.
	var newest scratchFile
	postJSON(t, c, ts.URL+"/api/scratch/create", map[string]any{"form": "empty", "project": "p"}, &newest)
	wantWithNew := []string{newest.ID, a.ID, b.ID, d.ID}
	if got := listIDs(); strings.Join(got, ",") != strings.Join(wantWithNew, ",") {
		t.Fatalf("list with new scratch = %v, want %v", got, wantWithNew)
	}

	// Deleting a scratch prunes it from order in meta.json.
	postJSON(t, c, ts.URL+"/api/scratch/delete", map[string]any{"id": d.ID}, nil)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("read meta.json: %v", err)
	}
	if strings.Contains(string(data), d.ID) {
		t.Errorf("deleted scratch %s still in meta.json: %s", d.ID, data)
	}
	wantAfterDel := []string{newest.ID, a.ID, b.ID}
	if got := listIDs(); strings.Join(got, ",") != strings.Join(wantAfterDel, ",") {
		t.Fatalf("list after delete = %v, want %v", got, wantAfterDel)
	}

	// Reject invalid scratch IDs.
	res, err := c.Post(ts.URL+"/api/scratch/order", "application/json", strings.NewReader(`{"order":["../escape"]}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("POST /api/scratch/order accepted invalid ID")
	}

	// Clearing metadata and order removes meta.json.
	postJSON(t, c, ts.URL+"/api/scratch/meta", map[string]any{
		"id": b.ID, "description": "", "tag": "", "protected": false,
	}, &updated)
	postJSON(t, c, ts.URL+"/api/scratch/order", map[string]any{"order": []string{}}, &resp)
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Errorf("meta.json should be removed when metadata and order are empty, stat err = %v", err)
	}

	// Corrupt meta.json is not overwritten by reorder.
	const corrupt = `{"order": [`
	if err := os.WriteFile(metaPath, []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = c.Post(ts.URL+"/api/scratch/order", "application/json", strings.NewReader(`{"order":["`+a.ID+`"]}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("order succeeded despite corrupt meta.json")
	}
	if raw, err := os.ReadFile(metaPath); err != nil || string(raw) != corrupt {
		t.Errorf("corrupt meta.json was modified: %q, %v", raw, err)
	}
}
