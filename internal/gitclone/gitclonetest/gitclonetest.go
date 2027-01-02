// Package gitclonetest stands in for a Git host over SSH in tests: the test
// binary itself is the ssh git runs, on every OS.
package gitclonetest

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Env makes the test binary the ssh. It holds what that does: Serve, Block,
// or a text to print before it fails.
const Env = "XF_FAKE_SSH"

const (
	// Serve answers with the bare repository Use was given.
	Serve = "serve"
	// Block says a download has begun, and never goes on.
	Block = "block"
	// Filter is a Git filter rather than an ssh: it says it writes a file,
	// and never goes on.
	Filter = "filter"
	// Terminal fails, saying whether it has a terminal to ask on.
	Terminal = "terminal"
)

const (
	repoEnv = "XF_FAKE_SSH_REPO"
	// LogEnv names a file to write the ssh's arguments to, a line each.
	LogEnv = "XF_FAKE_SSH_LOG"
)

// Main is called first in TestMain: it returns unless this process is an ssh.
func Main() {
	mode := os.Getenv(Env)
	if mode == "" {
		return
	}
	if log := os.Getenv(LogEnv); log != "" {
		_ = os.WriteFile(log, []byte(strings.Join(os.Args[1:], "\n")), 0o644)
	}
	switch mode {
	case Serve:
		cmd := exec.Command("git", "upload-pack", os.Getenv(repoEnv))
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if cmd.Run() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case Block:
		fmt.Fprintln(os.Stderr, "Receiving objects:  10% (1/10)")
		_, _ = io.Copy(io.Discard, os.Stdin)
		select {}
	case Filter:
		fmt.Fprintln(os.Stderr, "Filtering content:  10% (1/10)")
		select {}
	case Terminal:
		if f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
			_ = f.Close()
			fmt.Fprintln(os.Stderr, "has a terminal")
		} else {
			fmt.Fprintln(os.Stderr, "no terminal")
		}
	default:
		fmt.Fprintln(os.Stderr, mode)
	}
	os.Exit(255)
}

// Use has git run this test binary as ssh, doing mode, with repo behind it.
func Use(t *testing.T, mode, repo string) {
	t.Helper()
	needGit(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(Env, mode)
	t.Setenv(repoEnv, repo)
	t.Setenv("GIT_SSH_COMMAND", "'"+filepath.ToSlash(exe)+"'")
	t.Setenv("GIT_SSH_VARIANT", "ssh")
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// Repo is a new bare repository of files, by their paths with /, on main with
// a branch named release.
func Repo(t *testing.T, files ...string) string {
	t.Helper()
	needGit(t)
	dir := t.TempDir()
	work, bare := filepath.Join(dir, "work"), filepath.Join(dir, "remote.git")
	for _, name := range files {
		path := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("defaultDataset: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Git(t, work, "init", "-q", "-b", "main")
	Git(t, work, "add", ".")
	Git(t, work, "commit", "-q", "-m", "a")
	Git(t, work, "branch", "release")
	Git(t, dir, "clone", "-q", "--bare", work, bare)
	return bare
}

// Git runs git in dir and answers what it printed.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
