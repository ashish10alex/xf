package remote

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateWire = flag.Bool("update-wire", false, "rewrite testdata/wire.golden with ProtocolVersion and wire.go's fingerprint")

// wireFingerprint hashes wire.go's methods and message types (its const and
// type declarations, comments left out), so a changed message shows.
func wireFingerprint(t *testing.T) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "wire.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || (g.Tok != token.CONST && g.Tok != token.TYPE) {
			continue
		}
		if err := format.Node(&b, fset, g); err != nil {
			t.Fatal(err)
		}
		b.WriteByte('\n')
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:])
}

// A message that changes without ProtocolVersion lets an old xf serve
// answer a new client in a format it can't read, as the version names
// the socket (socket.go).
func TestWireProtocolVersion(t *testing.T) {
	golden := filepath.Join("testdata", "wire.golden")
	got := fmt.Sprintf("%d %s\n", ProtocolVersion, wireFingerprint(t))
	if *updateWire {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if got == want {
		return
	}
	var wantVersion int
	var wantSum string
	fmt.Sscanf(want, "%d %s", &wantVersion, &wantSum)
	if wantVersion == ProtocolVersion {
		t.Fatalf("wire.go's messages changed but ProtocolVersion is still %d: bump it in socket.go, then run\n\tgo test ./internal/remote -run TestWireProtocolVersion -update-wire", ProtocolVersion)
	}
	t.Fatalf("ProtocolVersion is %d, testdata/wire.golden has %d: run\n\tgo test ./internal/remote -run TestWireProtocolVersion -update-wire", ProtocolVersion, wantVersion)
}
