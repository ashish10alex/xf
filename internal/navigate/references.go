package navigate

import (
	"bytes"
	"cmp"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/ashish10alex/xf/internal/project"
)

// ReferenceKind says how a file refers to a table.
type ReferenceKind int

const (
	// ReferenceRef is a ref() or resolve() call, or dbt's ref() or source().
	ReferenceRef ReferenceKind = iota
	// ReferenceRaw is a literal project.dataset.table in SQL.
	ReferenceRaw
	// ReferenceSelf is self(), or dbt's this, in the table's own file.
	ReferenceSelf
	// ReferenceDepends is an action the compile says depends on the table
	// from a file with none of the above: a config's dependencies, a macro
	// that holds the ref(), or a name built in code. It is placed at the
	// table's name in the file, else at the file's top.
	ReferenceDepends
)

// Reference is one place a file refers to a table: bytes [Start, End).
type Reference struct {
	Kind       ReferenceKind
	Start, End int
}

// FileReferences are a file's references, in file order.
type FileReferences struct {
	// File is an absolute path, and Text what was read of it, which the
	// references' offsets are into.
	File string
	Text []byte
	Refs []Reference
}

// References returns the tables referred to at offset in src, whose
// absolute path is file, and everywhere the project refers to them, ordered
// by path. A ref() that matches several actions looks for them all. at is
// empty when the cursor is on no table xf knows. src stands in for file's
// text on disk.
//
// p.ReadFile is called from several goroutines at once.
func References(p Project, file string, src []byte, offset int) (at []TableRef, files []FileReferences) {
	if offset < 0 || offset > len(src) {
		return nil, nil
	}
	if at = TableRefsAt(p, file, src, offset); len(at) == 0 {
		// A ref() outside Jinja, in a dbt project's YAML or Python.
		for _, r := range tableRefsAnywhere(p, file, src, nil) {
			if offset >= r.Start && offset <= r.End {
				at = append(at, r)
			}
		}
	}
	if len(at) == 0 {
		return nil, nil
	}

	want := map[project.ActionID]bool{}
	names := map[string]bool{}
	own := map[string]bool{} // the files that define them, which may say self()
	for _, r := range at {
		want[r.Target.ID()] = true
		names[r.Target.Name] = true
		if a := r.Action; a != nil {
			if a.CanonicalTarget.Name != "" {
				names[a.CanonicalTarget.Name] = true
			}
			if a.DbtName != nil {
				names[a.DbtName.Name] = true
			}
			if a.FileName != "" {
				own[p.abs(a.FileName)] = true
			}
		}
	}

	read := func(path string) ([]byte, error) {
		if path == file {
			return src, nil
		}
		return p.read(path)
	}
	paths := p.referringFiles()
	if !slices.Contains(paths, file) {
		paths = append(paths, file)
	}
	found := make([]FileReferences, len(paths))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), 8) {
		wg.Go(func() {
			for i := range next {
				text, err := read(paths[i])
				if err != nil || !own[paths[i]] && !containsAny(text, names) {
					continue
				}
				found[i] = FileReferences{File: paths[i], Text: text, Refs: refsTo(want, tableRefsAnywhere(p, paths[i], text, names))}
			}
		})
	}
	for i := range paths {
		next <- i
	}
	close(next)
	wg.Wait()

	files = slices.DeleteFunc(found, func(f FileReferences) bool { return len(f.Refs) == 0 })
	files = append(files, p.unplacedDependents(at, want, names, files, read)...)
	slices.SortFunc(files, func(a, b FileReferences) int { return cmp.Compare(a.File, b.File) })
	return at, files
}

// abs is the absolute path of a file named relative to the root, with
// forward slashes, as compile output names them.
func (p Project) abs(rel string) string { return filepath.Join(p.Root, filepath.FromSlash(rel)) }

func containsAny(text []byte, names map[string]bool) bool {
	for n := range names {
		if bytes.Contains(text, []byte(n)) {
			return true
		}
	}
	return false
}

// refsTo are the references among refs to a table in want, one for each
// place: an ambiguous ref() is several TableRefs at one.
func refsTo(want map[project.ActionID]bool, refs []TableRef) []Reference {
	var out []Reference
	for _, r := range refs {
		if !want[r.Target.ID()] || len(out) > 0 && out[len(out)-1].Start == r.Start {
			continue
		}
		kind := ReferenceRef
		switch r.Source {
		case SourceRaw:
			kind = ReferenceRaw
		case SourceSelf:
			kind = ReferenceSelf
		}
		out = append(out, Reference{Kind: kind, Start: r.Start, End: r.End})
	}
	return out
}

// tableRefsAnywhere is TableRefs, with the calls it leaves out: ref() and
// resolve() in a Dataform JavaScript file, and ref() and source() in a dbt
// project's YAML (an exposure's depends_on, a unit test's input) and
// Python. Of those calls it looks up only the ones naming one of names, or
// all of them for nil.
func tableRefsAnywhere(p Project, file string, src []byte, names map[string]bool) []TableRef {
	out := TableRefs(p, file, src)
	add := func(actions []*project.Action, start, end int) {
		for _, a := range actions {
			out = append(out, TableRef{Source: SourceRef, Target: a.Target, Action: a, Start: start, End: end})
		}
	}
	switch {
	case p.Graph == nil:
	case p.Dbt && !strings.EqualFold(filepath.Ext(file), ".sql"):
		tags := jinjaTags(src)
		for _, c := range bareDbtCalls(src) {
			r, ok := parseDbtCall(c)
			if !ok || names != nil && !names[r.Name] || inTags(tags, c.Start) {
				continue
			}
			add(dbtMatches(p, r, file), c.Start, c.End)
		}
	case !p.Dbt && isJSFile(file):
		inComment := commentChecker(src)
		for _, c := range findRefCalls(src) {
			want, ok := parseRefArgs(string(src[c.argStart:c.argEnd]))
			if !ok || names != nil && !names[want.Name] || inComment(c.start) {
				continue
			}
			add(refMatches(p, want), c.start, c.end)
		}
	}
	slices.SortStableFunc(out, func(a, b TableRef) int { return a.Start - b.Start })
	return out
}

// bareDbtCalls finds the ref() and source() calls of a file that isn't a
// template, leaving out lines commented with #.
func bareDbtCalls(src []byte) []jinjaCall {
	var out []jinjaCall
	for i := 0; i < len(src); {
		rel := bytes.IndexByte(src[i:], '(')
		if rel < 0 {
			break
		}
		open := i + rel
		i = open + 1
		start := open
		for start > 0 && isWordByte(src[start-1]) {
			start--
		}
		if fn := string(src[start:open]); fn != "ref" && fn != "source" {
			continue
		}
		if line := bytes.TrimLeft(src[lineStart(src, start):start], " \t"); bytes.HasPrefix(line, []byte("#")) {
			continue
		}
		end := bytes.IndexByte(src[open:], ')')
		if end < 0 {
			break
		}
		end += open + 1
		if calls := jinjaCalls(src, start, end); len(calls) == 1 && calls[0].Closed {
			out = append(out, calls[0])
			i = end
		}
	}
	return out
}

// referringFiles lists the files that can refer to a table, as absolute
// paths: a Dataform project's definitions/ and includes/, and in a dbt
// project the folders its own models, macros, tests and the like are in,
// so what dbt writes (target/) and installs (dbt_packages/) is left out.
func (p Project) referringFiles() []string {
	tops := map[string]bool{}
	exts := []string{".sqlx", ".js"}
	if !p.Dbt {
		tops["definitions"], tops["includes"] = true, true
	} else if p.Graph != nil {
		exts = []string{".sql", ".yml", ".yaml", ".py"}
		add := func(file string) {
			if top, _, _ := strings.Cut(file, "/"); top != "" && top != ".." && top != "dbt_packages" {
				tops[top] = true
			}
		}
		for _, a := range p.Graph.Actions {
			if a.DbtName == nil || a.DbtName.Package == p.Graph.Package {
				add(a.FileName)
			}
		}
		for _, m := range p.Graph.Macros {
			if m.Package == p.Graph.Package {
				add(m.FileName)
			}
		}
	}
	var out []string
	for top := range tops {
		_ = filepath.WalkDir(p.abs(top), func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return nil // a folder that isn't there, or can't be read
			case d.IsDir():
				if name := d.Name(); name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			case d.Type().IsRegular() && slices.Contains(exts, strings.ToLower(filepath.Ext(path))):
				out = append(out, path)
			}
			return nil
		})
	}
	return out
}

// unplacedDependents are the files of the actions that depend on a table
// of at, by the compile, and that none of files is: one ReferenceDepends
// each. The tests and assertions made from a table's own config, which are
// part of it, don't count.
func (p Project) unplacedDependents(at []TableRef, want map[project.ActionID]bool, names map[string]bool, files []FileReferences, read func(string) ([]byte, error)) []FileReferences {
	if p.Graph == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f.File] = true
	}
	var out []FileReferences
	for _, r := range at {
		if r.Action == nil {
			continue
		}
		for _, d := range p.Graph.Dependents(r.Action.ID) {
			if d.FileName == "" || d.ParentAction != nil && want[d.ParentAction.ID()] {
				continue
			}
			if h := p.Graph.HomeAction(d); h != nil && want[h.Target.ID()] {
				continue
			}
			path := p.abs(d.FileName)
			if seen[path] {
				continue
			}
			seen[path] = true
			text, err := read(path)
			if err != nil {
				continue
			}
			start, end := nameIn(text, names)
			out = append(out, FileReferences{File: path, Text: text, Refs: []Reference{{Kind: ReferenceDepends, Start: start, End: end}}})
		}
	}
	return out
}

// nameIn is the first place text has one of names, in quotes if any is,
// else as a word; 0, 0 when it has none.
func nameIn(text []byte, names map[string]bool) (start, end int) {
	quoted, best := false, -1
	for name := range names {
		for i := 0; name != ""; {
			rel := bytes.Index(text[i:], []byte(name))
			if rel < 0 {
				break
			}
			s, e := i+rel, i+rel+len(name)
			i = e
			if s > 0 && isWordByte(text[s-1]) || e < len(text) && isWordByte(text[e]) {
				continue
			}
			q := s > 0 && e < len(text) && text[s-1] == text[e] && bytes.IndexByte([]byte("\"'`"), text[e]) >= 0
			if best < 0 || q && !quoted || q == quoted && s < best {
				quoted, best, end = q, s, e
			}
		}
	}
	if best < 0 {
		return 0, 0
	}
	return best, end
}
