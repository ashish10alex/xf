package gitclone

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/gitclone/gitclonetest"
)

func TestMain(m *testing.M) {
	gitclonetest.Main()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t",
		"GIT_COMMITTER_EMAIL": "t@t", "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func mustURL(t *testing.T, raw string) URL {
	t.Helper()
	u, err := ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCloneOverSSH(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	gitclonetest.Use(t, gitclonetest.Serve, bare)
	log := filepath.Join(t.TempDir(), "args")
	t.Setenv(gitclonetest.LogEnv, log)
	dir := filepath.Join(t.TempDir(), "repos", "my orders")
	var mu sync.Mutex
	var phases []string
	err := Clone(context.Background(), Options{URL: mustURL(t, "ssh://git@git.example:2222/acme/orders.git"), Dir: dir, Branch: "release",
		Progress: func(p Progress) { mu.Lock(); defer mu.Unlock(); phases = append(phases, p.Phase) }})
	if err != nil {
		t.Fatalf("%v\n%+v", err, err)
	}
	if got := gitclonetest.Git(t, dir, "symbolic-ref", "--short", "HEAD"); got != "release" {
		t.Errorf("on branch %s", got)
	}
	if got := gitclonetest.Git(t, dir, "remote", "get-url", "origin"); got != "ssh://git@git.example:2222/acme/orders.git" {
		t.Errorf("origin = %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "workflow_settings.yaml")); err != nil {
		t.Error(err)
	}
	if !slices.Contains(phases, "Downloading") {
		t.Errorf("progress = %q", phases)
	}
	args, _ := os.ReadFile(log)
	for _, want := range []string{"-oBatchMode=yes", "2222", "git@git.example"} {
		if !slices.Contains(strings.Split(string(args), "\n"), want) {
			t.Errorf("ssh got %q, without %s", args, want)
		}
	}
}

// A branch the remote doesn't have leaves the one it gives.
func TestCloneWithoutTheBranch(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	gitclonetest.Use(t, gitclonetest.Serve, bare)
	for _, branch := range []string{"", "gone", "--orphan", "main"} {
		dir := filepath.Join(t.TempDir(), "orders")
		if err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: branch}); err != nil {
			t.Fatal(err)
		}
		if got := gitclonetest.Git(t, dir, "symbolic-ref", "--short", "HEAD"); got != "main" {
			t.Errorf("branch %q: on %s", branch, got)
		}
	}
}

func TestCloneNeverTouchesAFolderThatIsThere(t *testing.T) {
	gitclonetest.Use(t, "must not run", "")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "orders", "mine"), "keep")
	empty := filepath.Join(dir, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "orders"), empty, filepath.Join(dir, "orders", "mine")} {
		var taken *TakenError
		if err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: path}); !errors.As(err, &taken) {
			t.Errorf("clone to %s = %v", path, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "orders", "mine")); err != nil || string(b) != "keep" || !exists(empty) {
		t.Errorf("a folder that was there changed: %q %v", b, err)
	}
}

func TestCloneFailureCleansUp(t *testing.T) {
	for out, want := range map[string]Kind{
		"git@git.example: Permission denied (publickey).":                                 SignIn,
		"Host key verification failed.":                                                   HostKey,
		"WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.": HostKeyChanged,
		"ssh: Could not resolve hostname git.example: nodename nor servname provided":     Offline,
		"ssh: connect to host git.example port 22: Connection refused":                    Offline,
		"ERROR: Repository not found.":                                                    NoAccess,
	} {
		t.Run(string(want), func(t *testing.T) {
			gitclonetest.Use(t, out, "")
			home := t.TempDir()
			err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(home, "repos", "orders")})
			var f *Failure
			if !errors.As(err, &f) || f.Kind != want || !f.SSH || !strings.Contains(f.Message, "git.example") || f.Left != "" {
				t.Errorf("%q: %+v, %v, want %s", out, f, err, want)
			}
			if left, _ := os.ReadDir(home); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

func TestCloneCancelled(t *testing.T) {
	gitclonetest.Use(t, gitclonetest.Block, "")
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The fake ssh never answers: only the cancel ends this.
	err := Clone(ctx, Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(home, "repos", "orders"),
		Progress: func(Progress) { cancel() }})
	var f *Failure
	if !errors.As(err, &f) || f.Kind != Cancelled {
		t.Errorf("clone = %v", err)
	}
	if left, _ := os.ReadDir(home); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// Over https a host that wants a sign-in, or refuses one, fails at once: no
// prompt, and no askpass program of the user's.
func TestCloneOverHTTPSNeverAsks(t *testing.T) {
	for status, want := range map[int]Kind{http.StatusUnauthorized: SignIn, http.StatusForbidden: NoAccess, http.StatusNotFound: NoAccess} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(status)
			}))
			defer srv.Close()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			asked := filepath.Join(t.TempDir(), "asked")
			t.Setenv("GIT_SSL_NO_VERIFY", "1")
			t.Setenv("GIT_ASKPASS", exe)
			t.Setenv("SSH_ASKPASS", exe)
			t.Setenv(gitclonetest.LogEnv, asked)
			t.Setenv(gitclonetest.Env, "a password")
			home := t.TempDir()
			err = Clone(context.Background(), Options{URL: mustURL(t, srv.URL+"/acme/orders.git"), Dir: filepath.Join(home, "orders")})
			var f *Failure
			if !errors.As(err, &f) || f.Kind != want || f.SSH {
				t.Errorf("clone = %+v, %v, want %s", f, err, want)
			}
			if exists(asked) {
				t.Error("an askpass program was run")
			}
			if left, _ := os.ReadDir(home); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// The user's Git settings can send an address elsewhere, never to a protocol
// xf doesn't allow.
func TestCloneKeepsToItsProtocols(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	cfg := filepath.Join(t.TempDir(), "config")
	write(t, cfg, "[url \"file://"+filepath.ToSlash(filepath.Dir(bare))+"/\"]\n\tinsteadOf = https://git.example/acme/\n")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	dir := filepath.Join(t.TempDir(), "orders")
	err := Clone(context.Background(), Options{URL: mustURL(t, "https://git.example/acme/orders.git"), Dir: dir})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(f.Output, "not allowed") || exists(dir) {
		t.Errorf("clone = %+v, %v", f, err)
	}
}

func TestOutputIsCleaned(t *testing.T) {
	var got []Progress
	o := &output{progress: func(p Progress) { got = append(got, p) }}
	r := bufio.NewReader(strings.NewReader("Cloning into 'x'...\nremote: Counting objects: 50% (1/2)\rremote: Counting objects: 100% (2/2), done.\n" +
		"Receiving objects:  12% (1/8)\rReceiving objects:  12% (1/8), 1.2 MiB | 3.00 MiB/s\rReceiving objects: 100% (8/8), done.\n" +
		"remote: \x1b[31mno\x07\x1b[0m\nfatal: unable to access 'https://me:s3cret@h/a': no\nlast"))
	for { // in pieces, as a pipe gives them
		b := make([]byte, 7)
		n, err := r.Read(b)
		_, _ = o.Write(b[:n])
		if err != nil {
			break
		}
	}
	o.flush()
	want := []Progress{{"Preparing", -1}, {"Downloading", 12}, {"Downloading", 100}}
	if !slices.Equal(got, want) {
		t.Errorf("progress = %v", got)
	}
	if text := o.text(); text != "Cloning into 'x'...\nremote: no\nfatal: unable to access 'https://h/a': no\nlast" {
		t.Errorf("text = %q", text)
	}
}

func TestSteps(t *testing.T) {
	none := func(string) (string, error) { return "", exec.ErrNotFound }
	only := func(name string) func(string) (string, error) {
		return func(n string) (string, error) {
			if n == name {
				return n, nil
			}
			return none(n)
		}
	}
	const key = "ssh-ed25519 AAAA me@here"
	for _, c := range []struct {
		name, url string
		pc        Computer
		kind      Kind
		ssh       bool
		want      []string // in order, in the steps as text
	}{
		{"github", "https://github.com/a/b", Computer{LookPath: only("gh")}, SignIn, false, []string{"gh auth login --hostname github.com --git-protocol https --web"}},
		{"github enterprise", "https://github.acme.example/a/b", Computer{LookPath: only("brew")}, SignIn, false, []string{"brew install gh && gh auth login --hostname github.acme.example"}},
		{"no gh", "https://github.com/a/b", Computer{LookPath: none}, NoAccess, false, []string{"https://cli.github.com", "gh auth login"}},
		{"gitlab", "https://gitlab.acme.example:8443/a/b", Computer{LookPath: none, Keeps: true}, SignIn, false,
			[]string{"https://gitlab.acme.example:8443/-/user_settings/personal_access_tokens", "the token as the password", "git ls-remote https://gitlab.acme.example:8443/a/b"}},
		{"other", "https://git.example/a/b", Computer{LookPath: none}, SignIn, false, []string{"credential helper", "git ls-remote https://git.example/a/b"}},
		{"ssh, no key", "git@github.com:a/b", Computer{LookPath: none}, SignIn, true, []string{"ssh-keygen -t ed25519", "again"}},
		{"ssh", "git@gitlab.com:a/b", Computer{LookPath: none, Key: key}, SignIn, true, []string{"https://gitlab.com/-/user_settings/ssh_keys", key, "ssh-add"}},
		{"ssh by the user's settings", "https://github.com/a/b", Computer{LookPath: none, Key: key}, SignIn, true, []string{"https://github.com/settings/ssh/new"}},
		{"new host", "ssh://me@git.example:2222/a/b", Computer{LookPath: none}, HostKey, true, []string{"ssh -T -p 2222 me@git.example"}},
		{"github's host", "git@github.com:a/b", Computer{LookPath: none}, HostKey, true, []string{"githubs-ssh-key-fingerprints", "ssh -T git@github.com"}},
		{"changed host", "git@github.com:a/b", Computer{LookPath: none}, HostKeyChanged, true, nil},
		{"offline", "git@github.com:a/b", Computer{LookPath: none}, Offline, true, nil},
	} {
		u := mustURL(t, c.url)
		steps := c.pc.Steps(&Failure{Kind: c.kind, SSH: c.ssh}, u, HostKind(u))
		text := ""
		for _, s := range steps {
			text += strings.Join([]string{s.Text, s.Link, s.Copy, s.Command, "\n"}, " ")
		}
		if (len(steps) == 0) != (c.want == nil) {
			t.Errorf("%s: %+v", c.name, steps)
		}
		rest := text
		for _, w := range c.want {
			_, after, ok := strings.Cut(rest, w)
			if !ok {
				t.Errorf("%s: no %q in order in\n%s", c.name, w, text)
			}
			rest = after
		}
	}
}

func TestReadComputer(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".ssh", "id_rsa.pub"), "ssh-rsa AAAA old\n")
	write(t, filepath.Join(home, ".ssh", "id_ed25519.pub"), "ssh-ed25519 AAAA new\n")
	cfg := filepath.Join(t.TempDir(), "config")
	write(t, cfg, "[credential \"https://github.com\"]\n\thelper = store\n")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	c := Computer{}.ReadComputer(context.Background(), home, mustURL(t, "https://github.com/a/b"))
	if c.Key != "ssh-ed25519 AAAA new" || !c.Keeps {
		t.Errorf("computer = %+v", c)
	}
	if c := (Computer{}).ReadComputer(context.Background(), home, mustURL(t, "https://git.example/a/b")); c.Keeps {
		t.Error("another host's helper was counted")
	}
}

func TestHostKind(t *testing.T) {
	for raw, want := range map[string]forge.Kind{
		"https://github.com/a/b": forge.GitHub, "git@ssh.github.com:a/b": forge.GitHub, "https://gitlab.acme.example/a/b": forge.GitLab,
		"https://git.gitlab-eu.example/a/b": forge.GitLab, "https://git.example/github/b": "", "https://mygithub.example/a": "",
	} {
		if got := HostKind(mustURL(t, raw)); got != want {
			t.Errorf("HostKind(%s) = %q, want %q", raw, got, want)
		}
	}
}
