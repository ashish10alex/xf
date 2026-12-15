package web

// Scratch query metadata: optional description, group tag, deletion
// protection, and manual display order, kept in meta.json beside the scratch
// SQL files and runs.json. Scratches with none of these set have no entry in
// meta.json.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	// scratchPropsFile holds user-set scratch metadata in the scratches' folder.
	scratchPropsFile    = "meta.json"
	maxScratchDescRunes = 500
	maxScratchTagRunes  = 80
)

// scratchPropsMu orders reads, writes, and protected-delete checks on meta.json.
var scratchPropsMu sync.Mutex

// scratchProps is the user-set metadata for one scratch.
type scratchProps struct {
	Description string `json:"description,omitempty"`
	Tag         string `json:"tag,omitempty"`
	Protected   bool   `json:"protected,omitempty"`
}

func (x scratchProps) empty() bool {
	return x.Description == "" && x.Tag == "" && !x.Protected
}

type scratchPropsDoc struct {
	Scratches map[string]scratchProps `json:"scratches,omitempty"`
	Order     []string                `json:"order,omitempty"`
}

func (d scratchPropsDoc) empty() bool {
	return len(d.Scratches) == 0 && len(d.Order) == 0
}

func (p *projectState) propsPath() string {
	return filepath.Join(p.scratchFolder(), scratchPropsFile)
}

// readPropsDocLocked reads meta.json. A missing file is an empty document; any
// read or parse error is returned so callers never silently drop deletion
// protection or overwrite corrupt metadata.
func (p *projectState) readPropsDocLocked() (scratchPropsDoc, error) {
	path := p.propsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return scratchPropsDoc{Scratches: map[string]scratchProps{}}, nil
		}
		return scratchPropsDoc{}, fmt.Errorf("read scratch metadata (%s): %w", path, err)
	}
	var doc scratchPropsDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return scratchPropsDoc{}, fmt.Errorf("parse scratch metadata (%s): %w", path, err)
	}
	if doc.Scratches == nil {
		doc.Scratches = map[string]scratchProps{}
	}
	return doc, nil
}

// writePropsDocLocked replaces meta.json atomically with 0644 permissions, or
// removes it when empty.
func (p *projectState) writePropsDocLocked(doc scratchPropsDoc) error {
	path := p.propsPath()
	if doc.empty() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	dir := p.scratchFolder()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if p.scratchDirAbs == "" {
		ignore := filepath.Join(dir, ".gitignore")
		if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(ignore, []byte("# scratch queries xf web made: not for git\n*\n"), 0o644)
		}
	}
	if len(doc.Scratches) == 0 {
		doc.Scratches = nil
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o644) // CreateTemp makes it 0600
	return os.Rename(tmp.Name(), path)
}

// allScratchMeta returns the metadata document for listing; on a corrupt or
// unreadable meta.json it falls back to empty so listing still works.
func (p *projectState) allScratchMeta() scratchPropsDoc {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	doc, err := p.readPropsDocLocked()
	if err != nil {
		return scratchPropsDoc{Scratches: map[string]scratchProps{}}
	}
	return doc
}

func (p *projectState) scratchPropsOf(id string) scratchProps {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	doc, err := p.readPropsDocLocked()
	if err != nil {
		return scratchProps{}
	}
	return doc.Scratches[id]
}

// deleteScratchFile atomically verifies a scratch is not protected, removes
// its SQL file, and cleans up its metadata and order entries under
// scratchPropsMu.
func (p *projectState) deleteScratchFile(id, path string) error {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	doc, err := p.readPropsDocLocked()
	if err != nil {
		return err
	}
	if doc.Scratches[id].Protected {
		return errors.New("this scratch is protected: unprotect it before deleting")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	changed := false
	if _, ok := doc.Scratches[id]; ok {
		delete(doc.Scratches, id)
		changed = true
	}
	if len(doc.Order) > 0 {
		filtered := slices.DeleteFunc(doc.Order, func(x string) bool { return x == id })
		if len(filtered) != len(doc.Order) {
			doc.Order = filtered
			changed = true
		}
	}
	if changed {
		_ = p.writePropsDocLocked(doc)
	}
	return nil
}

func cleanSingleLine(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// scratchUpdateMeta updates a scratch's optional description, group tag, and
// protection state. Omitted fields keep their current values.
func (p *projectState) scratchUpdateMeta(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string  `json:"id"`
		Description *string `json:"description"`
		Tag         *string `json:"tag"`
		Protected   *bool   `json:"protected"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	path, ok := p.scratchPath(req.ID)
	if !ok {
		writeError(w, errors.New("not a scratch: "+req.ID))
		return
	}
	var desc, tag string
	if req.Description != nil {
		desc = cleanSingleLine(*req.Description)
		if utf8.RuneCountInString(desc) > maxScratchDescRunes {
			writeError(w, errors.New("a scratch description is 500 characters at most"))
			return
		}
	}
	if req.Tag != nil {
		tag = cleanSingleLine(*req.Tag)
		if utf8.RuneCountInString(tag) > maxScratchTagRunes {
			writeError(w, errors.New("a scratch tag is 80 characters at most"))
			return
		}
	}

	scratchPropsMu.Lock()
	if _, err := os.Stat(path); err != nil {
		scratchPropsMu.Unlock()
		writeError(w, err)
		return
	}
	doc, err := p.readPropsDocLocked()
	if err != nil {
		scratchPropsMu.Unlock()
		writeError(w, err)
		return
	}
	cur := doc.Scratches[req.ID]
	if req.Description != nil {
		cur.Description = desc
	}
	if req.Tag != nil {
		cur.Tag = tag
	}
	if req.Protected != nil {
		cur.Protected = *req.Protected
	}
	if cur.empty() {
		delete(doc.Scratches, req.ID)
	} else {
		doc.Scratches[req.ID] = cur
	}
	err = p.writePropsDocLocked(doc)
	scratchPropsMu.Unlock()
	if err != nil {
		writeError(w, err)
		return
	}

	f, err := p.readScratchWithProps(req.ID, cur)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, f.scratchView)
}

// scratchReorder persists the user's arranged display order of scratches in
// meta.json. Invalid IDs are rejected; nonexistent or duplicate IDs are
// dropped while preserving existing scratch metadata.
func (p *projectState) scratchReorder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Order []string `json:"order"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	seen := make(map[string]bool, len(req.Order))
	candidates := make([]string, 0, len(req.Order))
	for _, id := range req.Order {
		if !scratchIDRe.MatchString(id) {
			writeError(w, errors.New("not a scratch: "+id))
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		candidates = append(candidates, id)
	}

	scratchPropsMu.Lock()
	doc, err := p.readPropsDocLocked()
	if err != nil {
		scratchPropsMu.Unlock()
		writeError(w, err)
		return
	}
	order := make([]string, 0, len(candidates))
	for _, id := range candidates {
		path, ok := p.scratchPath(id)
		if !ok {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			order = append(order, id)
		}
	}
	doc.Order = order
	err = p.writePropsDocLocked(doc)
	scratchPropsMu.Unlock()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, struct {
		Order []string `json:"order"`
	}{Order: order})
}
