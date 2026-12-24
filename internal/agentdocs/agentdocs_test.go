// Package agentdocs checks the instructions agents read (CLAUDE.md and
// docs/agents) and the repo's git hooks, so what they say stays true: a
// path, a just recipe or a doc they name must exist.
package agentdocs

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/testutil"
)

const root = "../.."

// agentDocs are the files agents are pointed at: CLAUDE.md and what it links.
func agentDocs(t *testing.T) []string {
	t.Helper()
	docs, err := filepath.Glob(filepath.Join(root, "docs", "agents", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{filepath.Join(root, "CLAUDE.md")}, docs...)
}

var (
	// codeSpan is a `...` span in Markdown.
	codeSpan = regexp.MustCompile("`([^`\n]+)`")
	// repoPath is a span that names a file or folder in this repo.
	repoPath = regexp.MustCompile(`^(?:\.githooks|\.github|\.claude|bench|cmd|docs|editors|examples|internal|scripts|site|skills|testdata)/[\w./<>*-]*$`)
	// justCall is a `just <recipe>` call in a span.
	justCall = regexp.MustCompile(`(?:^|[\s(])just ([a-z][\w-]*)`)
)

// Every path and `just` recipe an agent doc names exists, so a renamed file
// or recipe fails here rather than misleading the next session.
func TestAgentDocsNameRealThings(t *testing.T) {
	testutil.ReadInputs(t, filepath.Join(root, "justfile"), filepath.Join(root, ".gitignore"))
	summary, err := exec.Command("just", "--justfile", filepath.Join(root, "justfile"), "--summary").Output()
	if err != nil {
		t.Skipf("just --summary: %v", err)
	}
	recipes := map[string]bool{}
	for _, r := range strings.Fields(string(summary)) {
		recipes[r] = true
	}
	for _, doc := range agentDocs(t) {
		raw, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := filepath.Rel(root, doc)
		for _, m := range codeSpan.FindAllStringSubmatch(string(raw), -1) {
			span := m[1]
			for _, j := range justCall.FindAllStringSubmatch(span, -1) {
				if !recipes[j[1]] {
					t.Errorf("%s names `just %s`, which the justfile doesn't have", name, j[1])
				}
			}
			p := strings.Fields(span)
			if len(p) == 0 || !repoPath.MatchString(p[0]) {
				continue
			}
			path := p[0]
			if strings.ContainsAny(path, "<>*") {
				// A pattern: its folder must exist.
				path = path[:strings.IndexAny(path, "<>*")]
				path = path[:strings.LastIndex(path, "/")+1]
			}
			if ignored(path) {
				continue // made locally, such as bench/impact/config.env
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); err != nil {
				t.Errorf("%s names `%s`, which doesn't exist", name, span)
			}
		}
	}
}

// ignored says whether git ignores path.
func ignored(path string) bool {
	return exec.Command("git", "-C", root, "check-ignore", "-q", "--no-index", path).Run() == nil
}

// AGENTS.md is CLAUDE.md, so every agent reads the same instructions.
func TestAgentsIsClaude(t *testing.T) {
	a, errA := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	c, errC := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if errA != nil || errC != nil {
		t.Fatalf("AGENTS.md: %v; CLAUDE.md: %v", errA, errC)
	}
	if runtime.GOOS == "windows" && strings.TrimSpace(string(a)) == "CLAUDE.md" {
		return // a symlink checked out as a file
	}
	if string(a) != string(c) {
		t.Error("AGENTS.md differs from CLAUDE.md; make it a symlink to CLAUDE.md")
	}
}

// The commit-msg hook takes the subjects the release notes need and refuses
// the rest.
func TestCommitMsgHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook runs under sh")
	}
	hook := filepath.Join(root, ".githooks", "commit-msg")
	testutil.ReadInputs(t, hook)
	for subject, ok := range map[string]bool{
		"feat(web): inline git blame on the cursor's line": true,
		"fix: a bare fix":                              true,
		"feat(impact)!: drop the --old flag":           true,
		"docs(site): point the CI snippets at v0.0.18": true,
		"Merge pull request #2 from x/y":               true,
		"fixup! feat(web): x":                          true,
		"xf web: no type":                              false,
		"feat(Web): capital scope":                     false,
		"feat(web/tree): two words":                    false,
		"feat(web):no space":                           false,
		"Feature(web): unknown type":                   false,
	} {
		f := filepath.Join(t.TempDir(), "msg")
		if err := os.WriteFile(f, []byte(subject+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := exec.Command("sh", hook, f).Run()
		if (err == nil) != ok {
			t.Errorf("commit-msg on %q: accepted=%v, want %v", subject, err == nil, ok)
		}
	}
}
