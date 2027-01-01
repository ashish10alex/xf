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
	envErr, refreshCache := loadLoginEnv()
	// After the login shell's environment, which may move the state folder
	// (XDG_STATE_HOME), so app.log sits beside the page log.
	if dir := sessionDir(); dir != "" {
		if f, err := openAppLog(filepath.Dir(dir)); err == nil {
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
	if refreshCache != nil {
		// Refresh a stale cache after the app is up, so it never competes
		// with WebKit during launch and never mutates the running process's
		// environment once AppKit threads exist.
		t := time.AfterFunc(3*time.Second, refreshCache)
		defer t.Stop()
	}
	if exe, err := os.Executable(); err == nil {
		changed, err := macapp.SyncInfo(exe, appVersion())
		if err != nil {
			fmt.Fprintln(os.Stderr, "xf app:", err)
		}
		if changed {
			// Beside the start, which needn't wait for it.
			go func() {
				if err := macapp.Register(filepath.Dir(filepath.Dir(filepath.Dir(exe)))); err != nil {
					fmt.Fprintln(os.Stderr, "xf app:", err)
				}
			}()
		}
	}
	err := runApp(nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "xf app:", err)
	}
	return err
}

// openAppLog opens app.log in the state folder dir to add to, making dir
// when nothing has yet: the app can be the first xf to run here.
func openAppLog(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// loadLoginEnv sets xf's environment to the one the user's login shell
// makes, as a terminal's xf would have it. A cached copy keyed by the
// shell's startup files skips spawning an interactive login shell on every
// launch; when that copy is older than loginEnvRefreshAge, refresh is
// returned to rewrite it on disk after the app is up.
func loadLoginEnv() (err error, refresh func()) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	home, _ := os.UserHomeDir()
	user := os.Getenv("USER")
	zdot := os.Getenv("ZDOTDIR")
	baseEnv := os.Environ()
	cachePath := loginEnvCachePath()
	stamps := stampEnvFiles(shellRCFiles(shell, home, zdot))
	if c, ok := readLoginEnvCache(cachePath, shell, home, user, stamps); ok {
		for k, v := range c.Env {
			_ = os.Setenv(k, v)
		}
		if time.Since(c.Saved) > loginEnvRefreshAge {
			refresh = func() {
				if fresh, err := captureLoginEnv(shell, baseEnv); err == nil {
					_ = writeLoginEnvCache(cachePath, loginEnvCache{
						Shell: shell, Home: home, User: user,
						Files: stampEnvFiles(shellRCFiles(shell, home, zdot)),
						Saved: time.Now().UTC(), Env: fresh,
					})
				}
			}
		}
		return nil, refresh
	}
	env, err := captureLoginEnv(shell, baseEnv)
	if err != nil {
		return err, nil
	}
	for k, v := range env {
		_ = os.Setenv(k, v)
	}
	_ = writeLoginEnvCache(cachePath, loginEnvCache{
		Shell: shell, Home: home, User: user,
		Files: stamps, Saved: time.Now().UTC(), Env: env,
	})
	return nil, nil
}

// captureLoginEnv runs shell as an interactive login shell starting from
// baseEnv and returns the environment it builds.
func captureLoginEnv(shell string, baseEnv []string) (map[string]string, error) {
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
	cmd.Env = baseEnv
	// A shell's startup may leave a helper running that holds the output
	// open (gitstatusd, an agent): on a timeout its whole group goes, and
	// the wait gives up a second later regardless.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	env, ok := parseEnv(out, mark)
	if !ok {
		return nil, errors.Join(errors.New("no environment in the shell's output"), err)
	}
	return env, nil
}
