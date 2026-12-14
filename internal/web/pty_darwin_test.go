package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A command that is a link to its version's file is named as it was
// started: claude, not 2.1.333. It is this test's own binary, as macOS
// doesn't run a copy of its own.
func TestProcNameOfAVersionedFile(t *testing.T) {
	if os.Getenv("XF_TEST_WAIT") != "" {
		time.Sleep(time.Minute)
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file, link := filepath.Join(dir, "2.1.333"), filepath.Join(dir, "agent")
	if err := os.WriteFile(file, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(link, "-test.run=^TestProcNameOfAVersionedFile$")
	cmd.Env = append(os.Environ(), "XF_TEST_WAIT=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if got := procName(cmd.Process.Pid); got != "agent" {
		t.Fatalf("it is named %q, want agent", got)
	}
}
