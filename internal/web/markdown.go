package web

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	emoji "github.com/yuin/goldmark-emoji"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A Markdown file in the source pane shows rendered in pane 2 (ADR 0027).
// The page sends the editor's text, unsaved changes and all, and draws
// the HTML that comes back:
//
//   - goldmark with GitHub's extensions (tables, task lists, strikethrough,
//     bare links, footnotes, :emoji: shortcodes)
//   - raw HTML in the file kept as GitHub keeps it: what comes out goes
//     through markdownPolicy, an allowlist of tags and attributes, so no
//     script, style, event handler, form or javascript: link gets through
//   - GitHub's alerts ("> [!NOTE]" and the rest) as boxes, md-alert
//   - code blocks coloured by chroma, with the SQL pane's classes, and the
//     language and a copy button above them; a shell block's commands and
//     flags coloured too (shellWords)
//   - headings with ids, "md-" and GitHub's slug, so "#a-heading" links work
//     and never clash with the page's own ids; every other id, the
//     footnotes' and raw HTML's, has "md-" in front too
//   - block elements with data-line, their 1-based source line, so the
//     preview can follow the editor's scroll and cursor
//   - a link to a file of the project carries data-file, its path from
//     the project's root, which the page opens in the source pane
//   - an image of the project loads from /api/markdown/image

// markdown is the renderer, the same for every file. Heading ids are
// assigned in markdownBlocks (after inline parsing) so emphasis, links and
// entities don't pollute the slugs. Raw HTML is rendered, then cleaned by
// markdownPolicy in renderMarkdown.
var markdown = goldmark.New(
	goldmark.WithExtensions(
		extension.GFM,
		extension.NewFootnote(extension.WithFootnoteIDPrefix("md-")),
		emoji.Emoji,
	),
	goldmark.WithParserOptions(
		parser.WithASTTransformers(util.Prioritized(markdownBlocks{}, 100)),
	),
	goldmark.WithRendererOptions(
		gmhtml.WithUnsafe(),
		renderer.WithNodeRenderers(util.Prioritized(markdownCode{}, 100)),
	),
)

// renderMarkdown is src, the text of file, as HTML. project names the
// project the images load from, as the page names it; isFile says which
// links go to a file of it.
func renderMarkdown(file, src, project string, isFile func(string) bool) (string, error) {
	ctx := parser.NewContext(parser.WithIDs(&headingIDs{used: map[string]bool{}}))
	var b bytes.Buffer
	if err := markdown.Convert([]byte(src), &b, parser.WithContext(ctx)); err != nil {
		return "", err
	}
	clean := markdownPolicy.SanitizeReader(&b)
	var out strings.Builder
	if err := projectRefs(&out, clean, path.Dir(file), project, isFile); err != nil {
		return "", err
	}
	return out.String(), nil
}

// markdownPreview answers {file, text} with {html}: text, file's as the
// editor has it, rendered.
func (p *projectState) markdownPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		File string `json:"file"`
		Text string `json:"text"`
	}
	if !readSourceJSON(w, r, &req) {
		return
	}
	if _, err := p.projectPath(req.File); err != nil {
		sourceError(w, err)
		return
	}
	isFile := func(f string) bool { _, err := p.sourcePath(f); return err == nil }
	out, err := renderMarkdown(req.File, req.Text, requestKey(r), isFile)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, struct {
		HTML string `json:"html"`
	}{out})
}

// markdownImageTypes are the files an image of the preview may be, by
// extension.
var markdownImageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".svg": "image/svg+xml",
}

// markdownImage answers ?file, an image of the project. An <img> can't
// send the project's header, so ?project names it (see projectRoutes).
// The image is sandboxed, so an SVG opened on its own runs no script.
func (p *projectState) markdownImage(w http.ResponseWriter, r *http.Request) {
	file := r.URL.Query().Get("file")
	ctype, ok := markdownImageTypes[strings.ToLower(path.Ext(file))]
	if !ok {
		http.Error(w, file+" isn't an image", http.StatusForbidden)
		return
	}
	full, err := p.sourcePath(file)
	if err != nil {
		sourceError(w, err)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeError(w, err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		writeError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// markdownBlocks assigns GitHub heading ids and source line anchors
// (data-line), and makes GitHub's alerts of block quotes.
type markdownBlocks struct{}

func (markdownBlocks) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	src := reader.Source()
	lines := newLineIndex(src)
	ids := pc.IDs()
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.(type) {
		case *ast.Heading, *ast.Paragraph, *ast.ListItem, *ast.Blockquote,
			*ast.FencedCodeBlock, *ast.CodeBlock,
			*extast.Table, *extast.TableRow:
			if l, ok := nodeLine(n, lines); ok {
				n.SetAttributeString("data-line", []byte(strconv.Itoa(l)))
			}
		}
		switch n := n.(type) {
		case *ast.Heading:
			if id, ok := n.AttributeString("id"); ok {
				if b, ok := id.([]byte); ok {
					ids.Put(b)
				}
			} else {
				n.SetAttributeString("id", ids.Generate([]byte(headingText(n, src)), ast.KindHeading))
			}
		case *ast.Blockquote:
			if kind := alertKind(n, src); kind != "" {
				n.SetAttributeString("class", []byte("md-alert md-alert-"+kind))
			}
		}
		return ast.WalkContinue, nil
	})
}

// alertMarker is the first line of one of GitHub's alerts.
var alertMarker = regexp.MustCompile(`(?i)^\[!(note|tip|important|warning|caution)\]$`)

// alertKind is the kind of alert block quote q is, "note" for one that
// starts with a line of "[!NOTE]" alone, or "" for a plain quote. It takes
// the marker out of q, so only the alert's words are drawn.
func alertKind(q *ast.Blockquote, src []byte) string {
	p, ok := q.FirstChild().(*ast.Paragraph)
	if !ok || p.Lines().Len() == 0 {
		return ""
	}
	first := p.Lines().At(0)
	m := alertMarker.FindSubmatch(bytes.TrimSpace(first.Value(src)))
	if m == nil {
		return ""
	}
	for c := p.FirstChild(); c != nil; {
		t, ok := c.(*ast.Text)
		if !ok || t.Segment.Start >= first.Stop {
			break
		}
		next := c.NextSibling()
		p.RemoveChild(p, c)
		c = next
	}
	if p.FirstChild() == nil {
		q.RemoveChild(q, p)
	}
	return strings.ToLower(string(m[1]))
}

// lineIndex maps a byte offset in the source text to its 1-based line
// number.
type lineIndex []int

func newLineIndex(src []byte) lineIndex {
	idx := lineIndex{0}
	for i, b := range src {
		if b == '\n' {
			idx = append(idx, i+1)
		}
	}
	return idx
}

func (idx lineIndex) lineOf(pos int) int {
	i := sort.Search(len(idx), func(i int) bool { return idx[i] > pos })
	if i < 1 {
		return 1
	}
	return i
}

// nodeLine is the 1-based source line where block node n starts.
func nodeLine(n ast.Node, lines lineIndex) (int, bool) {
	if f, ok := n.(*ast.FencedCodeBlock); ok {
		if f.Info != nil {
			return lines.lineOf(f.Info.Segment.Start), true
		}
		if ls := f.Lines(); ls != nil && ls.Len() > 0 {
			l := lines.lineOf(ls.At(0).Start)
			if l > 1 {
				l--
			}
			return l, true
		}
		return 0, false
	}
	if n.Type() == ast.TypeBlock {
		if ls := n.Lines(); ls != nil && ls.Len() > 0 {
			return lines.lineOf(ls.At(0).Start), true
		}
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if l, ok := nodeLine(c, lines); ok {
			return l, true
		}
	}
	if t, ok := n.(*ast.Text); ok {
		return lines.lineOf(t.Segment.Start), true
	}
	return 0, false
}

// headingText is the rendered plain text of a heading node after inline
// parsing, so markdown formatting (_italic_, [link](url)) and HTML
// entities don't leak into its slug.
func headingText(h ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Text:
			b.Write(n.Segment.Value(src))
			if n.SoftLineBreak() || n.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(n.Value)
		case *ast.AutoLink:
			b.Write(n.Label(src))
		}
		return ast.WalkContinue, nil
	})
	return html.UnescapeString(b.String())
}

// resolveProjectLink finds the project file a link in a file of dir goes
// to: first relative to dir (or from the root for a leading "/"), also
// checking a folder's README.md as GitHub does, and falling back to a
// project-root-relative path when the link isn't explicitly ./ or ../.
func resolveProjectLink(dir, dest string, isFile func(string) bool) (string, bool) {
	if isFile == nil {
		return "", false
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
		return "", false
	}
	tryTarget := func(p string) (string, bool) {
		if p != "" && isFile(p) {
			return p, true
		}
		for _, readme := range []string{"README.md", "readme.md"} {
			cand := readme
			if p != "" {
				cand = path.Join(p, readme)
			}
			if isFile(cand) {
				return cand, true
			}
		}
		return "", false
	}
	var to string
	if strings.HasPrefix(u.Path, "/") {
		to = path.Clean(strings.TrimLeft(u.Path, "/"))
	} else {
		to = path.Clean(path.Join(dir, u.Path))
	}
	if to == ".." || strings.HasPrefix(to, "../") {
		return "", false
	}
	if to == "." {
		to = ""
	}
	if hit, ok := tryTarget(to); ok {
		return hit, true
	}
	// Fall back to project-root-relative paths (e.g. definitions/orders.sqlx
	// from documentation/guide.md) when the link isn't explicitly relative.
	if dir != "." && dir != "" && !strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "./") && !strings.HasPrefix(u.Path, "../") {
		rootTo := path.Clean(u.Path)
		if rootTo != "." && rootTo != ".." && !strings.HasPrefix(rootTo, "../") {
			if hit, ok := tryTarget(rootTo); ok {
				return hit, true
			}
		}
	}
	return "", false
}

// resolveProjectImage resolves an image's path in the project: relative
// to dir (or root for "/"), falling back to root-relative when that file
// exists and the dir-relative one doesn't.
func resolveProjectImage(dir, dest string, isFile func(string) bool) (string, bool) {
	to, ok := projectLink(dir, dest)
	if !ok {
		return "", false
	}
	if isFile != nil && !isFile(to) && dir != "." && dir != "" {
		if u, err := url.Parse(dest); err == nil && !strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "./") && !strings.HasPrefix(u.Path, "../") {
			rootTo := path.Clean(u.Path)
			if rootTo != "." && rootTo != ".." && !strings.HasPrefix(rootTo, "../") && isFile(rootTo) {
				return rootTo, true
			}
		}
	}
	return to, true
}

// projectLink is the file a link in a file of dir goes to, from the
// project's root: a relative link is from dir, one that starts with "/"
// from the root, as GitHub has them. A link with a scheme or a host, or
// to a place in the file itself, or out of the project, is no file's.
func projectLink(dir, dest string) (string, bool) {
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path == "" {
		return "", false
	}
	var to string
	if strings.HasPrefix(u.Path, "/") {
		to = path.Clean(strings.TrimLeft(u.Path, "/"))
	} else {
		to = path.Clean(path.Join(dir, u.Path))
	}
	if to == "." || to == ".." || strings.HasPrefix(to, "../") {
		return "", false
	}
	return to, true
}

// headingIDs gives headings GitHub's ids, "md-" in front.
type headingIDs struct{ used map[string]bool }

func (ids *headingIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	base := "md-" + slug(string(value))
	id := base
	for i := 1; ids.used[id]; i++ {
		id = base + "-" + strconv.Itoa(i)
	}
	ids.used[id] = true
	return []byte(id)
}

func (ids *headingIDs) Put(value []byte) { ids.used[string(value)] = true }

// slug is a heading's id as GitHub makes it: lower case, a space a "-",
// letters, digits, "-" and "_" kept and anything else left out.
func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// markdownCode draws code blocks as the SQL pane draws SQL: chroma's
// tokens, each in a span of its class.
type markdownCode struct{}

func (markdownCode) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, renderCodeBlock)
	reg.Register(ast.KindCodeBlock, renderCodeBlock)
}

func renderCodeBlock(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	var code bytes.Buffer
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		code.Write(seg.Value(src))
	}
	lang := ""
	if f, ok := n.(*ast.FencedCodeBlock); ok {
		lang = string(f.Language(src))
	}
	_, _ = w.WriteString(`<div class="md-code-block"><div class="md-code-bar">`)
	if lang != "" {
		_, _ = w.WriteString(`<span class="md-code-lang">`)
		_, _ = w.Write(util.EscapeHTML([]byte(lang)))
		_, _ = w.WriteString(`</span>`)
	}
	_, _ = w.WriteString(`<button type="button" class="md-copy" title="copy the code">copy</button></div>`)
	_, _ = w.WriteString(`<pre class="md-code"`)
	if v, ok := n.AttributeString("data-line"); ok {
		if b, ok := v.([]byte); ok && len(b) > 0 {
			_, _ = w.WriteString(` data-line="`)
			_, _ = w.Write(b)
			_ = w.WriteByte('"')
		}
	}
	_, _ = w.WriteString(`><code>`)
	writeTokens(w, codeLexer(lang), code.String())
	_, _ = w.WriteString("</code></pre></div>\n")
	return ast.WalkSkipChildren, nil
}

// codeLexer is chroma's lexer for a code block's language, nil for one
// it doesn't know.
func codeLexer(lang string) chroma.Lexer {
	switch strings.ToLower(lang) {
	case "":
		return nil
	case "sqlx":
		lang = "sql"
	}
	return lexers.Get(lang)
}

func writeTokens(w util.BufWriter, lexer chroma.Lexer, code string) {
	if lexer != nil {
		if it, err := chroma.Coalesce(lexer).Tokenise(nil, code); err == nil {
			if lexer.Config().Name == "Bash" {
				it = chroma.Literator(shellWords(it.Tokens())...)
			}
			for tok := it(); tok != chroma.EOF; tok = it() {
				class := tokenClass(tok.Type)
				if class == "" {
					_, _ = w.Write(util.EscapeHTML([]byte(tok.Value)))
					continue
				}
				_, _ = w.WriteString(`<span class="t-` + class + `">`)
				_, _ = w.Write(util.EscapeHTML([]byte(tok.Value)))
				_, _ = w.WriteString("</span>")
			}
			return
		}
	}
	_, _ = w.Write(util.EscapeHTML([]byte(code)))
}

// markdownPolicy is what of the rendered HTML stays: the tags and
// attributes GitHub keeps in a README, and the classes, ids and data-
// attributes the renderer itself writes. Links are http, https, mailto or
// relative; no script, style, event handler, iframe or form survives.
var markdownPolicy = func() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(true)
	p.AllowURLSchemes("mailto", "http", "https")
	p.AllowElements(
		"p", "div", "span", "br", "hr", "center",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"blockquote", "pre", "code", "samp", "kbd", "var",
		"em", "strong", "b", "i", "u", "s", "strike", "del", "ins", "mark",
		"sub", "sup", "small", "abbr", "q", "cite", "dfn", "tt",
		"ul", "ol", "li", "dl", "dt", "dd",
		"table", "thead", "tbody", "tfoot", "tr", "th", "td", "caption", "colgroup", "col",
		"details", "summary", "figure", "figcaption", "picture", "source", "img", "a",
		"input", "button",
	)
	p.AllowAttrs("id", "title", "lang", "dir").Globally()
	p.AllowAttrs("class").Matching(markdownClasses).Globally()
	p.AllowAttrs("data-line").Matching(regexp.MustCompile(`^[0-9]+$`)).Globally()
	p.AllowAttrs("role").Matching(regexp.MustCompile(`^doc-(noteref|backlink|endnotes)$`)).Globally()
	p.AllowAttrs("align").Matching(regexp.MustCompile(`(?i)^(left|center|right|justify|top|middle|bottom)$`)).Globally()
	p.AllowAttrs("width", "height").Matching(regexp.MustCompile(`^[0-9]+(%|px)?$`)).OnElements("img", "source", "td", "th", "table", "col")
	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("src", "alt").OnElements("img")
	p.AllowAttrs("srcset", "media", "type").OnElements("source")
	p.AllowAttrs("open").OnElements("details")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^[0-9]+$`)).OnElements("td", "th")
	p.AllowAttrs("start").Matching(regexp.MustCompile(`^-?[0-9]+$`)).OnElements("ol")
	p.AllowAttrs("reversed").OnElements("ol")
	// A task list's checkbox, and a code block's copy button.
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^(checkbox|button)$`)).OnElements("input", "button")
	p.AllowAttrs("checked", "disabled").OnElements("input")
	p.AllowStyles("text-align").MatchingEnum("left", "center", "right").OnElements("th", "td")
	return p
}()

// markdownClass is one class the renderer writes: its own, md-…,
// chroma's token classes, t-…, or the footnotes'.
const markdownClass = `(?:(?:md|t)-[A-Za-z0-9_-]+|footnotes|footnote-ref|footnote-backref)`

var markdownClasses = regexp.MustCompile(`^` + markdownClass + `(?:\s+` + markdownClass + `)*$`)

// projectRefs copies clean, the sanitized HTML of a file of dir, to out,
// pointed at the project as GitHub points it:
//
//   - a link to a file of the project carries data-file, its path, which
//     the page opens in the source pane
//   - an image of the project, and a <picture>'s source, loads from
//     /api/markdown/image
//   - an id has "md-" in front, as the headings' have, so it can't clash
//     with the page's own ids and a "#name" link finds it
//   - a srcset with anything but http, https or relative URLs is left out
func projectRefs(out *strings.Builder, clean io.Reader, dir, project string, isFile func(string) bool) error {
	img := func(dest string) string {
		if strings.HasPrefix(dest, "/api/markdown/image?") {
			return dest
		}
		to, ok := resolveProjectImage(dir, dest, isFile)
		if !ok {
			return dest
		}
		q := url.Values{"file": {to}}
		if project != "" {
			q.Set("project", project)
		}
		return "/api/markdown/image?" + q.Encode()
	}
	z := html.NewTokenizer(clean)
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); err != io.EOF {
				return err
			}
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			pointRefs(&tok, dir, img, isFile)
			out.WriteString(tok.String())
		default:
			out.Write(z.Raw())
		}
	}
}

// pointRefs points tok's link, images and id at the project, as
// projectRefs says.
func pointRefs(tok *html.Token, dir string, img func(string) string, isFile func(string) bool) {
	attrs := tok.Attr[:0]
	for _, a := range tok.Attr {
		switch {
		case a.Key == "id" && !strings.HasPrefix(a.Val, "md-"):
			a.Val = "md-" + a.Val
		case a.Key == "src" && (tok.DataAtom == atom.Img || tok.DataAtom == atom.Source):
			a.Val = img(a.Val)
		case a.Key == "srcset" && tok.DataAtom == atom.Source:
			v, ok := pointSrcset(a.Val, img)
			if !ok {
				continue
			}
			a.Val = v
		case a.Key == "href" && tok.DataAtom == atom.A:
			if to, ok := resolveProjectLink(dir, a.Val, isFile); ok {
				attrs = append(attrs, a)
				a = html.Attribute{Key: "data-file", Val: to}
			}
		}
		attrs = append(attrs, a)
	}
	tok.Attr = attrs
}

// pointSrcset is srcset with each image of the project loading from
// /api/markdown/image, or false when one of its URLs isn't http, https
// or relative.
func pointSrcset(srcset string, img func(string) string) (string, bool) {
	parts := strings.Split(srcset, ",")
	for i, part := range parts {
		f := strings.Fields(part)
		if len(f) == 0 {
			continue
		}
		u, err := url.Parse(f[0])
		if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
			return "", false
		}
		f[0] = img(f[0])
		parts[i] = strings.Join(f, " ")
	}
	return strings.Join(parts, ", "), true
}

// shellWords colours what chroma's bash lexer leaves as plain text, so a
// README's install and usage lines aren't all one colour: the word a
// command starts with as a function, and a flag ("-f", "--fail-over") as
// a property. A command starts a line (not one a "\" continues), and
// follows "|", "&&", "||", ";", "&", "(", "$(", "then", "do" and the
// like, or a VAR=value in front of it.
func shellWords(toks []chroma.Token) []chroma.Token {
	out := make([]chroma.Token, 0, len(toks))
	cmd := true    // the next word starts a command
	value := false // the next word is an assignment's value
	cont := false  // the last word was a "\", so a newline continues the command
	for _, tok := range toks {
		if tok.Type != chroma.Text {
			v := strings.TrimSpace(tok.Value)
			switch {
			case tok.Type == chroma.Operator && v == "=":
				value = true
			case tok.Type.InCategory(chroma.Comment):
			case tok.Type == chroma.NameVariable && !strings.HasPrefix(v, "$"):
				// VAR in VAR=value: what follows the value is still a command
			case shellCommandBefore[v]:
				cmd = true
			default:
				cmd = false
			}
			if tok.Type != chroma.Operator || v != "=" {
				value = false
			}
			cont = false
			out = append(out, tok)
			continue
		}
		s := tok.Value
		for s != "" {
			n := strings.IndexFunc(s, func(r rune) bool { return r != ' ' && r != '\t' && r != '\n' && r != '\r' })
			if n != 0 {
				if n < 0 {
					n = len(s)
				}
				if strings.Contains(s[:n], "\n") && !cont {
					cmd = true
				}
				value, cont = false, false
				out = append(out, chroma.Token{Type: chroma.Text, Value: s[:n]})
				s = s[n:]
				continue
			}
			n = strings.IndexAny(s, " \t\n\r")
			if n < 0 {
				n = len(s)
			}
			word := s[:n]
			s = s[n:]
			t := chroma.Text
			switch {
			case value:
				value = false
			case word == "\\":
			case cmd:
				t, cmd = chroma.NameFunction, false
			case len(word) > 1 && word[0] == '-':
				t = chroma.NameAttribute
			}
			if t == chroma.NameFunction && shellCommandBefore[word] {
				cmd = true // sudo apt …
			}
			cont = word == "\\"
			out = append(out, chroma.Token{Type: t, Value: word})
		}
	}
	return out
}

// shellCommandBefore are the tokens a command can follow.
var shellCommandBefore = map[string]bool{
	"|": true, "||": true, "&&": true, ";": true, "&": true, "(": true, "$(": true, "`": true,
	"then": true, "do": true, "else": true, "if": true, "elif": true, "while": true, "until": true, "!": true,
	"sudo": true, "exec": true, "time": true, "env": true, "xargs": true,
}
