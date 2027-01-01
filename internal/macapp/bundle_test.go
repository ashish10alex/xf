package macapp

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInBundle(t *testing.T) {
	for exe, want := range map[string]bool{
		"/Users/me/Applications/xf.app/Contents/MacOS/xf": true,
		"/Applications/xf.app/Contents/MacOS/xf":          true,
		"/opt/homebrew/bin/xf":                            false,
		"/Users/me/go/bin/xf":                             false,
		"/Users/me/xf.app/Contents/MacOS/other":           false,
	} {
		if got := InBundle(exe); got != want {
			t.Errorf("InBundle(%q) = %v, want %v", exe, got, want)
		}
	}
}

// writeExe writes a stand-in for an xf executable at dir/xf.
func writeExe(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "xf")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInstall(t *testing.T) {
	dir := t.TempDir()
	exe := writeExe(t, filepath.Join(dir, "bin"), "xf one")
	app, err := Install(dir, exe, "v0.0.19")
	if err != nil {
		t.Fatal(err)
	}
	if app != filepath.Join(dir, "xf.app") {
		t.Fatalf("app = %s", app)
	}
	inApp := filepath.Join(app, "Contents", "MacOS", "xf")
	if b, err := os.ReadFile(inApp); err != nil || string(b) != "xf one" {
		t.Fatalf("executable = %q (%v), want a copy of %s", b, err, exe)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(inApp); st.Mode()&0o111 == 0 {
			t.Errorf("executable mode %v", st.Mode())
		}
	}
	if got := Source(inApp); got != exe {
		t.Errorf("Source = %q, want %q", got, exe)
	}
	plist, _ := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	for _, want := range []string{"<string>dev.xf.app</string>", "<string>0.0.19</string>", "<key>CFBundleIconFile</key>", "<key>NSAutoFillRequiresTextContentTypeForOneTimeCodeOnMac</key>\n\t<true/>"} {
		if !bytes.Contains(plist, []byte(want)) {
			t.Errorf("Info.plist lacks %s", want)
		}
	}
	if _, err := os.Stat(filepath.Join(app, "Contents", "Resources", "xf.icns")); err != nil {
		t.Error(err)
	}

	// Installing again replaces it, from the new xf.
	exe2 := writeExe(t, filepath.Join(dir, "other"), "xf two")
	if _, err := Install(dir, exe2, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(inApp); string(b) != "xf two" || Source(inApp) != exe2 {
		t.Errorf("reinstall: executable %q from %q", b, Source(inApp))
	}

	// An xf that isn't there leaves the app as it was.
	if _, err := Install(dir, filepath.Join(dir, "gone", "xf"), ""); err == nil {
		t.Error("Install from a missing xf worked")
	}
	if b, _ := os.ReadFile(inApp); string(b) != "xf two" {
		t.Errorf("a failed install changed the app: %q", b)
	}
	// Nor can the app be installed from its own copy.
	if _, err := Install(dir, inApp, ""); err == nil {
		t.Error("Install from the app's own copy worked")
	}

	if _, err := Uninstall(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(app); !os.IsNotExist(err) {
		t.Errorf("xf.app still there after Uninstall: %v", err)
	}
}

// The app takes the xf it came from again once that xf changes, as an
// upgrade does, and keeps its copy when that xf is gone.
func TestRefresh(t *testing.T) {
	dir := t.TempDir()
	exe := writeExe(t, filepath.Join(dir, "bin"), "xf one")
	app, err := Install(dir, exe, "")
	if err != nil {
		t.Fatal(err)
	}
	inApp := filepath.Join(app, "Contents", "MacOS", "xf")
	if changed, err := Refresh(inApp); changed || err != nil {
		t.Fatalf("unchanged xf: Refresh = %v, %v", changed, err)
	}
	// An upgrade replaces the file: new content, new time.
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	writeExe(t, filepath.Join(dir, "bin"), "xf two, longer")
	if changed, err := Refresh(inApp); !changed || err != nil {
		t.Fatalf("upgraded xf: Refresh = %v, %v", changed, err)
	}
	if b, _ := os.ReadFile(inApp); string(b) != "xf two, longer" {
		t.Errorf("executable = %q after Refresh", b)
	}
	if changed, err := Refresh(inApp); changed || err != nil {
		t.Errorf("second Refresh = %v, %v", changed, err)
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if changed, err := Refresh(inApp); changed || err != nil {
		t.Errorf("xf gone: Refresh = %v, %v", changed, err)
	}
	if b, _ := os.ReadFile(inApp); string(b) != "xf two, longer" {
		t.Errorf("executable = %q once its xf is gone", b)
	}

	if changed, err := SyncInfo(inApp, "v1.2.3"); !changed || err != nil {
		t.Fatalf("new version: SyncInfo = %v, %v", changed, err)
	}
	if changed, err := SyncInfo(inApp, "v1.2.3"); changed || err != nil {
		t.Errorf("second SyncInfo = %v, %v", changed, err)
	}
	if plist, _ := os.ReadFile(filepath.Join(app, "Contents", "Info.plist")); !bytes.Contains(plist, []byte("<string>1.2.3</string>")) {
		t.Error("SyncInfo left the old version")
	}
}

// The app says which files it opens, and never as their default app.
func TestInfoPlistDocumentTypes(t *testing.T) {
	plist := InfoPlist("")
	for _, want := range []string{"public.text", "public.folder", "sqlx"} {
		if !strings.Contains(plist, "<string>"+want+"</string>") {
			t.Errorf("Info.plist doesn't open %s", want)
		}
	}
	if types, ranks := strings.Count(plist, "<key>CFBundleTypeName</key>"), strings.Count(plist, "<string>Alternate</string>"); types == 0 || types != ranks {
		t.Errorf("%d document types, %d of rank Alternate", types, ranks)
	}
	if runtime.GOOS != "darwin" {
		return
	}
	p := filepath.Join(t.TempDir(), "Info.plist")
	if err := os.WriteFile(p, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/plutil", "-lint", p).CombinedOutput(); err != nil {
		t.Errorf("plutil: %v: %s", err, out)
	}
}

// An xf.app that xf didn't write is never replaced or removed.
func TestInstallLeavesOthersAlone(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "xf.app", "Contents")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "Info.plist"), []byte("<string>com.example.xf</string>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(dir, writeExe(t, filepath.Join(dir, "bin"), "xf"), ""); err == nil || !strings.Contains(err.Error(), "isn't one") {
		t.Errorf("Install over another app: %v", err)
	}
	if _, err := Uninstall(dir); err == nil {
		t.Error("Uninstall removed another app")
	}
	if _, err := os.Stat(filepath.Join(other, "Info.plist")); err != nil {
		t.Error("the other app was touched:", err)
	}
}

func TestICNS(t *testing.T) {
	b, err := ICNS(Icon)
	if err != nil {
		t.Fatal(err)
	}
	if string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:8])) != len(b) {
		t.Fatalf("bad header %q %d (len %d)", b[:4], binary.BigEndian.Uint32(b[4:8]), len(b))
	}
	sizes := map[string]int{"ic10": 1024, "ic09": 512, "ic08": 256, "ic07": 128}
	for off := 8; off < len(b); {
		kind := string(b[off : off+4])
		n := int(binary.BigEndian.Uint32(b[off+4 : off+8]))
		img, err := png.Decode(bytes.NewReader(b[off+8 : off+n]))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if w := img.Bounds().Dx(); w != sizes[kind] {
			t.Errorf("%s is %dpx, want %d", kind, w, sizes[kind])
		}
		delete(sizes, kind)
		off += n
	}
	if len(sizes) > 0 {
		t.Errorf("missing entries %v", sizes)
	}
	// The corners are transparent, as the Dock's grid has them.
	img, _ := png.Decode(bytes.NewReader(Icon))
	if _, _, _, a := img.At(4, 4).RGBA(); a != 0 {
		t.Errorf("corner alpha %d, want 0", a)
	}
}

// The app's executable is signed as the app: by SignIdentity when the
// keychain has it, which keeps the app's privacy grants (access to
// Documents) across builds, else ad hoc.
func TestInstallSigns(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign is macOS's")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app, err := Install(t.TempDir(), exe, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/usr/bin/codesign", "-dv", filepath.Join(app, "Contents", "MacOS", "xf")).CombinedOutput()
	if err != nil {
		t.Fatalf("codesign: %v: %s", err, out)
	}
	if want := "Identifier=" + BundleID + "\n"; !strings.Contains(string(out), want) {
		t.Errorf("signature:\n%s\nwant %s", out, want)
	}
}
