//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// restartNativeApp relaunches xf app after xf web and AppKit have shut down.
// Inside xf.app, a detached shell waits for this process to exit and asks
// Launch Services (open) to start the refreshed bundle cleanly; from a
// terminal, xf replaces itself in place with the updated executable.
func restartNativeApp() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if bundled() {
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
		cmd := exec.Command("/bin/sh", "-c",
			`i=0; while kill -0 "$1" 2>/dev/null && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done; exec /usr/bin/open "$2"`,
			"_", strconv.Itoa(os.Getpid()), bundle)
		_, err := startDetached(cmd)
		return err
	}
	ran := exe
	if _, err := os.Stat(ran); err != nil {
		if p, lerr := exec.LookPath("xf"); lerr == nil {
			ran = p
		} else {
			return fmt.Errorf("can't find the updated xf: %w", err)
		}
	}
	return syscall.Exec(ran, os.Args, os.Environ())
}
