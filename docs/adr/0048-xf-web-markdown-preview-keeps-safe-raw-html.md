---
status: accepted
---

# xf web's Markdown preview keeps a README's raw HTML, through an allowlist

The Markdown preview (ADR 0027) left out all raw HTML. Most READMEs start with HTML, such as a centred logo in `<p align="center">`, `<details>` sections, `<kbd>` keys and `<picture>` logos for light and dark themes, so their first screen disappeared.
The preview now draws what GitHub draws:

- **Raw HTML.** goldmark renders it, and then [bluemonday](https://github.com/microcosm-cc/bluemonday) cleans the whole result with `markdownPolicy`, an allowlist of the tags and attributes GitHub keeps.
  No script, style, event handler, iframe or form gets through, and a link must be http, https, mailto or relative.
  After that, one pass with `golang.org/x/net/html` points every link and image at the project (`data-file`, `/api/markdown/image`), raw HTML as well as Markdown, and puts `md-` in front of every id.
- **Alerts.** A quote that starts with `[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]` or `[!CAUTION]` alone on its line is drawn as GitHub's coloured box.
- **Footnotes** (`[^1]`), with `md-` ids, and **emoji shortcodes** (`:rocket:`), from goldmark's footnote extension and goldmark-emoji.
- **Code blocks** show their language and a copy button over the block while the pointer is on it.

Mermaid diagrams stay as code.

## Why

A README is what most people open first, and the preview should look as it does on GitHub.
Raw HTML was left out because the page puts the preview's HTML straight into the DOM. An allowlist that runs after rendering keeps that safe: the page never gets anything the allowlist didn't let through, whatever the file holds.
bluemonday is the usual Go HTML sanitizer, and it is maintained and widely used. For something security-sensitive, that is better than a hand-written filter.

## Considered options

- **A hand-written allowlist over `golang.org/x/net/html`.** It would add one less dependency, but it would be a new sanitizer to get right.
- **Sanitizing in the page (DOMPurify).** It would add to what the page loads, and the logic stays in Go (ADR 0004).
- **Rendering Mermaid** needs mermaid.js, about 3 MB embedded in xf. Doing that for some READMEs is a decision to make on its own.

## Consequences

- New Go dependencies: `github.com/microcosm-cc/bluemonday` (with `aymerick/douceur` and `gorilla/css`), `github.com/yuin/goldmark-emoji` and `golang.org/x/net`.
- A class in the rendered HTML must match `markdownClasses` (`md-…`, chroma's `t-…`, the footnotes'), or the sanitizer removes it.
  A new class from the renderer has to match it too.
- An HTML block has no `data-line`, so scroll following goes from the Markdown around it.
