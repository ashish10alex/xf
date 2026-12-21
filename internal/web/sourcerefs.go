package web

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ashish10alex/xf/internal/navigate"
	"github.com/ashish10alex/xf/internal/project"
)

// referenceView is one place a file refers to a table: line counts from 0,
// col and len are UTF-16 units in it. Before, Text and After are its line
// as a list shows it.
type referenceView struct {
	Line   int    `json:"line"`
	Col    int    `json:"col"`
	Len    int    `json:"len"`
	Before string `json:"before"`
	Text   string `json:"text"`
	After  string `json:"after"`
	// Kind is "ref", "raw" (a literal project.dataset.table), "self", or
	// "depends": the compile says the file depends on the table, but xf
	// finds no ref() to it there (navigate.ReferenceDepends).
	Kind string `json:"kind"`
}

type referenceFile struct {
	File string `json:"file"`
	// Action is the file's first action, "" when it is no action's.
	Action project.ActionID `json:"action,omitempty"`
	Refs   []referenceView  `json:"refs"`
}

// referencesView is what refers to the tables the ref at the cursor does.
type referencesView struct {
	// Tables are the tables' ids, several for an ambiguous ref(); none when
	// the cursor is on no table xf knows. From and To bound the ref asked
	// about, in the text.
	Tables []string        `json:"tables"`
	From   int             `json:"from"`
	To     int             `json:"to"`
	Files  []referenceFile `json:"files"`
}

// sourceReferences answers with everywhere the project refers to the table
// referred to at offset in the text, as xf lsp's references do.
func (p *projectState) sourceReferences(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	abs, ok := p.readSourceRequest(w, r, &req)
	if !ok {
		return
	}
	np := p.navProject()
	// The text as the pane shows it, which the lines and columns are of.
	np.ReadFile = func(path string) ([]byte, error) {
		f, err := readSource(path)
		if err != nil {
			return nil, err
		}
		return []byte(f.text()), nil
	}
	v := referencesView{Tables: []string{}, Files: []referenceFile{}}
	at, files := navigate.References(np, abs, []byte(req.Text), byteAt(req.Text, req.Offset))
	for _, t := range at {
		if id := string(t.Target.ID()); !slices.Contains(v.Tables, id) {
			v.Tables = append(v.Tables, id)
		}
		v.From, v.To = unitsAt(req.Text, t.Start), unitsAt(req.Text, t.End)
	}
	actions := p.fileActions()
	for _, f := range files {
		rel, err := filepath.Rel(p.deps.Root, f.File)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue // the pane shows the project's files only
		}
		file := filepath.ToSlash(rel)
		out := referenceFile{File: file, Action: actions[file].first}
		text, from, line := string(f.Text), 0, 0
		for _, ref := range f.Refs {
			ls, le, n := lineAt(text, ref.Start, from, line)
			from, line = ls, n
			end := min(ref.End, le) // a call over several lines shows its first
			before, after := around(text[ls:ref.Start], text[end:le])
			out.Refs = append(out.Refs, referenceView{
				Line: n, Col: unitsAt(text[ls:ref.Start], ref.Start-ls), Len: unitsAt(text[ref.Start:end], end-ref.Start),
				Before: before, Text: text[ref.Start:end], After: after,
				Kind: [...]string{"ref", "raw", "self", "depends"}[ref.Kind],
			})
		}
		v.Files = append(v.Files, out)
	}
	writeJSON(w, v)
}
