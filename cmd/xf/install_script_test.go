//go:build !windows

package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestInstallScript exercises scripts/install.sh with a fake curl serving a
// local release tarball and checksums.txt, verifying progress output and
// shell-profile PATH updates across shells and edge cases.
func TestInstallScript(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}

	// Build a fake release directory with tar.gz archives for linux and darwin
	// (matching the current architecture, or both amd64/arm64) plus checksums.txt.
	releaseDir := t.TempDir()
	var checksums strings.Builder
	for _, goos := range []string{"darwin", "linux"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			name := fmt.Sprintf("xf_%s_%s.tar.gz", goos, goarch)
			sum := writeFakeReleaseTarGz(t, filepath.Join(releaseDir, name), "#!/bin/sh\necho fake-xf\n")
			fmt.Fprintf(&checksums, "%s  %s\n", sum, name)
		}
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "checksums.txt"), []byte(checksums.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fake curl copies the requested basename out of $FAKE_RELEASE_DIR.
	fakeBin := t.TempDir()
	fakeCurl := filepath.Join(fakeBin, "curl")
	curlScript := `#!/bin/sh
set -eu
out=""
url=""
while [ $# -gt 0 ]; do
    case "$1" in
    -o) out=$2; shift 2 ;;
    -*) shift ;;
    *) url=$1; shift ;;
    esac
done
cp "$FAKE_RELEASE_DIR/$(basename "$url")" "$out"
`
	if err := os.WriteFile(fakeCurl, []byte(curlScript), 0o755); err != nil {
		t.Fatal(err)
	}

	runInstall := func(t *testing.T, home string, extraEnv ...string) string {
		t.Helper()
		binDir := fakeBin
		// Build a minimal PATH with fakeBin first so our stub curl (and optional
		// stub uname) wins, while keeping standard tools (tar, awk, grep, etc.).
		sysPath := os.Getenv("PATH")
		pathVal := binDir + string(os.PathListSeparator) + sysPath
		for _, kv := range extraEnv {
			if strings.HasPrefix(kv, "PATH=") {
				pathVal = strings.TrimPrefix(kv, "PATH=")
			}
		}

		cmd := exec.Command("sh", script)
		env := []string{
			"HOME=" + home,
			"PATH=" + pathVal,
			"FAKE_RELEASE_DIR=" + releaseDir,
		}
		for _, kv := range extraEnv {
			if !strings.HasPrefix(kv, "PATH=") {
				env = append(env, kv)
			}
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("install.sh failed: %v\n%s", err, out)
		}
		return string(out)
	}

	t.Run("zsh adds to zshrc and is idempotent", func(t *testing.T) {
		home := t.TempDir()
		out := runInstall(t, home, "SHELL=/bin/zsh")

		for _, want := range []string{
			"downloading xf (",
			"verifying checksum...",
			`"xf web" opens it in your browser, "xf doctor" checks your setup`,
			"installed " + filepath.Join(home, ".local", "bin", "xf"),
			"added " + filepath.Join(home, ".local", "bin") + " to ~/.zshrc",
			"restart your shell or run: source ~/.zshrc",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("output missing %q:\n%s", want, out)
			}
		}

		zshrc := filepath.Join(home, ".zshrc")
		got, err := os.ReadFile(zshrc)
		if err != nil {
			t.Fatal(err)
		}
		wantLine := `export PATH="$HOME/.local/bin:$PATH"`
		if !strings.Contains(string(got), wantLine) {
			t.Fatalf(".zshrc = %q, want %q", got, wantLine)
		}

		// Re-running before sourcing should not append a duplicate line.
		out2 := runInstall(t, home, "SHELL=/bin/zsh")
		if !strings.Contains(out2, "is in ~/.zshrc; restart your shell or run: source ~/.zshrc") {
			t.Errorf("second run output = %q, want already-in-profile hint", out2)
		}
		got2, err := os.ReadFile(zshrc)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(got2), wantLine) != 1 {
			t.Errorf(".zshrc duplicated PATH line:\n%s", got2)
		}
	})

	t.Run("bash on linux updates bashrc and ignores commented line", func(t *testing.T) {
		home := t.TempDir()
		// Stub uname to report Linux so this test checks the Linux branch on macOS too.
		linuxBin := t.TempDir()
		if err := os.WriteFile(filepath.Join(linuxBin, "uname"), []byte("#!/bin/sh\nif [ \"${1:-}\" = -m ]; then echo x86_64; else echo Linux; fi\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		bashrc := filepath.Join(home, ".bashrc")
		// No trailing newline and a commented-out PATH line.
		if err := os.WriteFile(bashrc, []byte(`# export PATH="$HOME/.local/bin:$PATH"`), 0o644); err != nil {
			t.Fatal(err)
		}

		out := runInstall(t, home,
			"SHELL=/usr/bin/bash",
			"PATH="+linuxBin+":"+fakeBin+":"+os.Getenv("PATH"),
		)
		if !strings.Contains(out, "downloading xf (linux/amd64)...") {
			t.Errorf("output missing linux/amd64 download line:\n%s", out)
		}
		if !strings.Contains(out, "added "+filepath.Join(home, ".local", "bin")+" to ~/.bashrc") {
			t.Errorf("output missing ~/.bashrc update:\n%s", out)
		}
		got, err := os.ReadFile(bashrc)
		if err != nil {
			t.Fatal(err)
		}
		want := "# export PATH=\"$HOME/.local/bin:$PATH\"\n# xf\nexport PATH=\"$HOME/.local/bin:$PATH\"\n"
		if string(got) != want {
			t.Errorf(".bashrc =\n%q\nwant:\n%q", string(got), want)
		}
	})

	t.Run("bash on darwin respects existing profile without shadowing it", func(t *testing.T) {
		home := t.TempDir()
		darwinBin := t.TempDir()
		if err := os.WriteFile(filepath.Join(darwinBin, "uname"), []byte("#!/bin/sh\nif [ \"${1:-}\" = -m ]; then echo arm64; else echo Darwin; fi\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(home, ".profile")
		if err := os.WriteFile(profile, []byte("# existing profile\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		out := runInstall(t, home,
			"SHELL=/bin/bash",
			"PATH="+darwinBin+":"+fakeBin+":"+os.Getenv("PATH"),
		)
		if !strings.Contains(out, "added "+filepath.Join(home, ".local", "bin")+" to ~/.profile") {
			t.Errorf("output missing ~/.profile update:\n%s", out)
		}
		if _, err := os.Stat(filepath.Join(home, ".bash_profile")); !os.IsNotExist(err) {
			t.Errorf("expected .bash_profile not to be created when .profile already exists")
		}
	})

	t.Run("fish adds fish_add_path to config.fish", func(t *testing.T) {
		home := t.TempDir()
		out := runInstall(t, home, "SHELL=/opt/homebrew/bin/fish")
		if !strings.Contains(out, "added "+filepath.Join(home, ".local", "bin")+" to ~/.config/fish/config.fish") {
			t.Errorf("output missing fish config update:\n%s", out)
		}
		cfg, err := os.ReadFile(filepath.Join(home, ".config", "fish", "config.fish"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(cfg), `fish_add_path "$HOME/.local/bin"`) {
			t.Errorf("config.fish = %q, want fish_add_path", cfg)
		}
	})

	t.Run("empty SHELL falls back to profile with dot command", func(t *testing.T) {
		home := t.TempDir()
		out := runInstall(t, home, "SHELL=")
		if !strings.Contains(out, "restart your shell or run: . ~/.profile") {
			t.Errorf("output = %q, want POSIX dot reload command", out)
		}
	})

	t.Run("unknown shell leaves profiles untouched", func(t *testing.T) {
		home := t.TempDir()
		out := runInstall(t, home, "SHELL=/bin/tcsh")
		if !strings.Contains(out, "add "+filepath.Join(home, ".local", "bin")+" to your PATH to run xf") {
			t.Errorf("output = %q, want manual PATH hint", out)
		}
	})

	t.Run("XF_NO_MODIFY_PATH=1 skips profile edit", func(t *testing.T) {
		home := t.TempDir()
		out := runInstall(t, home, "SHELL=/bin/zsh", "XF_NO_MODIFY_PATH=1")
		if !strings.Contains(out, "add "+filepath.Join(home, ".local", "bin")+" to your PATH to run xf") {
			t.Errorf("output = %q, want manual PATH hint", out)
		}
		if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
			t.Errorf(".zshrc should not be created when XF_NO_MODIFY_PATH=1")
		}
	})

	t.Run("already on PATH skips profile edit", func(t *testing.T) {
		home := t.TempDir()
		dir := filepath.Join(home, ".local", "bin")
		out := runInstall(t, home,
			"SHELL=/bin/zsh",
			"PATH="+dir+":"+fakeBin+":"+os.Getenv("PATH"),
		)
		if strings.Contains(out, ".zshrc") || strings.Contains(out, "your PATH") || strings.Contains(out, "restart your shell") {
			t.Errorf("unexpected PATH output when already on PATH:\n%s", out)
		}
		if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
			t.Errorf(".zshrc should not be created when dir is already on PATH")
		}
	})

	t.Run("read-only profile does not fail install", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write read-only files")
		}
		home := t.TempDir()
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.WriteFile(zshrc, []byte("# managed by nix\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(zshrc, 0o644) })

		out := runInstall(t, home, "SHELL=/bin/zsh")
		if !strings.Contains(out, "add "+filepath.Join(home, ".local", "bin")+" to your PATH to run xf") {
			t.Errorf("output = %q, want fallback manual PATH hint", out)
		}
		if _, err := os.Stat(filepath.Join(home, ".local", "bin", "xf")); err != nil {
			t.Errorf("xf binary should still be installed: %v", err)
		}
	})

	t.Run("custom XF_INSTALL_DIR outside HOME writes literal path", func(t *testing.T) {
		home := t.TempDir()
		customDir := filepath.Join(t.TempDir(), "custom-bin")
		out := runInstall(t, home, "SHELL=/bin/zsh", "XF_INSTALL_DIR="+customDir+"/", "XF_VERSION=v0.1.0")
		if !strings.Contains(out, fmt.Sprintf("downloading xf v0.1.0 (%s/", runtime.GOOS)) {
			t.Errorf("output missing versioned download line:\n%s", out)
		}
		got, err := os.ReadFile(filepath.Join(home, ".zshrc"))
		if err != nil {
			t.Fatal(err)
		}
		wantLine := fmt.Sprintf(`export PATH="%s:$PATH"`, customDir)
		if !strings.Contains(string(got), wantLine) {
			t.Errorf(".zshrc = %q, want %q", got, wantLine)
		}
	})
}

func writeFakeReleaseTarGz(t *testing.T, dst, content string) string {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	body := []byte(content)
	if err := tw.WriteHeader(&tar.Header{
		Name: "xf",
		Mode: 0o755,
		Size: int64(len(body)),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
