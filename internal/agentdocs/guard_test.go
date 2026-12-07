package agentdocs

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// allowComment matches an inline rule exception on the offending line:
//
//	// xf-allow: <rule> | <reason> | expires YYYY-MM-DD | approved-by <handle>
var allowComment = regexp.MustCompile(`xf-allow:\s*([a-z0-9-]+)\s*\|\s*([^|]+?)\s*\|\s*expires\s+(\d{4}-\d{2}-\d{2})\s*\|\s*approved-by\s+(@?[A-Za-z0-9_.-]+)`)

// checkException reports whether line carries a valid, unexpired xf-allow
// exception for rule. An invalid or expired exception returns an explanation
// so stale waivers fail loudly rather than silently expiring.
func checkException(line, rule string, now time.Time) (allowed bool, errMsg string) {
	if !strings.Contains(line, "xf-allow:") {
		return false, ""
	}
	m := allowComment.FindStringSubmatch(line)
	if m == nil {
		return false, "malformed xf-allow comment; use: // xf-allow: " + rule + " | <reason> | expires YYYY-MM-DD | approved-by <handle>"
	}
	if m[1] != rule {
		return false, ""
	}
	if strings.TrimSpace(m[2]) == "" {
		return false, "xf-allow requires a non-empty reason"
	}
	exp, err := time.Parse("2006-01-02", m[3])
	if err != nil {
		return false, fmt.Sprintf("xf-allow has invalid expiry date %q", m[3])
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if today.After(exp) {
		return false, fmt.Sprintf("xf-allow for %s expired on %s (approved by %s); remove the exception or renew it", rule, m[3], m[4])
	}
	return true, ""
}

// walkGoFiles visits every non-vendor, non-hidden Go source file in the repo.
func walkGoFiles(t *testing.T, fn func(rel string, src []byte)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "dist" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fn(filepath.ToSlash(rel), src)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

const hardcodedGCPAuthHint = "run `gcloud auth application-default login`"

// TestNoHardcodedGCPAuthHint keeps every Go package outside internal/gcpauth
// from hardcoding the local gcloud login hint string. In CI (where CI=true or
// gcloud is absent), gcpauth.AuthHint() returns the $GOOGLE_APPLICATION_CREDENTIALS
// hint instead; hardcoding the local string passes on a dev machine and fails CI
// (as happened in f0fecbd and a5c6ce7).
func TestNoHardcodedGCPAuthHint(t *testing.T) {
	now := time.Now().UTC()
	walkGoFiles(t, func(rel string, src []byte) {
		if strings.HasPrefix(rel, "internal/gcpauth/") || rel == "internal/agentdocs/guard_test.go" {
			return
		}
		for _, msg := range checkHardcodedGCPAuthHint(rel, src, now) {
			t.Error(msg)
		}
	})
}

func checkHardcodedGCPAuthHint(rel string, src []byte, now time.Time) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return []string{fmt.Sprintf("%s: parse error: %v", rel, err)}
	}
	lines := strings.Split(string(src), "\n")
	var errs []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil || !strings.Contains(val, hardcodedGCPAuthHint) {
			return true
		}
		lineNo := fset.Position(lit.Pos()).Line
		lineText := ""
		if lineNo >= 1 && lineNo <= len(lines) {
			lineText = lines[lineNo-1]
		}
		if ok, expErr := checkException(lineText, "gcp-auth-hint", now); ok {
			return true
		} else if expErr != "" {
			errs = append(errs, fmt.Sprintf("%s:%d: %s", rel, lineNo, expErr))
			return true
		}
		errs = append(errs, fmt.Sprintf("%s:%d: hardcoded GCP auth hint %q breaks when CI=true or gcloud is missing; use gcpauth.AuthHint() (internal/gcpauth/gcpauth.go) instead", rel, lineNo, hardcodedGCPAuthHint))
		return true
	})
	return errs
}

func TestAllowExceptionParsing(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	if ok, msg := checkException(`x // xf-allow: gcp-auth-hint | temp waiver | expires 2027-01-01 | approved-by @ashish`, "gcp-auth-hint", now); !ok || msg != "" {
		t.Errorf("valid waiver: ok=%v msg=%q", ok, msg)
	}
	if ok, msg := checkException(`x // xf-allow: gcp-auth-hint | temp waiver | expires 2026-12-01 | approved-by @ashish`, "gcp-auth-hint", now); ok || !strings.Contains(msg, "expired") {
		t.Errorf("expired waiver: ok=%v msg=%q", ok, msg)
	}
	if ok, msg := checkException(`x // xf-allow: gcp-auth-hint because reasons`, "gcp-auth-hint", now); ok || !strings.Contains(msg, "malformed") {
		t.Errorf("malformed waiver: ok=%v msg=%q", ok, msg)
	}
}
