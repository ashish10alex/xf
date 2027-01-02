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
	_, err := Clone(context.Background(), Options{URL: mustURL(t, "ssh://git@git.example:2222/acme/orders.git"), Dir: dir, Branch: "release",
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
	if got := gitclonetest.Git(t, dir, "status", "--porcelain"); got != "" || !exists(filepath.Join(dir, "workflow_settings.yaml")) {
		t.Errorf("status = %q", got)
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
	gitclonetest.Git(t, bare, "update-ref", "refs/tags/refs/remotes/origin/tagged", "refs/heads/main")
	gitclonetest.Use(t, gitclonetest.Serve, bare)
	for branch, want := range map[string]bool{"": true, "main": true, "gone": false, "--orphan": false, "HEAD": false, "@": false, "tagged": false, "@{-1}": false, "main~0": false, "a\x00b": false} {
		dir := filepath.Join(t.TempDir(), "orders")
		asked, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: branch})
		if err != nil || asked != want {
			t.Fatalf("branch %q: %v, %v", branch, asked, err)
		}
		if got := gitclonetest.Git(t, dir, "symbolic-ref", "--short", "HEAD"); got != "main" {
			t.Errorf("branch %q: on %s", branch, got)
		}
	}
}

// Any name git takes is a branch's, the remote's own or not, and a tag of the
// same name is another thing.
func TestCloneBranchNames(t *testing.T) {
	for _, branch := range []string{"trunk", "développement", "feat(1)", "a/b"} {
		bare := gitclonetest.Repo(t, "workflow_settings.yaml")
		gitclonetest.Git(t, bare, "branch", branch, "main")
		for _, tag := range []string{"main", branch, "origin/main", "origin/" + branch} {
			gitclonetest.Git(t, bare, "update-ref", "refs/tags/"+tag, "refs/heads/main")
		}
		gitclonetest.Use(t, gitclonetest.Serve, bare)
		for _, own := range []string{"main", branch} {
			gitclonetest.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/"+own)
			dir := filepath.Join(t.TempDir(), "orders")
			if asked, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: branch}); err != nil || !asked {
				t.Errorf("%s, the remote's own %s: %v, %v %+v", branch, own, asked, err, err)
				continue
			}
			if got := gitclonetest.Git(t, dir, "symbolic-ref", "HEAD"); got != "refs/heads/"+branch {
				t.Errorf("%s, the remote's own %s: on %s", branch, own, got)
			}
			if got := gitclonetest.Git(t, dir, "for-each-ref", "--format=%(upstream)", "refs/heads/"+branch); got != "refs/remotes/origin/"+branch {
				t.Errorf("%s, the remote's own %s: tracks %q", branch, own, got)
			}
			if got := gitclonetest.Git(t, dir, "status", "--porcelain"); got != "" || !exists(filepath.Join(dir, "workflow_settings.yaml")) {
				t.Errorf("%s, the remote's own %s: status %q", branch, own, got)
			}
		}
	}
}

// The remote's own branch is not in the way of one that a file system where
// case doesn't count takes for it, or for its folder.
func TestCloneBranchesThatDifferInCase(t *testing.T) {
	for _, branch := range []string{"Main", "MAIN/x"} {
		bare := gitclonetest.Repo(t, "workflow_settings.yaml")
		commit := gitclonetest.Git(t, bare, "commit-tree", "-p", "refs/heads/main", "-m", "other", "refs/heads/main^{tree}")
		// Git won't make both here, but reads them from its one file of refs.
		refs := gitclonetest.Git(t, bare, "for-each-ref", "--format=%(objectname) %(refname)")
		gitclonetest.Git(t, bare, "pack-refs", "--all")
		write(t, filepath.Join(bare, "packed-refs"), refs+"\n"+commit+" refs/heads/"+branch+"\n")
		gitclonetest.Use(t, gitclonetest.Serve, bare)
		dir := filepath.Join(t.TempDir(), "orders")
		if asked, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: branch}); err != nil || !asked {
			t.Errorf("%s: %v, %v %+v", branch, asked, err, err)
			continue
		}
		if got := gitclonetest.Git(t, dir, "for-each-ref", "--format=%(refname) %(objectname) %(upstream)", "refs/heads"); got != "refs/heads/"+branch+" "+commit+" refs/remotes/origin/"+branch {
			t.Errorf("%s: branches %q", branch, got)
		}
		if got := gitclonetest.Git(t, dir, "symbolic-ref", "HEAD"); got != "refs/heads/"+branch {
			t.Errorf("%s: on %s", branch, got)
		}
		if got := gitclonetest.Git(t, dir, "status", "--porcelain"); got != "" || !exists(filepath.Join(dir, "workflow_settings.yaml")) {
			t.Errorf("%s: status %q", branch, got)
		}
	}
}

// A remote whose own branch has no commits still gives the one wanted.
func TestCloneFromAnUnbornBranch(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	gitclonetest.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/unborn")
	gitclonetest.Use(t, gitclonetest.Serve, bare)
	dir := filepath.Join(t.TempDir(), "orders")
	asked, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: "release"})
	if err != nil || !asked {
		t.Fatalf("%v, %v %+v", asked, err, err)
	}
	if got := gitclonetest.Git(t, dir, "symbolic-ref", "HEAD"); got != "refs/heads/release" || !exists(filepath.Join(dir, "workflow_settings.yaml")) {
		t.Errorf("on %s", got)
	}
}

// A tag may be named HEAD, which isn't the commit of a branch with none.
func TestCloneWithATagNamedHEAD(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	gitclonetest.Git(t, bare, "update-ref", "refs/tags/HEAD", gitclonetest.Git(t, bare, "rev-parse", "main"))
	gitclonetest.Use(t, gitclonetest.Serve, bare)
	for _, c := range []struct {
		own   string
		files bool
	}{{"main", true}, {"unborn", false}} {
		gitclonetest.Git(t, bare, "symbolic-ref", "HEAD", "refs/heads/"+c.own)
		dir := filepath.Join(t.TempDir(), "orders")
		if _, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: "gone"}); err != nil {
			t.Errorf("own branch %s: %v %+v", c.own, err, err)
			continue
		}
		if got := gitclonetest.Git(t, dir, "symbolic-ref", "HEAD"); got != "refs/heads/"+c.own || exists(filepath.Join(dir, "workflow_settings.yaml")) != c.files {
			t.Errorf("own branch %s: on %s, files %v wanted", c.own, got, c.files)
		}
	}
}

// A remote with no branch checked out gives its commit, and one with no
// commits an empty folder.
func TestCloneWithoutAnyBranch(t *testing.T) {
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	gitclonetest.Git(t, bare, "update-ref", "--no-deref", "HEAD", gitclonetest.Git(t, bare, "rev-parse", "main"))
	empty := filepath.Join(t.TempDir(), "empty.git")
	gitclonetest.Git(t, t.TempDir(), "init", "-q", "--bare", empty)
	for repo, files := range map[string]bool{bare: true, empty: false} {
		gitclonetest.Use(t, gitclonetest.Serve, repo)
		dir := filepath.Join(t.TempDir(), "orders")
		if _, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: dir, Branch: "gone"}); err != nil {
			t.Fatal(err)
		}
		if exists(filepath.Join(dir, "workflow_settings.yaml")) != files || gitclonetest.Git(t, dir, "status", "--porcelain") != "" {
			t.Errorf("%s: files %v wanted", filepath.Base(repo), files)
		}
	}
}

// filtered is a bare repository whose branch release has files that go
// through a filter of the user's Git: this test binary, doing mode.
func filtered(t *testing.T, mode string) string {
	t.Helper()
	bare := gitclonetest.Repo(t, "workflow_settings.yaml")
	work := filepath.Join(t.TempDir(), "work")
	gitclonetest.Git(t, filepath.Dir(work), "clone", "-q", "-b", "release", bare, work)
	write(t, filepath.Join(work, ".gitattributes"), "*.yaml filter=test\n")
	gitclonetest.Git(t, work, "add", ".")
	gitclonetest.Git(t, work, "commit", "-q", "-m", "filter")
	gitclonetest.Git(t, work, "push", "-q")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config")
	write(t, cfg, "[filter \"test\"]\n\trequired = true\n\tsmudge = \""+gitclonetest.Env+"='"+mode+"' '"+filepath.ToSlash(exe)+"'\"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	return bare
}

// Stopped or failing as it writes the files out, a download is no more there
// than one that never came.
func TestCloneThatCantWriteItsFiles(t *testing.T) {
	for mode, want := range map[string]Kind{gitclonetest.Filter: Cancelled, "it broke": Other, "git-lfs smudge: git-lfs: command not found": NoLFS} {
		t.Run(string(want), func(t *testing.T) {
			gitclonetest.Use(t, gitclonetest.Serve, filtered(t, mode))
			home := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := Clone(ctx, Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(home, "repos", "orders"), Branch: "release",
				Progress: func(p Progress) {
					if mode == gitclonetest.Filter && p.Phase == "Writing files" {
						cancel()
					}
				}})
			var f *Failure
			if !errors.As(err, &f) || f.Kind != want || f.Left != "" || want == Other && !strings.Contains(f.Message, "write out its files") {
				t.Errorf("clone = %+v, %v", f, err)
			}
			if left, _ := os.ReadDir(home); len(left) != 0 {
				t.Errorf("left %v", left)
			}
		})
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
		if _, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: path}); !errors.As(err, &taken) {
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
			_, err := Clone(context.Background(), Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(home, "repos", "orders")})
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
	_, err := Clone(ctx, Options{URL: mustURL(t, "git@git.example:acme/orders.git"), Dir: filepath.Join(home, "repos", "orders"),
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
			_, err = Clone(context.Background(), Options{URL: mustURL(t, srv.URL+"/acme/orders.git"), Dir: filepath.Join(home, "orders")})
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
	_, err := Clone(context.Background(), Options{URL: mustURL(t, "https://git.example/acme/orders.git"), Dir: dir})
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
		"remote: \x1b[31mno\x07\x1b[0m\nfatal: unable to access 'https://me:s3c@r@et@h/a@b': no\nlast"))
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
	if text := o.text(); text != "Cloning into 'x'...\nremote: no\nfatal: unable to access 'https://h/a@b': no\nlast" {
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

// The settings of the repository xf runs in are that one's alone.
func TestUserConfigIsNoRepositorys(t *testing.T) {
	bare := gitclonetest.Repo(t, "a")
	gitclonetest.Git(t, bare, "config", "core.sshCommand", "the repository's")
	gitclonetest.Git(t, bare, "config", "credential.helper", "the repository's")
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_DIR", bare)
	t.Chdir(bare)
	if got := sshCommand(context.Background()); !strings.HasPrefix(got, "ssh ") {
		t.Errorf("ssh command = %s", got)
	}
	if c := (Computer{}).ReadComputer(context.Background(), t.TempDir(), mustURL(t, "https://git.example/a/b")); c.Keeps {
		t.Error("the repository's credential helper was counted")
	}
	cfg := filepath.Join(t.TempDir(), "config")
	write(t, cfg, "[core]\n\tsshCommand = mine -v\n")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	if got := sshCommand(context.Background()); !strings.HasPrefix(got, "mine -v ") {
		t.Errorf("the user's own ssh command = %s", got)
	}
}

// Nor are those of one somebody left in the temporary folder, or made of it.
func TestUserConfigIgnoresTheTemporaryFolder(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(t.TempDir(), "config")
	write(t, cfg, "[user]\n\tname = me\n")
	for _, dir := range []string{tmp, filepath.Join(tmp, "xf-no-repository")} {
		gitclonetest.Git(t, filepath.Dir(tmp), "init", "-q", "--bare", dir)
		gitclonetest.Git(t, dir, "config", "core.sshCommand", "planted")
		gitclonetest.Git(t, dir, "config", "credential.helper", "planted")
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	if os.TempDir() != tmp {
		t.Fatalf("the temporary folder is %s", os.TempDir())
	}
	for _, args := range [][]string{{"--get", "core.sshCommand"}, {"--get-urlmatch", "credential.helper", "https://git.example/a/b"}} {
		if got := userConfig(context.Background(), args...); got != "" {
			t.Errorf("%v = %q", args, got)
		}
	}
	if got := userConfig(context.Background(), "--get", "user.name"); got != "me" {
		t.Errorf("the user's own = %q", got)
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
