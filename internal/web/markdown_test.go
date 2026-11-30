package web

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRenderMarkdown(t *testing.T) {
	src := strings.Join([]string{
		"# Getting started",
		"## Getting started",
		"",
		"| a | b |",
		"|---|---|",
		"| 1 | ~~2~~ |",
		"",
		"- [x] done",
		"",
		"<script>alert(1)</script>",
		"",
		"[bad](javascript:alert(1)) [gone](missing.md) [up](../README.md) [sib](other.md#part) [root](/definitions/x.sqlx) [web](https://example.com) [here](#getting-started)",
		"",
		"![pic](img/a.png) ![remote](https://example.com/b.png)",
		"",
		"```sql",
		"SELECT 1 < 2",
		"```",
	}, "\n")
	files := map[string]bool{"README.md": true, "docs/other.md": true, "definitions/x.sqlx": true}
	out, err := renderMarkdown("docs/guide.md", src, "proj", func(f string) bool { return files[f] })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<h1 data-line="1" id="md-getting-started">`,
		`<h2 data-line="2" id="md-getting-started-1">`,
		`<table data-line="4">`,
		`<tr data-line="6">`,
		`<li data-line="8">`,
		`<del>2</del>`,
		`type="checkbox"`,
		`<a href="../README.md" data-file="README.md">`,
		`<a href="other.md#part" data-file="docs/other.md">`,
		`<a href="/definitions/x.sqlx" data-file="definitions/x.sqlx">`,
		`<a href="https://example.com">`,
		`<a href="#getting-started">`,
		`src="/api/markdown/image?file=docs%2Fimg%2Fa.png&amp;project=proj"`,
		`src="https://example.com/b.png"`,
		`<pre class="md-code" data-line="16"><code><span class="t-k">SELECT</span>`,
		`&lt;`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	for _, not := range []string{"<script>", "javascript:", `data-file="docs/missing.md"`} {
		if strings.Contains(out, not) {
			t.Errorf("%s left in\n%s", not, out)
		}
	}
}

func TestRenderMarkdownHeadingsAndLinks(t *testing.T) {
	src := strings.Join([]string{
		"# _Cars_ &amp; __Engines__",
		"## [Dataflow](DATAFLOW.md)",
		"## `t2_dpr` Pipeline",
		"",
		"Multi-line",
		"Setext Heading",
		"---",
		"",
		"[dir](sub/) [dir2](sub) [root-readme](/) [fallback](definitions/orders.sqlx) [explicit-miss](./definitions/orders.sqlx)",
		"",
		"![root-img](assets/diagram.png)",
	}, "\n")
	files := map[string]bool{
		"README.md":               true,
		"docs/sub/README.md":      true,
		"definitions/orders.sqlx": true,
		"assets/diagram.png":      true,
	}
	out, err := renderMarkdown("docs/guide.md", src, "proj", func(f string) bool { return files[f] })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<h1 data-line="1" id="md-cars--engines">`,
		`<h2 data-line="2" id="md-dataflow">`,
		`<h2 data-line="3" id="md-t2_dpr-pipeline">`,
		`<h2 data-line="5" id="md-multi-line-setext-heading">`,
		`<a href="sub/" data-file="docs/sub/README.md">`,
		`<a href="sub" data-file="docs/sub/README.md">`,
		`<a href="/" data-file="README.md">`,
		`<a href="definitions/orders.sqlx" data-file="definitions/orders.sqlx">`,
		`src="/api/markdown/image?file=assets%2Fdiagram.png&amp;project=proj"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	if strings.Contains(out, `href="./definitions/orders.sqlx" data-file=`) {
		t.Errorf("explicit ./ link should not fall back to root:\n%s", out)
	}
}

func TestRenderMarkdownSourceLines(t *testing.T) {
	src := strings.Join([]string{
		"# Top",          // 1
		"",               // 2
		"First para.",    // 3
		"",               // 4
		"> Quoted line.", // 5
		"",               // 6
		"- tight one",    // 7
		"- tight two",    // 8
		"",               // 9
		"```",            // 10
		"plain fence",    // 11
		"```",            // 12
		"",               // 13
		"    indented",   // 14
		"",               // 15
		"| h1 | h2 |",    // 16
		"|----|----|",    // 17
		"| r1 | a  |",    // 18
		"| r2 | b  |",    // 19
	}, "\n")
	out, err := renderMarkdown("README.md", src, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<h1 data-line="1" id="md-top">`,
		`<p data-line="3">First para.</p>`,
		`<blockquote data-line="5">`,
		`<li data-line="7">tight one</li>`,
		`<li data-line="8">tight two</li>`,
		`<pre class="md-code" data-line="10"><code>plain fence`,
		`<pre class="md-code" data-line="14"><code>indented`,
		`<table data-line="16">`,
		`<tr data-line="18">`,
		`<tr data-line="19">`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
}

func TestProjectLink(t *testing.T) {
	for _, c := range []struct {
		dir, dest, want string
		ok              bool
	}{
		{"docs", "a.md", "docs/a.md", true},
		{"docs", "./a%20b.md", "docs/a b.md", true},
		{".", "docs/a.md?x=1#y", "docs/a.md", true},
		{"docs", "/README.md", "README.md", true},
		{"docs", "../../etc/passwd", "", false},
		{"docs", "..", "", false},
		{"docs", "#top", "", false},
		{"docs", "mailto:a@b.c", "", false},
		{"docs", "//host/x.md", "", false},
	} {
		got, ok := projectLink(c.dir, c.dest)
		if got != c.want || ok != c.ok {
			t.Errorf("projectLink(%q, %q) = %q, %v; want %q, %v", c.dir, c.dest, got, ok, c.want, c.ok)
		}
	}
}

func TestMarkdownPreview(t *testing.T) {
	_, ts, c := newSourceTest(t, map[string]string{"README.md": "# x\n"})
	var got struct{ HTML string }
	if code := postStatus(t, c, ts.URL+"/api/markdown", map[string]string{"file": "README.md", "text": "# unsaved"}, &got); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !strings.Contains(got.HTML, ">unsaved</h1>") {
		t.Errorf("html %q", got.HTML)
	}
	if code := postStatus(t, c, ts.URL+"/api/markdown", map[string]string{"file": "../x.md", "text": "# x"}, nil); code != http.StatusForbidden {
		t.Errorf("a file out of the project: status %d, want 403", code)
	}
}

func TestMarkdownImage(t *testing.T) {
	_, ts, c := newSourceTest(t, map[string]string{
		"docs/a.png": "\x89PNG\r\n\x1a\nnot really",
		"docs/b.svg": `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"secret.txt": "nope",
	})
	img := func(file string) *http.Response {
		t.Helper()
		res, err := c.Get(ts.URL + "/api/markdown/image?" + url.Values{"file": {file}}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		return res
	}
	res := img("docs/a.png")
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(string(body), "\x89PNG") {
		t.Errorf("png: %d %s %q", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
	res = img("docs/b.svg")
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Errorf("svg's CSP %q has no sandbox", csp)
	}
	if res := img("secret.txt"); res.StatusCode != http.StatusForbidden {
		t.Errorf("a text file: status %d, want 403", res.StatusCode)
	}
	if res := img("../a.png"); res.StatusCode != http.StatusForbidden {
		t.Errorf("out of the project: status %d, want 403", res.StatusCode)
	}
}
