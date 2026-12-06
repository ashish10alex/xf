package main

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// loginEnvRefreshAge is how old a cached login-shell environment can be
// before xf.app refreshes it in the background after launching, so changes
// to files sourced indirectly by shell startup are picked up without
// slowing down launch.
const loginEnvRefreshAge = 10 * time.Minute

type envFileStamp struct {
	Path    string    `json:"path"`
	Exists  bool      `json:"exists"`
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"modTime,omitzero"`
}

type loginEnvCache struct {
	Shell string            `json:"shell"`
	Home  string            `json:"home"`
	User  string            `json:"user"`
	Files []envFileStamp    `json:"files"`
	Saved time.Time         `json:"saved"`
	Env   map[string]string `json:"env"`
}

func loginEnvCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "xf", "login-env.json")
}

// shellRCFiles are the startup files whose size and modification time
// invalidate the cached login-shell environment when edited.
func shellRCFiles(shell, home, zdotdir string) []string {
	files := []string{shell, "/etc/paths", "/etc/paths.d"}
	switch filepath.Base(shell) {
	case "zsh":
		zdot := cmp.Or(zdotdir, home)
		files = append(files,
			"/etc/zshenv", "/etc/zprofile", "/etc/zshrc", "/etc/zlogin",
			filepath.Join(zdot, ".zshenv"),
			filepath.Join(zdot, ".zprofile"),
			filepath.Join(zdot, ".zshrc"),
			filepath.Join(zdot, ".zlogin"),
		)
	case "bash":
		files = append(files,
			"/etc/profile", "/etc/bashrc",
			filepath.Join(home, ".bash_profile"),
			filepath.Join(home, ".bash_login"),
			filepath.Join(home, ".profile"),
			filepath.Join(home, ".bashrc"),
		)
	case "fish":
		files = append(files,
			filepath.Join(home, ".config", "fish", "config.fish"),
			filepath.Join(home, ".config", "fish", "conf.d"),
			filepath.Join(home, ".config", "fish", "fish_variables"),
		)
	default:
		files = append(files,
			"/etc/profile",
			filepath.Join(home, ".profile"),
			filepath.Join(home, ".cshrc"),
			filepath.Join(home, ".tcshrc"),
			filepath.Join(home, ".login"),
		)
	}
	return files
}

func stampEnvFiles(paths []string) []envFileStamp {
	stamps := make([]envFileStamp, len(paths))
	for i, p := range paths {
		s := envFileStamp{Path: p}
		if fi, err := os.Stat(p); err == nil {
			s.Exists = true
			s.Size = fi.Size()
			s.ModTime = fi.ModTime().UTC()
		}
		stamps[i] = s
	}
	return stamps
}

func envStampsEqual(a, b []envFileStamp) bool {
	return slices.EqualFunc(a, b, func(x, y envFileStamp) bool {
		return x.Path == y.Path && x.Exists == y.Exists && x.Size == y.Size && x.ModTime.Equal(y.ModTime)
	})
}

func readLoginEnvCache(path, shell, home, user string, stamps []envFileStamp) (loginEnvCache, bool) {
	if path == "" {
		return loginEnvCache{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return loginEnvCache{}, false
	}
	var c loginEnvCache
	if err := json.Unmarshal(b, &c); err != nil {
		return loginEnvCache{}, false
	}
	if c.Shell != shell || c.Home != home || c.User != user || len(c.Env) == 0 {
		return loginEnvCache{}, false
	}
	if !envStampsEqual(c.Files, stamps) {
		return loginEnvCache{}, false
	}
	return c, true
}

func writeLoginEnvCache(path string, c loginEnvCache) error {
	if path == "" {
		return nil
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// os.CreateTemp creates the file 0600, so shell variables never sit
	// world-readable on disk, and renaming replaces the cache atomically.
	tmp, err := os.CreateTemp(dir, ".login-env-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
