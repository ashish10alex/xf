package web

import (
	"strings"
	"testing"
)

// GitHub's README features: raw HTML through the allowlist, alerts,
// footnotes, emoji and the code blocks' bar.
func TestRenderMarkdownGitHub(t *testing.T) {
	src := strings.Join([]string{
		`<p align="center"><img src="logo.png" width="80" onerror="alert(1)"><br><b>Project</b></p>`,
		``,
		`<picture><source media="(prefers-color-scheme: dark)" srcset="dark.png 2x"><img alt="logo" src="light.png"></picture>`,
		``,
		`> [!NOTE]`,
		`> Useful information.`,
		``,
		`> [!warning]`,
		``,
		`> plain [!TIP] quote`,
		``,
		`Press <kbd>Ctrl</kbd>+<kbd>C</kbd>. A note[^1] :rocket:`,
		``,
		`<details open>`,
		`<summary>More</summary>`,
		``,
		`Hidden *content*.`,
		`</details>`,
		``,
		`<a name="top" id="top" href="docs/other.md" data-file="../../secret" onclick="x()">doc</a>`,
		`<a href="javascript:alert(1)">bad</a> <iframe src="https://example.com"></iframe>`,
		`<div style="position:fixed" class="evil md-ok">styled</div>`,
		`<script>alert(1)</script><style>body{}</style><form><input type="text" name="q"></form>`,
		`<source srcset="javascript:alert(1)">`,
		``,
		"```sql",
		"select 1",
		"```",
		``,
		`[^1]: The footnote.`,
	}, "\n")
	files := map[string]bool{"README.md": true, "logo.png": true, "dark.png": true, "light.png": true, "docs/other.md": true}
	out, err := renderMarkdown("README.md", src, "proj", func(f string) bool { return files[f] })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<p align="center"><img src="/api/markdown/image?file=logo.png&amp;project=proj" width="80"><br><b>Project</b></p>`,
		`<source media="(prefers-color-scheme: dark)" srcset="/api/markdown/image?file=dark.png&amp;project=proj 2x">`,
		`<img alt="logo" src="/api/markdown/image?file=light.png&amp;project=proj">`,
		`<blockquote data-line="5" class="md-alert md-alert-note">`,
		`<p data-line="5">Useful information.</p>`,
		`<blockquote data-line="8" class="md-alert md-alert-warning">`,
		`<blockquote data-line="10">`,
		`plain [!TIP] quote`,
		`<kbd>Ctrl</kbd>+<kbd>C</kbd>`,
		`<sup id="md-fnref:1"><a href="#md-fn:1" class="footnote-ref" role="doc-noteref">1</a></sup>`,
		`<li id="md-fn:1">`,
		"\U0001F680",
		`<details open="">`,
		`<summary>More</summary>`,
		`<em>content</em>`,
		`<a id="md-top" href="docs/other.md" data-file="docs/other.md">doc</a>`,
		`<div>styled</div>`,
		`<div class="md-code-block"><div class="md-code-bar"><span class="md-code-lang">sql</span><button type="button" class="md-copy" title="copy the code">copy</button></div><pre class="md-code" data-line="26"><code>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	for _, not := range []string{
		"onerror", "onclick", "javascript:", "<iframe", "<script", "<style", "<form",
		`type="text"`, "position:fixed", "evil", "../../secret", `name="top"`, "[!NOTE]", "[!warning]",
	} {
		if strings.Contains(out, not) {
			t.Errorf("%s left in\n%s", not, out)
		}
	}
}

// A shell block colours its commands and flags, which chroma's bash lexer
// leaves as plain text.
func TestMarkdownShellWords(t *testing.T) {
	src := "```bash\n" +
		"curl -fsSL https://x.sh | sh\n" +
		"XF_DIR=~/bin xf cost --fail-over 100GB && sudo apt install -y jq\n" +
		"xf run \\\n  --full-refresh orders\n" +
		"```\n"
	out, err := renderMarkdown("README.md", src, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<span class="t-nf">curl</span> <span class="t-na">-fsSL</span> https://x.sh`,
		`<span class="t-p">|</span> <span class="t-nf">sh</span>`,
		`<span class="t-o">=</span>~/bin <span class="t-nf">xf</span> cost <span class="t-na">--fail-over</span> 100GB`,
		`<span class="t-nf">sudo</span> <span class="t-nf">apt</span> install <span class="t-na">-y</span> jq`,
		`<span class="t-na">--full-refresh</span> orders`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
	if strings.Contains(out, `<span class="t-nf">orders</span>`) {
		t.Errorf("a line a \\ continues starts a command:\n%s", out)
	}
}
