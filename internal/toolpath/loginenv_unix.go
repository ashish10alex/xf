//go:build darwin || linux

package toolpath

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// userPath is the PATH the user's login shell makes now.
func userPath(ctx context.Context) (string, error) {
	env, err := LoginEnv(ctx, cmp.Or(os.Getenv("SHELL"), "/bin/sh"), os.Environ())
	return env["PATH"], err
}

// LoginEnv runs shell as an interactive login shell starting from baseEnv
// and returns the environment it builds.
func LoginEnv(ctx context.Context, shell string, baseEnv []string) (map[string]string, error) {
	const mark = "__xf_env__"
	script := "printf '%s' " + mark + "; /usr/bin/env -0"
	// -i as well as -l: zsh users set PATH in .zshrc as often as in
	// .zprofile. csh takes -l only on its own, so there it is -i alone.
	// The mark skips whatever the shell's startup prints.
	args := []string{"-l", "-i", "-c", script}
	if b := filepath.Base(shell); b == "csh" || b == "tcsh" {
		args = []string{"-i", "-c", script}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Env = baseEnv
	// A session of its own, so an interactive shell can't take the terminal
	// xf runs in. A shell's startup may leave a helper running that holds
	// the output open (gitstatusd, an agent): on a timeout its whole group
	// goes, and the wait gives up a second later regardless.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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

// parseEnv reads env -0's output after mark, leaving out the variables
// that belong to the shell that printed them.
func parseEnv(out []byte, mark string) (map[string]string, bool) {
	i := bytes.LastIndex(out, []byte(mark))
	if i < 0 {
		return nil, false
	}
	env := map[string]string{}
	for _, kv := range bytes.Split(out[i+len(mark):], []byte{0}) {
		k, v, ok := strings.Cut(string(kv), "=")
		if !ok || k == "" {
			continue
		}
		switch k {
		case "_", "PWD", "OLDPWD", "SHLVL", "PS1", "PS2":
			continue
		}
		env[k] = v
	}
	return env, len(env) > 0
}
