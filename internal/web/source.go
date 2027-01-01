package web

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/deferral"
	"github.com/ashish10alex/xf/internal/diagnose"
	"github.com/ashish10alex/xf/internal/gitscm"
	"github.com/ashish10alex/xf/internal/navigate"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// The source pane edits the file of the selected action. A save names the
// hash of the text the page loaded, and is refused when the file on disk
// is no longer that text: another editor, a git checkout or a formatter
// changed it, and writing would lose their change. Any text file inside
// the project can be read and written, outside .git (ADR 0006); only an
// action's file gets completion, refs and the dry run's marks.

const (
	// maxSourceBytes is the largest text file the pane edits.
	maxSourceBytes = 2 << 20
	// maxSourceBody bounds a request that carries a file's text.
	maxSourceBody = maxSourceBytes + 1<<16
	// maxImageBytes is the largest image file the pane previews.
	maxImageBytes = 50 << 20
)

// minSourceAutosaveMs is the shortest wait before an autosave: each save
// compiles the project.
const minSourceAutosaveMs = 500

// autosaveMs is the wait the page autosaves after: ms, at least
// minSourceAutosaveMs, or 0 for off.
func autosaveMs(ms int) int {
	if ms <= 0 {
		return 0
	}
	return max(ms, minSourceAutosaveMs)
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// errNotSource is a path the pane may not touch, and errNotAction a file
// without an action, which has no refs or completions.
var (
	errNotSource = errors.New("not a file in the project")
	errNotAction = errors.New("not the file of one of the project's actions")
)

// sourceImage describes an image file shown in the source pane's preview.
// Source is true when the file also has editable text in Text (an SVG within
// maxSourceBytes), so the pane can switch between preview and source.
type sourceImage struct {
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	Source bool   `json:"source,omitempty"`
}

// sourceView is a file as the source pane edits it: its text with "\n"
// line ends and no byte-order mark, and the hash of its bytes on disk.
type sourceView struct {
	File string `json:"file"`
	Text string `json:"text"`
	Hash string `json:"hash"`
	// Lang is "sqlx", "js", "sql", "json", "yaml", "toml", "python",
	// "shell", "hcl" (Terraform), "markdown", "typescript", "go", "rust",
	// "css", "html", "dockerfile", or "" for anything else.
	Lang string `json:"lang"`
	// ReadOnly is why the file can't be saved from the pane, "" when it
	// can.
	ReadOnly string `json:"readOnly,omitempty"`
	// Base is the file as git's index has it, which the pane marks the
	// changes since, as gitsigns does: "" for a file git doesn't track
	// yet, all of it new; nil with nothing to compare with (not in a
	// repository, an ignored file, no git).
	Base *string `json:"base,omitempty"`
	// BaseStamp identifies the git index state Base came from, so checkDisk
	// can skip spawning git when neither the file nor the index changed.
	BaseStamp string `json:"baseStamp,omitempty"`
	// BasePending is set when Base was left out to return the file's text
	// without spawning git; the page fetches /api/source/base next.
	BasePending bool `json:"basePending,omitempty"`
	// Image is set for image files the pane previews directly.
	Image *sourceImage `json:"image,omitempty"`
}

// sourceUnchangedView is /api/source's answer when ?ifHash matches the file's
// bytes on disk: it omits Text, and omits Base (without spawning git) unless
// ?ifBase names a stale git index stamp.
type sourceUnchangedView struct {
	Unchanged   bool    `json:"unchanged"`
	Hash        string  `json:"hash"`
	Base        *string `json:"base,omitempty"`
	BaseChanged bool    `json:"baseChanged,omitempty"`
	BaseStamp   string  `json:"baseStamp,omitempty"`
}

// sourceFile is a file's bytes and how they are written.
type sourceFile struct {
	raw  []byte
	bom  bool
	crlf bool
	// why is why it can't be saved: mixed line ends, not UTF-8, too big.
	why string
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hashFile is hashOf for the file at path, streaming so large images don't
// sit in memory.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// parseSource works out how raw file bytes are written.
func parseSource(raw []byte) *sourceFile {
	f := &sourceFile{raw: raw}
	body := raw
	if bytes.HasPrefix(body, utf8BOM) {
		f.bom, body = true, body[len(utf8BOM):]
	}
	crlf, lf, cr := bytes.Count(body, []byte("\r\n")), bytes.Count(body, []byte("\n")), bytes.Count(body, []byte("\r"))
	switch {
	case len(raw) > maxSourceBytes:
		f.why = "too big to edit here"
	case !utf8.Valid(body):
		f.why = "not UTF-8"
	case cr != crlf || (crlf > 0 && crlf != lf):
		f.why = "mixed line endings"
	}
	f.crlf = crlf > 0 && crlf == lf && cr == crlf
	return f
}

// readSource reads the file at path and works out how it is written.
func readSource(path string) (*sourceFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseSource(raw), nil
}

// text is the file as the pane edits it.
func (f *sourceFile) text() string {
	body := f.raw
	if f.bom {
		body = body[len(utf8BOM):]
	}
	if f.crlf {
		body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	}
	return string(body)
}

// encode is text written as the file is: its line ends and byte-order mark.
func (f *sourceFile) encode(text string) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if f.crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if f.bom {
		return append(append([]byte{}, utf8BOM...), text...)
	}
	return []byte(text)
}

func langOf(file string) string {
	if base := strings.ToLower(filepath.Base(file)); base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") {
		return "dockerfile"
	}
	switch strings.ToLower(filepath.Ext(file)) {
	case ".sqlx":
		return "sqlx"
	case ".js", ".mjs", ".cjs", ".jsx":
		return "js"
	case ".ts", ".mts", ".cts", ".tsx":
		return "typescript"
	case ".go":
		return "go"
	case ".rs":
		return "rust"
	case ".css", ".scss", ".less":
		return "css"
	case ".html", ".htm":
		return "html"
	case ".sql":
		return "sql"
	case ".json", ".ipynb":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".py", ".pyi":
		return "python"
	case ".sh", ".bash", ".zsh":
		return "shell"
	case ".tf", ".tfvars", ".hcl":
		return "hcl"
	case ".md", ".markdown":
		return "markdown"
	case ".dockerfile":
		return "dockerfile"
	}
	return ""
}

// gitBaseStamp returns a stable token for path's git index state without
// spawning git: "none" outside a repository, "missing" when a repository has
// no index yet, "<size>:<modNano>" once the index has settled, or "" when git
// environment overrides or a freshly written index prevent safe reuse.
func gitBaseStamp(path string) string {
	for _, v := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_CEILING_DIRECTORIES"} {
		if os.Getenv(v) != "" {
			return ""
		}
	}
	index := indexOf(filepath.Dir(path))
	if index == "" {
		return "none"
	}
	fi, err := os.Stat(index)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing"
		}
		return ""
	}
	if time.Since(fi.ModTime()) < baseSettle {
		return ""
	}
	return strconv.FormatInt(fi.Size(), 10) + ":" + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
}

func gitBaseWithStamp(path string) (*string, string) {
	before := gitBaseStamp(path)
	if before == "none" {
		return nil, "none"
	}
	base := gitBase(path)
	if before != "" && gitBaseStamp(path) == before {
		return base, before
	}
	return base, ""
}

func (p *projectState) viewOf(file, path string, f *sourceFile) sourceView {
	return p.viewOfWithBase(file, path, f, false)
}

func (p *projectState) viewOfWithBase(file, path string, f *sourceFile, cachedOnly bool) sourceView {
	v := sourceView{File: file, Text: f.text(), Hash: hashOf(f.raw), Lang: langOf(file), ReadOnly: f.why}
	if why := p.libraryWhy(path); why != "" {
		// An installed package's file, which gd showed (ADR 0018).
		v.ReadOnly = why
		return v
	}
	if strings.EqualFold(filepath.Ext(file), ".svg") {
		v.Image = &sourceImage{MIME: "image/svg+xml", Size: int64(len(f.raw)), Source: true}
	}
	if len(f.raw) <= maxSourceBytes {
		if cachedOnly {
			before := gitBaseStamp(path)
			if text, ok, pending := cachedGitBase(path); ok {
				v.Base = &text
				if before != "" && gitBaseStamp(path) == before {
					v.BaseStamp = before
				}
			} else if pending {
				v.BasePending = true
			} else {
				v.BaseStamp = "none"
			}
		} else {
			v.Base, v.BaseStamp = gitBaseWithStamp(path)
		}
	}
	return v
}

// projectPath is where file (relative to the root, with forward slashes)
// is in the project: the folder it is in with links followed, and its own
// name, a link not followed. The file needn't exist, nor the folders it
// would be in, but the nearest of them that does must be in the project,
// and none of it in .git.
func (p *projectState) projectPath(file string) (string, error) {
	if file == "" || strings.Contains(file, "\\") || strings.HasPrefix(file, "/") || filepath.IsAbs(filepath.FromSlash(file)) {
		return "", errNotSource
	}
	for part := range strings.SplitSeq(file, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return "", errNotSource
		}
	}
	root, err := filepath.EvalSymlinks(p.deps.Root)
	if err != nil {
		return "", err
	}
	path := filepath.Join(p.deps.Root, filepath.FromSlash(file))
	have, rest := filepath.Dir(path), filepath.Base(path)
	for {
		if _, err := os.Lstat(have); err == nil {
			break
		}
		parent := filepath.Dir(have)
		if parent == have {
			return "", errNotSource
		}
		rest = filepath.Join(filepath.Base(have), rest)
		have = parent
	}
	real, err := filepath.EvalSymlinks(have)
	if err != nil || !inside(root, real) {
		return "", errNotSource
	}
	return filepath.Join(real, rest), nil
}

// inside says whether path is root or in it, and not in its .git; both
// have their links followed.
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return !strings.EqualFold(top, ".git")
}

// sourcePath is where file is on disk, its links followed, when it is a
// regular file in the project (see projectPath). A valid project path that
// is not on disk returns os.ErrNotExist so the page can tell a deleted file
// from a forbidden path.
func (p *projectState) sourcePath(file string) (string, error) {
	entry, err := p.projectPath(file)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(p.deps.Root)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(entry); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", errNotSource
	}
	path, err := filepath.EvalSymlinks(entry)
	if err != nil || !inside(root, path) {
		return "", errNotSource
	}
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return "", errNotSource
	}
	return path, nil
}

// actionSourcePath is sourcePath for the file of one of the graph's
// actions: completion, refs and the like only work there.
func (p *projectState) actionSourcePath(file string) (string, error) {
	g := p.graph()
	if g == nil {
		return "", errors.New("no compile result yet")
	}
	if len(g.ActionsInFile(file)) == 0 {
		return "", errNotAction
	}
	return p.sourcePath(file)
}

// sourceError answers a failed source request: 403 for a path the pane
// may not touch, 404 for one no longer on disk.
func sourceError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotSource) || errors.Is(err, errNotAction) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(errorView{Error: "file is no longer on disk", Kind: "deleted"})
		return
	}
	writeError(w, err)
}

// readSourceJSON decodes a request that carries a file's text.
func readSourceJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSourceBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func (p *projectState) unchangedSource(full, hash string, hasIfBase bool, ifBase string, withBase bool) sourceUnchangedView {
	res := sourceUnchangedView{Unchanged: true, Hash: hash}
	if !withBase || !hasIfBase || p.libraryWhy(full) != "" {
		return res
	}
	stamp := gitBaseStamp(full)
	if stamp != "" && stamp == ifBase {
		return res
	}
	base, nextStamp := gitBaseWithStamp(full)
	res.Base = base
	res.BaseChanged = true
	res.BaseStamp = nextStamp
	return res
}

// readSourceView reads file from disk into a sourceView. With cachedOnly, it
// skips spawning git and marks BasePending when a git base isn't cached yet.
// With allowBinaryImage=false, non-SVG images return errNotSource so /api/boot
// never hashes multi-megabyte binary images.
func (p *projectState) readSourceView(file string, cachedOnly, allowLibrary, allowBinaryImage bool) (sourceView, error) {
	v, _, err := p.readSourceViewOrUnchanged(file, cachedOnly, allowLibrary, allowBinaryImage, "", false, "")
	return v, err
}

func (p *projectState) readSourceViewOrUnchanged(file string, cachedOnly, allowLibrary, allowBinaryImage bool, ifHash string, hasIfBase bool, ifBase string) (sourceView, *sourceUnchangedView, error) {
	if file == "" {
		return sourceView{}, nil, errNotSource
	}
	var (
		full string
		ok   bool
		err  error
	)
	if allowLibrary {
		full, ok = p.libraryFile(file)
	}
	if !ok {
		full, err = p.sourcePath(file)
		if err != nil {
			return sourceView{}, nil, err
		}
	}
	fi, err := os.Stat(full)
	if err != nil {
		return sourceView{}, nil, err
	}
	ext := strings.ToLower(filepath.Ext(file))
	if mime, isImg := markdownImageTypes[ext]; isImg && !ok {
		if ext == ".svg" && fi.Size() <= maxSourceBytes {
			raw, err := os.ReadFile(full)
			if err != nil {
				return sourceView{}, nil, err
			}
			if !isBinary(raw) {
				if ifHash != "" && hashOf(raw) == ifHash {
					u := p.unchangedSource(full, ifHash, hasIfBase, ifBase, true)
					return sourceView{}, &u, nil
				}
				return p.viewOfWithBase(file, full, parseSource(raw), cachedOnly), nil, nil
			}
		}
		if !allowBinaryImage {
			return sourceView{}, nil, errNotSource
		}
		if fi.Size() > maxImageBytes {
			return sourceView{}, nil, errors.New(file + " is too big to show here (" + strconv.FormatInt(fi.Size()>>20, 10) + " MB)")
		}
		hash, err := hashFile(full)
		if err != nil {
			return sourceView{}, nil, err
		}
		if ifHash != "" && hash == ifHash {
			u := p.unchangedSource(full, hash, hasIfBase, ifBase, false)
			return sourceView{}, &u, nil
		}
		return sourceView{
			File:  file,
			Hash:  hash,
			Image: &sourceImage{MIME: mime, Size: fi.Size()},
		}, nil, nil
	}
	if fi.Size() > maxSourceBytes {
		return sourceView{}, nil, errors.New(file + " is too big to show here (" + strconv.FormatInt(fi.Size()>>20, 10) + " MB)")
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return sourceView{}, nil, err
	}
	if isBinary(raw) {
		return sourceView{}, nil, errors.New(file + " isn't a text file")
	}
	if ifHash != "" && hashOf(raw) == ifHash {
		u := p.unchangedSource(full, ifHash, hasIfBase, ifBase, true)
		return sourceView{}, &u, nil
	}
	return p.viewOfWithBase(file, full, parseSource(raw), cachedOnly), nil, nil
}

// source answers with ?file as the pane edits it, or previews it when it is
// an image, or shows a library file pyrefly named (a path), read-only.
// With base=cached it returns only an already-cached git base (setting
// basePending when git has not been read yet) so opening a file never blocks
// on spawning git. With ifHash, a file whose bytes on disk still match returns
// a compact unchanged response without retransmitting its text.
func (p *projectState) source(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	file := q.Get("file")
	cachedOnly := q.Get("base") == "cached"
	v, unchanged, err := p.readSourceViewOrUnchanged(file, cachedOnly, true, true, q.Get("ifHash"), q.Has("ifBase"), q.Get("ifBase"))
	if err != nil {
		sourceError(w, err)
		return
	}
	if unchanged != nil {
		writeJSON(w, unchanged)
		return
	}
	writeJSON(w, v)
}

type sourceBaseView struct {
	Base      *string `json:"base"`
	BaseStamp string  `json:"baseStamp,omitempty"`
}

// sourceBase answers with ?file's git index base for gutter hunks, loaded
// after /api/boot or /api/source?base=cached has already rendered the file.
func (p *projectState) sourceBase(w http.ResponseWriter, r *http.Request) {
	file := r.URL.Query().Get("file")
	full, err := p.sourcePath(file)
	if err != nil {
		sourceError(w, err)
		return
	}
	if p.libraryWhy(full) != "" {
		writeJSON(w, sourceBaseView{})
		return
	}
	fi, err := os.Stat(full)
	if err != nil {
		sourceError(w, err)
		return
	}
	if fi.Size() > maxSourceBytes {
		writeJSON(w, sourceBaseView{})
		return
	}
	base, stamp := gitBaseWithStamp(full)
	writeJSON(w, sourceBaseView{Base: base, BaseStamp: stamp})
}

// readInitialSource reads file for /api/boot without spawning git so the
// project page can show the file on its first frame with no loading state.
// Non-SVG binary images are skipped so /api/boot never hashes large assets.
func (p *projectState) readInitialSource(file string) *sourceView {
	v, err := p.readSourceView(file, true, false, false)
	if err != nil {
		return nil
	}
	return &v
}

// isBinary says whether raw looks like something other than text: a NUL
// in its first 8 KB, as git decides.
func isBinary(raw []byte) bool {
	return bytes.IndexByte(raw[:min(len(raw), 8000)], 0) >= 0
}

// conflictView is a refused save's answer: the file as it is on disk now.
type conflictView struct {
	Error   string     `json:"error"`
	Kind    string     `json:"kind"`
	Current sourceView `json:"current"`
}

// sourceSave writes a file the pane edited, when it is still the text the
// pane loaded (hash); else it answers 409 with what is on disk. The write
// replaces the file in one step and keeps its line ends, byte-order mark
// and permissions. With recreate, a file deleted from disk is written back
// into the project (or answers 409 if it exists on disk again). The
// engine's watcher then compiles it.
func (p *projectState) sourceSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		File     string `json:"file"`
		Text     string `json:"text"`
		Hash     string `json:"hash"`
		Recreate bool   `json:"recreate"`
	}
	if !readSourceJSON(w, r, &req) {
		return
	}
	if req.Recreate {
		at, err := p.projectPath(req.File)
		if err != nil {
			sourceError(w, err)
			return
		}
		if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) {
			if len(req.Text) > maxSourceBytes {
				writeError(w, errors.New(req.File+" is too big to save here"))
				return
			}
			if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
				writeError(w, err)
				return
			}
			out := []byte(strings.ReplaceAll(req.Text, "\r\n", "\n"))
			f, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				if !errors.Is(err, os.ErrExist) {
					writeError(w, err)
					return
				}
				// Created concurrently: fall through to the normal path & hash check.
			} else {
				_, werr := f.Write(out)
				cerr := f.Close()
				if err := cmp.Or(werr, cerr); err != nil {
					_ = os.Remove(at)
					writeError(w, err)
					return
				}
				p.hub.send("files", struct{}{})
				writeJSON(w, p.viewOf(req.File, at, &sourceFile{raw: out}))
				return
			}
		} else if err != nil {
			sourceError(w, errNotSource)
			return
		}
	}
	path, err := p.sourcePath(req.File)
	if err != nil {
		sourceError(w, err)
		return
	}
	f, err := readSource(path)
	if err != nil {
		sourceError(w, err)
		return
	}
	if hashOf(f.raw) != req.Hash {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(conflictView{Error: req.File + " changed on disk", Kind: "conflict", Current: p.viewOf(req.File, path, f)})
		return
	}
	if why := cmp.Or(f.why, p.libraryWhy(path)); why != "" {
		writeError(w, errors.New(req.File+" can't be saved here: "+why))
		return
	}
	out := f.encode(req.Text)
	if err := replaceFile(path, out); err != nil {
		writeError(w, err)
		return
	}
	saved := &sourceFile{raw: out, bom: f.bom, crlf: f.crlf}
	writeJSON(w, p.viewOf(req.File, path, saved))
}

// sourceBlame answers with git blame of a file the pane shows, as the
// editor has it (text), for the inline blame of the cursor's line.
func (p *projectState) sourceBlame(w http.ResponseWriter, r *http.Request) {
	var req struct {
		File string `json:"file"`
		Text string `json:"text"`
	}
	if !readSourceJSON(w, r, &req) {
		return
	}
	path, err := p.sourcePath(req.File)
	if err != nil {
		sourceError(w, err)
		return
	}
	f, err := readSource(path)
	if err != nil {
		sourceError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), blameTimeout)
	defer cancel()
	b, err := gitscm.BlameOf(ctx, path, f.encode(req.Text))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, b)
}

// blameTimeout bounds git blame, which reads a file's whole history.
const blameTimeout = 15 * time.Second

// replaceFile writes data to path in one step: a temporary file beside it,
// renamed over it, with its permissions.
func replaceFile(path string, data []byte) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".xf-save-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, fi.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ---- completion, refs and diagnostics ----

// The page counts offsets in UTF-16 units, as JavaScript does; navigate
// and diagnose count bytes.

// byteAt is the byte offset of the UTF-16 offset u in s.
func byteAt(s string, u int) int {
	n := 0
	for i, r := range s {
		if n >= u {
			return i
		}
		n += utf16Len(r)
	}
	return len(s)
}

// unitsAt is the UTF-16 offset of the byte offset b in s.
func unitsAt(s string, b int) int {
	n := 0
	for i, r := range s {
		if i >= b {
			break
		}
		n += utf16Len(r)
	}
	return n
}

// utf16Offsets answers unitsAt(s, b) for many offsets in s without
// walking s from the start for each: it walks on from the last answer
// while the offsets rise, and starts again only when one is lower.
func utf16Offsets(s string) func(b int) int {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return func(b int) int {
			return min(max(b, 0), len(s))
		}
	}
	// n is the UTF-16 length of s[:pos], and pos is a rune's start.
	pos, n := 0, 0
	return func(b int) int {
		if b < pos {
			pos, n = 0, 0
		}
		for pos < len(s) && pos < b {
			r, size := utf8.DecodeRuneInString(s[pos:])
			n += utf16Len(r)
			pos += size
		}
		return n
	}
}

func utf16Len(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// navProject is the project as navigate sees it.
func (p *projectState) navProject() navigate.Project {
	return navigate.Project{Root: p.deps.Root, Graph: p.graph(), Dbt: p.tool == "dbt"}
}

// sourceRequest is a request about the pane's unsaved text.
type sourceRequest struct {
	File   string `json:"file"`
	Text   string `json:"text"`
	Offset int    `json:"offset"`
}

// readSourceRequest decodes a sourceRequest about an action's file and
// answers with its absolute path.
func (p *projectState) readSourceRequest(w http.ResponseWriter, r *http.Request, req *sourceRequest) (string, bool) {
	if !readSourceJSON(w, r, req) {
		return "", false
	}
	return p.actionRequest(w, req)
}

// actionRequest is readSourceRequest for a request already decoded.
func (p *projectState) actionRequest(w http.ResponseWriter, req *sourceRequest) (string, bool) {
	if _, err := p.actionSourcePath(req.File); err != nil {
		sourceError(w, err)
		return "", false
	}
	return filepath.Join(p.deps.Root, filepath.FromSlash(req.File)), true
}

// completionView is one completion: insert replaces the text from from to
// the cursor.
type completionView struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	Doc    string `json:"doc,omitempty"`
	Insert string `json:"insert"`
	Filter string `json:"filter,omitempty"`
	From   int    `json:"from"`
	Kind   string `json:"kind"`
}

// sourceComplete answers with what can be typed at offset in the text:
// navigate's completions, as xf lsp offers them (a ${ref()} after a $,
// names in a config's dependencies and tags, the config's keys and the
// values some take; dbt's refs, sources and macros), or in a YAML file
// with a schema, that one's (sourceyaml.go).
func (p *projectState) sourceComplete(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	if !readSourceJSON(w, r, &req) {
		return
	}
	answer := func(items []completionView) {
		writeJSON(w, struct {
			Items []completionView `json:"items"`
		}{items})
	}
	if set, err := p.yamlSet(req.File); err != nil {
		sourceError(w, err)
		return
	} else if set != nil {
		answer(p.yamlCompletions(set, req.Text, byteAt(req.Text, req.Offset)))
		return
	}
	abs, ok := p.actionRequest(w, &req)
	if !ok {
		return
	}
	src := []byte(req.Text)
	out := []completionView{}
	units := utf16Offsets(req.Text)
	for _, c := range navigate.Completions(p.navProject(), abs, src, byteAt(req.Text, req.Offset)) {
		kind := "ref"
		switch c.Kind {
		case navigate.CompletionTag:
			kind = "tag"
		case navigate.CompletionMacro:
			kind = "macro"
		case navigate.CompletionDependency:
			kind = "dependency"
		case navigate.CompletionConfigKey:
			kind = "configKey"
		case navigate.CompletionConfigValue:
			kind = "configValue"
		}
		out = append(out, completionView{Label: c.Label, Detail: c.Detail, Insert: c.InsertText, Filter: c.FilterText,
			From: units(c.Start), Kind: kind})
	}
	answer(out)
}

// refView is a table the text refers to, where it does.
type refView struct {
	From    int    `json:"from"`
	To      int    `json:"to"`
	Project string `json:"project"`
	Dataset string `json:"dataset"`
	Table   string `json:"table"`
	// Source is "ref", "raw" or "self".
	Source string `json:"source"`
	// Action is the project's action for it, "" for a table outside.
	Action string `json:"action,omitempty"`
	// HasTable is false for an action with no table of its own (an
	// operation without hasOutput, an ephemeral model): there are no
	// columns to look up.
	HasTable bool `json:"hasTable"`
	// Kind is the action's kind ("operation", "ephemeral"…), "" for a
	// table outside: the hover says why there is no schema.
	Kind string `json:"kind,omitempty"`
	// ConsoleURL is the table's page in the BigQuery console, as u opens
	// an action's: "" with no table, or no project to find it in.
	ConsoleURL string `json:"consoleUrl,omitempty"`
}

// sourceRefs answers with every table the text refers to, and where its
// JavaScript is (a sqlx file's config and js blocks and ${}), which has
// no SQL columns.
func (p *projectState) sourceRefs(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	abs, ok := p.readSourceRequest(w, r, &req)
	if !ok {
		return
	}
	src := []byte(req.Text)
	refs := []refView{}
	units := utf16Offsets(req.Text)
	tableRefs, jsSpans := navigate.TableRefsAndJSSpans(p.navProject(), abs, src)
	for _, t := range tableRefs {
		v := refView{From: units(t.Start), To: units(t.End),
			Project: t.Target.Database, Dataset: t.Target.Schema, Table: t.Target.Name, HasTable: true}
		switch t.Source {
		case navigate.SourceRaw:
			v.Source = "raw"
		case navigate.SourceSelf:
			v.Source = "self"
		default:
			v.Source = "ref"
		}
		if t.Action != nil {
			v.Action = string(t.Action.ID)
			v.HasTable = hasOutputTable(t.Action)
			v.Kind = t.Action.Kind.String()
		}
		if v.HasTable && v.Project != "" {
			v.ConsoleURL = p.tableURL(t.Target)
		}
		refs = append(refs, v)
	}
	js := [][2]int{}
	if langOf(req.File) == "sqlx" {
		if len(jsSpans) > 0 {
			js = make([][2]int, 0, len(jsSpans))
		}
		for _, s := range jsSpans {
			js = append(js, [2]int{units(s[0]), units(s[1])})
		}
	}
	// The columns the file's own actions document (their config's columns,
	// as of the last compile), which a column's hover shows beside the
	// columns of the tables the file reads.
	own := []ownColumnView{}
	if g := p.graph(); g != nil {
		for _, a := range g.ActionsInFile(req.File) {
			for _, c := range a.Columns {
				if c.Description != "" {
					own = append(own, ownColumnView{Table: a.Target.Name, Name: strings.Join(c.Path, "."), Description: c.Description})
				}
			}
		}
	}
	writeJSON(w, struct {
		Refs []refView       `json:"refs"`
		JS   [][2]int        `json:"js"`
		Own  []ownColumnView `json:"own"`
	}{refs, js, own})
}

// ownColumnView is a column the file's own action documents: its table's
// name, the column's (a struct's field dotted) and what the config says.
type ownColumnView struct {
	Table       string `json:"table"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// locationView is where something is defined: line counts from 0, col is
// a UTF-16 column in it.
type locationView struct {
	// File is relative to the root, with forward slashes; Outside says it
	// is not inside the project.
	File    string `json:"file"`
	Outside bool   `json:"outside,omitempty"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	// Action is the action defined there, "" when the file is not an
	// action's (an include, a macro): the pane can't show it.
	Action string `json:"action,omitempty"`
}

// sourceDefinition answers with where the symbol at offset in the text is
// defined, as xf lsp's go-to-definition does: a ref's action, a require's
// file, a CTE, and in dbt a ref's model, a source or a macro.
func (p *projectState) sourceDefinition(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	abs, ok := p.readSourceRequest(w, r, &req)
	if !ok {
		return
	}
	np := p.navProject()
	out := []locationView{}
	for _, l := range navigate.Definition(np, abs, []byte(req.Text), byteAt(req.Text, req.Offset)) {
		out = append(out, p.locationOf(np, abs, req.Text, l))
	}
	writeJSON(w, struct {
		Locations []locationView `json:"locations"`
	}{out})
}

// locationOf is l as the page counts it: a path relative to the root and
// a UTF-16 column, of text when l is in the file asked about (abs) and of
// the file on disk when not, and the action defined there.
func (p *projectState) locationOf(np navigate.Project, abs, text string, l navigate.Location) locationView {
	v := locationView{Line: l.Line, Col: l.Col}
	rel, err := filepath.Rel(p.deps.Root, l.File)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		v.File, v.Outside = filepath.ToSlash(l.File), true
	} else {
		v.File = filepath.ToSlash(rel)
	}
	if l.File != abs {
		if b, err := os.ReadFile(l.File); err == nil {
			text = string(b)
		} else {
			text = ""
		}
	}
	if lines := strings.Split(text, "\n"); l.Line < len(lines) {
		v.Col = unitsAt(lines[l.Line], min(l.Col, len(lines[l.Line])))
	}
	if !v.Outside {
		v.Action = string(actionAt(np, v.File, l))
	}
	return v
}

// includeView is the card of an includes name (parameters.X): where X is
// declared, its code and the comment above it; from and to bound
// parameters.X in the text asked about.
type includeView struct {
	From int    `json:"from"`
	To   int    `json:"to"`
	Code string `json:"code"`
	Doc  string `json:"doc,omitempty"`
	locationView
}

// sourceInclude answers with the includes name at offset in a Dataform
// file's JavaScript (parameters.X, X declared in includes/parameters.js),
// or found false. It reads that one file and nothing else.
func (p *projectState) sourceInclude(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	abs, ok := p.readSourceRequest(w, r, &req)
	if !ok {
		return
	}
	np := p.navProject()
	inc, found := navigate.IncludeAt(np, abs, []byte(req.Text), byteAt(req.Text, req.Offset))
	var v *includeView
	if found {
		v = &includeView{From: unitsAt(req.Text, inc.Start), To: unitsAt(req.Text, inc.End),
			Code: inc.Code, Doc: inc.Doc, locationView: p.locationOf(np, abs, req.Text, inc.Location)}
	}
	writeJSON(w, struct {
		Include *includeView `json:"include"`
	}{v})
}

// configKeyView is a sqlx config key a hover shows (navigate.ConfigKey).
type configKeyView struct {
	From       int      `json:"from"`
	To         int      `json:"to"`
	Path       string   `json:"path"`
	Kind       string   `json:"kind"`
	Doc        string   `json:"doc"`
	Values     []string `json:"values,omitempty"`
	For        []string `json:"for,omitempty"`
	ConfigType string   `json:"configType,omitempty"`
	Unread     bool     `json:"unread,omitempty"`
}

// sourceConfigKey answers with the config key at offset in a sqlx file, or
// the key in a YAML file with a schema, or null. It needs no compile.
func (p *projectState) sourceConfigKey(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	if !readSourceJSON(w, r, &req) {
		return
	}
	answer := func(v *configKeyView) {
		writeJSON(w, struct {
			Key *configKeyView `json:"key"`
		}{v})
	}
	if set, err := p.yamlSet(req.File); err != nil {
		sourceError(w, err)
		return
	} else if set != nil {
		answer(yamlKey(set, req.Text, req.Offset))
		return
	}
	abs, ok := p.actionRequest(w, &req)
	if !ok {
		return
	}
	var v *configKeyView
	if k, found := navigate.ConfigKeyAt(p.navProject(), abs, []byte(req.Text), byteAt(req.Text, req.Offset)); found {
		v = &configKeyView{From: unitsAt(req.Text, k.Start), To: unitsAt(req.Text, k.End), Path: k.Path, Kind: k.Kind, Doc: k.Doc,
			Values: k.Values, For: k.For, ConfigType: k.ConfigType, Unread: k.Unread()}
	}
	answer(v)
}

// lineColAt returns the 0-based line number and 0-based UTF-16 column of the
// byte offset in s.
func lineColAt(s string, byteOffset int) (line, col int) {
	if byteOffset > len(s) {
		byteOffset = len(s)
	}
	sub := s[:byteOffset]
	line = strings.Count(sub, "\n")
	lastNL := strings.LastIndex(sub, "\n")
	if lastNL < 0 {
		col = unitsAt(sub, len(sub))
	} else {
		after := sub[lastNL+1:]
		col = unitsAt(after, len(after))
	}
	return line, col
}

// symbolView is one entry of a file's outline for the symbol picker.
type symbolView struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	From   int    `json:"from"`
	To     int    `json:"to"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
}

// sourceSymbols answers with the outline of the file: its refs, literal
// BigQuery tables, CTEs and macros, ordered with references first.
func (p *projectState) sourceSymbols(w http.ResponseWriter, r *http.Request) {
	var req sourceRequest
	abs, ok := p.readSourceRequest(w, r, &req)
	if !ok {
		return
	}
	src := []byte(req.Text)
	var syms []navigate.Symbol
	if p.tool == "dbt" {
		syms = navigate.DbtDocumentSymbols(abs, src)
	} else {
		syms = navigate.DocumentSymbols(abs, src)
	}
	syms = navigate.ReferencesFirst(syms)
	out := make([]symbolView, 0, len(syms))
	units := utf16Offsets(req.Text)
	for _, s := range syms {
		selStart, selEnd := s.SelStart, s.SelEnd
		if selStart == 0 && selEnd == 0 && (s.Start != 0 || s.End != 0) {
			selStart, selEnd = s.Start, s.End
		}
		if selEnd < selStart {
			selEnd = selStart
		}
		line, col := lineColAt(req.Text, selStart)
		out = append(out, symbolView{
			Name:   s.Name,
			Kind:   s.Kind.Detail(),
			Detail: s.Kind.Detail(),
			From:   units(selStart),
			To:     units(selEnd),
			Line:   line + 1,
			Col:    col,
		})
	}
	writeJSON(w, struct {
		Symbols []symbolView `json:"symbols"`
	}{out})
}

// actionAt is the action defined at l in file (relative, slashed): the one
// whose definition starts there, else the file's first, or "" when file is
// no action's.
func actionAt(np navigate.Project, file string, l navigate.Location) project.ActionID {
	if np.Graph == nil {
		return ""
	}
	var first project.ActionID
	for _, a := range np.Graph.Actions {
		if a.FileName != file || a.Kind == project.KindUnknown {
			continue
		}
		if navigate.ActionLocation(np, a) == l {
			return a.ID
		}
		if first == "" || a.ID < first {
			first = a.ID
		}
	}
	return first
}

// diagnosticView is a diagnostic on the pane's text: line counts from 0,
// start and end are UTF-16 columns in it.
type diagnosticView struct {
	Line     int    `json:"line"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
	Fix      string `json:"fix,omitempty"`
	Source   string `json:"source"`
}

// sourceDryRunTimeout bounds a file's dry runs, as xf lsp's do.
const sourceDryRunTimeout = 20 * time.Second

// sourceDiagnostics answers with ?file's errors, placed in it: the last
// compile's, and its dry runs' (as in xf lsp), for the file
// as it is on disk, whose hash the answer carries.
func (p *projectState) sourceDiagnostics(w http.ResponseWriter, r *http.Request) {
	file := r.URL.Query().Get("file")
	path, err := p.sourcePath(file)
	if err != nil {
		sourceError(w, err)
		return
	}
	f, err := readSource(path)
	if err != nil {
		sourceError(w, err)
		return
	}
	p.mu.Lock()
	errs, g := p.st.Errors, p.st.Graph
	disablePreOps := p.disableDryRunPreOps && p.tool == "dataform"
	p.mu.Unlock()
	abs := filepath.Join(p.deps.Root, filepath.FromSlash(file))
	body := f.raw
	if f.bom {
		body = body[len(utf8BOM):]
	}
	read := func(name string) ([]byte, error) {
		if name == abs {
			return body, nil
		}
		return os.ReadFile(name)
	}
	ds := diagnose.Compile(p.deps.Root, p.tool, errs, read)[abs]
	// On-demand warehouses (Databricks, Snowflake) are checked only when asked, never on a save.
	if len(ds) == 0 && p.deps.DryRun != nil && g != nil && !p.isOnDemand() {
		ctx, cancel := context.WithTimeout(r.Context(), sourceDryRunTimeout)
		defer cancel()
		deferred := p.deferredFile(ctx, g, file)
		run := func(ctx context.Context, a *project.Action, query string) (*warehouse.Check, error) {
			project, location := g.DryRunTarget(a)
			if d := deferred[a.ID]; d != nil {
				query = deferral.Rewrite(query, d.Entries)
			}
			return p.deps.DryRun(ctx, project, location, query)
		}
		ds = append(ds, diagnose.DryRunFileWith(ctx, navigate.Project{Root: p.deps.Root, Graph: g, Dbt: p.tool == "dbt"}, abs, body, project.DryRunOptions{DisablePreOps: disablePreOps}, run)...)
	}
	lines := strings.Split(f.text(), "\n")
	out := []diagnosticView{}
	for _, d := range ds {
		if d.Severity != diagnose.Error || d.Line < 0 || d.Line >= len(lines) {
			continue
		}
		line := lines[d.Line]
		out = append(out, diagnosticView{Line: d.Line, Start: unitsAt(line, d.Start), End: unitsAt(line, d.End),
			Severity: "error", Message: d.Message, Detail: d.Detail, Fix: d.Fix, Source: d.Source})
	}
	writeJSON(w, struct {
		Hash        string           `json:"hash"`
		Diagnostics []diagnosticView `json:"diagnostics"`
	}{hashOf(f.raw), out})
}
