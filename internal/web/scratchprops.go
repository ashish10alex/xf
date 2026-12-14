package web

// Scratch query metadata: optional description, group tag, and deletion
// protection, kept in meta.json beside the scratch SQL files and runs.json.
// Scratches with none of these set have no entry in meta.json.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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
	Scratches map[string]scratchProps `json:"scratches"`
}

func (p *projectState) propsPath() string {
	return filepath.Join(p.scratchFolder(), scratchPropsFile)
}

// readPropsLocked reads meta.json. A missing file is an empty map; any read or
// parse error is returned so callers never silently drop deletion protection or
// overwrite corrupt metadata.
func (p *projectState) readPropsLocked() (map[string]scratchProps, error) {
	path := p.propsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]scratchProps{}, nil
		}
		return nil, fmt.Errorf("read scratch metadata (%s): %w", path, err)
	}
	var doc scratchPropsDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse scratch metadata (%s): %w", path, err)
	}
	if doc.Scratches == nil {
		return map[string]scratchProps{}, nil
	}
	return doc.Scratches, nil
}

// writePropsLocked replaces meta.json atomically with 0644 permissions, or
// removes it when empty.
func (p *projectState) writePropsLocked(m map[string]scratchProps) error {
	path := p.propsPath()
	if len(m) == 0 {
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
	data, err := json.MarshalIndent(scratchPropsDoc{Scratches: m}, "", "  ")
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

// allScratchProps returns the metadata map for listing; on a corrupt or
// unreadable meta.json it falls back to empty so listing still works.
func (p *projectState) allScratchProps() map[string]scratchProps {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	m, err := p.readPropsLocked()
	if err != nil {
		return map[string]scratchProps{}
	}
	return m
}

func (p *projectState) scratchPropsOf(id string) scratchProps {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	m, err := p.readPropsLocked()
	if err != nil {
		return scratchProps{}
	}
	return m[id]
}

// deleteScratchFile atomically verifies a scratch is not protected, removes
// its SQL file, and cleans up its metadata entry under scratchPropsMu.
func (p *projectState) deleteScratchFile(id, path string) error {
	scratchPropsMu.Lock()
	defer scratchPropsMu.Unlock()
	m, err := p.readPropsLocked()
	if err != nil {
		return err
	}
	if m[id].Protected {
		return errors.New("this scratch is protected: unprotect it before deleting")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, ok := m[id]; ok {
		delete(m, id)
		_ = p.writePropsLocked(m)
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
	m, err := p.readPropsLocked()
	if err != nil {
		scratchPropsMu.Unlock()
		writeError(w, err)
		return
	}
	cur := m[req.ID]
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
		delete(m, req.ID)
	} else {
		m[req.ID] = cur
	}
	err = p.writePropsLocked(m)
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
