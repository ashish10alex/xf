package macapp

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// BundleID is the xf app's bundle identifier, which macOS keys its
// windows' places, the Dock's entry and the web views' storage by.
const BundleID = "dev.xf.app"

// BundleName is the bundle's folder name, and so the app's name in
// Spotlight, Launchpad and the Dock.
const BundleName = "xf.app"

// InBundle reports whether exe, xf's executable as macOS started it, is
// the one in an app bundle: opened from Spotlight, Launchpad, the Dock or
// Finder, not run from a terminal.
func InBundle(exe string) bool {
	return strings.HasSuffix(filepath.ToSlash(exe), ".app/Contents/MacOS/xf")
}

// Install writes the xf app at dir/xf.app and returns its path. Its
// executable is a copy of exe, the xf that installs it: macOS ties a
// process to its bundle by where its executable is, so a link to exe
// would run as a bare program with no Dock icon of the app's. Refresh
// copies exe again when it changes, so an upgrade of that xf (Homebrew's,
// or a new build at the same path) is the app's too. An xf.app that is
// there already is replaced, but only when it is one Install wrote.
func Install(dir, exe, version string) (string, error) {
	app := filepath.Join(dir, BundleName)
	// The xf to copy is checked first, so a bad one leaves the app there.
	if st, err := os.Stat(exe); err != nil {
		return "", err
	} else if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s isn't a file", exe)
	}
	if InBundle(exe) && filepath.Dir(filepath.Dir(filepath.Dir(exe))) == app {
		return "", fmt.Errorf("%s is the app's own copy of xf: install from the xf it came from", exe)
	}
	if _, err := os.Lstat(app); err == nil {
		if !isOurs(app) {
			return "", fmt.Errorf("%s is there already and isn't one xf app install wrote: move it away first", app)
		}
		if err := os.RemoveAll(app); err != nil {
			return "", err
		}
	}
	icns, err := ICNS(Icon)
	if err != nil {
		return "", err
	}
	contents := filepath.Join(app, "Contents")
	for _, d := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, d), 0o755); err != nil {
			return "", err
		}
	}
	files := map[string][]byte{
		"Info.plist":        []byte(InfoPlist(version)),
		"PkgInfo":           []byte("APPL????"),
		"Resources/xf.icns": icns,
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(contents, name), b, 0o644); err != nil {
			return "", err
		}
	}
	if err := copyExe(exe, contents); err != nil {
		return "", err
	}
	return app, nil
}

// source is the xf a bundle's executable is a copy of, as it was when
// copied, in Contents/Resources/source.json.
type source struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// copyExe copies the xf at exe into the bundle's Contents as MacOS/xf and
// notes where it came from. The copy is written beside it and renamed
// over it, as writing a running or signed executable in place leaves one
// macOS kills on launch.
func copyExe(exe, contents string) error {
	in, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	dst := filepath.Join(contents, "MacOS", "xf")
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".xf-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	sign(tmp.Name())
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	b, err := json.Marshal(source{Path: exe, Size: st.Size(), ModTime: st.ModTime()})
	if err != nil {
		return err
	}
	// Beside it and renamed, so a start that reads it meanwhile finds the
	// old one or the new, never half of one.
	dst = filepath.Join(contents, "Resources", "source.json")
	if err := os.WriteFile(dst+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(dst+".new", dst)
}

// SignIdentity is the code-signing certificate sign uses when the
// keychain has it, as scripts/macapp-cert.sh makes.
const SignIdentity = "xf local"

// sign signs the executable at path as the xf app. macOS keys privacy
// grants (access to Documents) by the signature's designated requirement.
// An ad hoc signature's is the executable's hash, whatever it says, so
// each new build asks again; one by a certificate names the certificate,
// which stays. Hence SignIdentity when there is one, and ad hoc as the
// app otherwise. Only the executable is signed, not the bundle, as
// SyncInfo rewrites Info.plist under a running app and a sealed one would
// then be broken. Off a Mac, or with no codesign, the linker's signature
// stays.
func sign(path string) {
	if runtime.GOOS != "darwin" {
		return
	}
	for _, id := range []string{SignIdentity, "-"} {
		// The first signing by the certificate may ask to let codesign
		// use its key; a prompt nobody answers mustn't hold the app.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := exec.CommandContext(ctx, "/usr/bin/codesign", "--force", "--sign", id, "--identifier", BundleID, path).Run()
		cancel()
		if err == nil {
			return
		}
	}
}

// Source is the xf that the bundle's executable at exe is a copy of, or
// "" when it doesn't say.
func Source(exe string) string {
	s, _ := readSource(filepath.Dir(filepath.Dir(exe)))
	return s.Path
}

func readSource(contents string) (source, error) {
	var s source
	b, err := os.ReadFile(filepath.Join(contents, "Resources", "source.json"))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

// Refresh copies the xf the bundle's executable at exe came from into the
// bundle again when that xf has changed since, and reports whether it
// did, when the app should start again from the new copy. An xf that is
// gone leaves the copy as it is.
func Refresh(exe string) (bool, error) {
	contents := filepath.Dir(filepath.Dir(exe))
	s, err := readSource(contents)
	if err != nil {
		return false, err
	}
	st, err := os.Stat(s.Path)
	if err != nil || !st.Mode().IsRegular() || filepath.Clean(s.Path) == filepath.Clean(exe) {
		return false, nil
	}
	if st.Size() == s.Size && st.ModTime().Equal(s.ModTime) {
		return false, nil
	}
	return true, copyExe(s.Path, contents)
}

// SyncInfo writes the bundle's Info.plist again when it isn't this xf's
// for version, as after Refresh brought a new xf, and reports whether it
// did: the app should then be registered again (Register), as Launch
// Services keeps what the old one said, such as the files it opens.
func SyncInfo(exe, version string) (bool, error) {
	p := filepath.Join(filepath.Dir(filepath.Dir(exe)), "Info.plist")
	want := []byte(InfoPlist(version))
	if b, err := os.ReadFile(p); err == nil && bytes.Equal(b, want) {
		return false, nil
	}
	if err := os.WriteFile(p, want, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// Uninstall removes the xf app at dir/xf.app, when Install wrote it.
func Uninstall(dir string) (string, error) {
	app := filepath.Join(dir, BundleName)
	if _, err := os.Lstat(app); err != nil {
		return "", fmt.Errorf("no xf app at %s", app)
	}
	if !isOurs(app) {
		return "", fmt.Errorf("%s isn't one xf app install wrote, so it is left alone", app)
	}
	return app, os.RemoveAll(app)
}

// isOurs reports whether the bundle at app is the xf app.
func isOurs(app string) bool {
	b, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	return err == nil && bytes.Contains(b, []byte("<string>"+BundleID+"</string>"))
}

// Register tells Launch Services about the app at path, so Spotlight and
// Launchpad list it, and the Dock shows its icon, without waiting for
// macOS to find it.
func Register(path string) error {
	const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	if _, err := os.Stat(lsregister); err != nil {
		return nil
	}
	out, err := exec.Command(lsregister, "-f", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("lsregister: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// codeExtensions are text files macOS has no type of its own for, or takes
// for something else (.ts is video to it, .mod often music), so that
// public.text doesn't cover them.
var codeExtensions = []string{
	"sqlx", "bqsql", "jinja", "jinja2", "j2", "jsonl", "ndjson", "ipynb",
	"go", "mod", "sum", "rs", "ts", "mts", "cts", "jsx", "scss", "sass", "less", "vue", "svelte", "graphql",
	"kt", "gradle", "lua", "vim", "ps1", "bat", "tf", "tfvars", "hcl", "dockerfile",
	"conf", "env", "lock", "properties",
}

// documentTypes is what the app can open, for Finder's Open With and the
// Dock icon. Its rank is Alternate, so it takes no file from the app that
// opens it now.
func documentTypes() string {
	list := func(key string, values ...string) string {
		s := "\t\t\t<key>" + key + "</key>\n\t\t\t<array>\n"
		for _, v := range values {
			s += "\t\t\t\t<string>" + v + "</string>\n"
		}
		return s + "\t\t\t</array>\n"
	}
	var b strings.Builder
	b.WriteString("\t<key>CFBundleDocumentTypes</key>\n\t<array>\n")
	for _, t := range []struct{ name, match string }{
		{"Text", list("LSItemContentTypes", "public.text")},
		{"Source code", list("CFBundleTypeExtensions", codeExtensions...)},
		{"Folder", list("LSItemContentTypes", "public.folder")},
	} {
		b.WriteString("\t\t<dict>\n" +
			"\t\t\t<key>CFBundleTypeName</key>\n\t\t\t<string>" + t.name + "</string>\n" +
			"\t\t\t<key>CFBundleTypeRole</key>\n\t\t\t<string>Editor</string>\n" +
			"\t\t\t<key>LSHandlerRank</key>\n\t\t\t<string>Alternate</string>\n" +
			t.match + "\t\t</dict>\n")
	}
	b.WriteString("\t</array>\n")
	return b.String()
}

// InfoPlist is the bundle's Info.plist.
//
// NSAutoFillRequiresTextContentTypeForOneTimeCodeOnMac keeps macOS 26 and
// later from offering codes from Messages and Mail in every text field.
func InfoPlist(version string) string {
	if version == "" {
		version = "0"
	}
	v := html.EscapeString(strings.TrimPrefix(version, "v"))
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>xf</string>
	<key>CFBundleDisplayName</key>
	<string>xf</string>
	<key>CFBundleIdentifier</key>
	<string>` + BundleID + `</string>
	<key>CFBundleExecutable</key>
	<string>xf</string>
	<key>CFBundleIconFile</key>
	<string>xf</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>` + v + `</string>
	<key>CFBundleVersion</key>
	<string>` + v + `</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
` + documentTypes() + `	<key>LSMinimumSystemVersion</key>
	<string>12.0</string>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.developer-tools</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSSupportsAutomaticGraphicsSwitching</key>
	<true/>
	<key>NSAutoFillRequiresTextContentTypeForOneTimeCodeOnMac</key>
	<true/>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsLocalNetworking</key>
		<true/>
	</dict>
</dict>
</plist>
`
}

// ICNS is an .icns holding the 1024px PNG src and halvings of it down to
// 128px, each entry a PNG as macOS 10.7 and later read them.
func ICNS(src []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	if b := img.Bounds(); b.Dx() != 1024 || b.Dy() != 1024 {
		return nil, errors.New("the icon must be 1024x1024")
	}
	var body bytes.Buffer
	add := func(kind string, data []byte) {
		body.WriteString(kind)
		_ = binary.Write(&body, binary.BigEndian, uint32(8+len(data)))
		body.Write(data)
	}
	add("ic10", src)                                        // 512@2x
	for _, kind := range []string{"ic09", "ic08", "ic07"} { // 512, 256, 128
		img = half(img)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			return nil, err
		}
		add(kind, b.Bytes())
	}
	var out bytes.Buffer
	out.WriteString("icns")
	_ = binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// half is img at half its size, each pixel the mean of four.
func half(img image.Image) image.Image {
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx()/2, b.Dy()/2))
	for y := range b.Dy() / 2 {
		for x := range b.Dx() / 2 {
			// Mean in premultiplied colour, so a transparent pixel's colour
			// doesn't bleed into the edge.
			var r, g, bl, a uint32
			for _, d := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
				pr, pg, pb, pa := img.At(b.Min.X+2*x+d[0], b.Min.Y+2*y+d[1]).RGBA()
				r, g, bl, a = r+pr, g+pg, bl+pb, a+pa
			}
			c := color.RGBA64{R: uint16(r / 4), G: uint16(g / 4), B: uint16(bl / 4), A: uint16(a / 4)}
			dst.Set(x, y, c)
		}
	}
	return dst
}
