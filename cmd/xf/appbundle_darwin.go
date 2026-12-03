package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ashish10alex/xf/internal/macapp"
)

// refreshedEnv marks a start that has already taken a new xf into the
// bundle and started again as it, so a source that keeps changing can't
// start it again and again.
const refreshedEnv = "XF_APP_REFRESHED"

// runBundle is xf started as xf.app: from Spotlight, Launchpad, the Dock
// or Finder, with no terminal. When the xf the app was installed from has
// changed since (an upgrade), the app copies it in and starts again as
// that. Such a start gets launchd's bare environment, so xf takes the
// user's login shell's first, for the PATH that finds dataform, dbt, git
// and gcloud; and what xf web would print goes to app.log beside the
// page log.
func runBundle() error {
	if home, err := os.UserHomeDir(); err == nil {
		// Launched from the Dock, the working directory is /: the shell
		// and xf web start in the home folder instead.
		_ = os.Chdir(home)
	}
	var notes []string
	if exe, err := os.Executable(); err == nil && os.Getenv(refreshedEnv) == "" {
		changed, err := macapp.Refresh(exe)
		if err != nil {
			notes = append(notes, "could not take the new xf: "+err.Error())
		}
		if changed && err == nil {
			// The same process goes on as the new xf, so macOS still
			// counts it as the app it opened.
			env := append(os.Environ(), "__CFBundleIdentifier="+macapp.BundleID, refreshedEnv+"=1")
			err = syscall.Exec(exe, os.Args, env)
			notes = append(notes, "could not start the new xf: "+err.Error())
		}
	}
	_ = os.Unsetenv(refreshedEnv)
	envErr := loadLoginEnv()
	// After the login shell's environment, which may move the state folder
	// (XDG_STATE_HOME), so app.log sits beside the page log.
	if dir := sessionDir(); dir != "" {
		log := filepath.Join(filepath.Dir(dir), "app.log")
		if f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			// The descriptors too, so a crash's trace and AppKit's own
			// messages land there as well.
			_ = syscall.Dup2(int(f.Fd()), 1)
			_ = syscall.Dup2(int(f.Fd()), 2)
			os.Stdout, os.Stderr = f, f
		}
	}
	fmt.Fprintln(os.Stderr, "xf app: started", time.Now().Format(time.RFC3339), versionText())
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "xf app:", n)
	}
	if envErr != nil {
		fmt.Fprintln(os.Stderr, "xf app: the login shell's environment:", envErr)
	}
	if exe, err := os.Executable(); err == nil {
		if err := macapp.SyncInfo(exe, appVersion()); err != nil {
			fmt.Fprintln(os.Stderr, "xf app:", err)
		}
	}
	err := runApp(nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "xf app:", err)
	}
	return err
}

// loadLoginEnv sets xf's environment to the one the user's login shell
// makes, as a terminal's xf would have it.
func loadLoginEnv() error {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	const mark = "__xf_env__"
	script := "printf '%s' " + mark + "; /usr/bin/env -0"
	// -i as well as -l: zsh users set PATH in .zshrc as often as in
	// .zprofile. csh takes -l only on its own, so there it is -i alone.
	// The mark skips whatever the shell's startup prints.
	args := []string{"-l", "-i", "-c", script}
	if b := filepath.Base(shell); b == "csh" || b == "tcsh" {
		args = []string{"-i", "-c", script}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	// A shell's startup may leave a helper running that holds the output
	// open (gitstatusd, an agent): on a timeout its whole group goes, and
	// the wait gives up a second later regardless.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return err
	}
	env, ok := parseEnv(out, mark)
	if !ok {
		return errors.Join(errors.New("no environment in the shell's output"), err)
	}
	for k, v := range env {
		_ = os.Setenv(k, v)
	}
	return nil
}
