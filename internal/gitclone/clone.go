package gitclone

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
)

// Progress is how far a download is: what git is doing, and how much of it is
// done, -1 when it doesn't say.
type Progress struct {
	Phase   string `json:"phase"`
	Percent int    `json:"percent"`
}

// Options are what to download, and where to.
type Options struct {
	URL URL
	// Dir is the folder it makes (Resolve).
	Dir string
	// Branch is the one to check out, "" for the remote's own.
	Branch string
	// Progress is told of each step, from another goroutine; nil for none.
	Progress func(Progress)
}

// switchLimit bounds the switch to Branch.
const switchLimit = 2 * time.Minute

// Clone downloads a repository into a folder it makes. It fails with a
// *TakenError or an error about the folder before git runs, or with a
// *Failure, having removed what it wrote and nothing else. It never asks for
// anything: git and ssh fail where they would.
func Clone(ctx context.Context, o Options) error {
	dir, err := claimFolder(o.Dir)
	if err != nil {
		return err
	}
	// The address goes after --, so it can't be an option.
	cmd := command(ctx, filepath.Dir(o.Dir), "-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=120",
		"clone", "--progress", "--origin", "origin", "--", o.URL.String(), o.Dir)
	out := &output{progress: o.Progress}
	cmd.Stderr = out
	err = cmd.Run()
	out.flush()
	if errors.Is(err, exec.ErrWaitDelay) { // git's own monitor holds its output
		err = nil
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		f := explain(ctx, o.URL, out.text(), err)
		if dir.remove() != nil {
			f.Left = o.Dir
		}
		return f
	}
	checkout(ctx, o.Dir, o.Branch)
	return nil
}

// checkout switches to branch when the remote has it. The remote's own branch
// does when it can't.
func checkout(ctx context.Context, dir, branch string) {
	ref := "refs/remotes/origin/" + branch
	if branch == "" || !branchRE.MatchString(branch) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, switchLimit)
	defer cancel()
	if head, err := command(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD").Output(); err == nil && strings.TrimSpace(string(head)) == branch {
		return
	}
	if command(ctx, dir, "rev-parse", "--verify", "--quiet", ref).Run() != nil {
		return
	}
	_ = command(ctx, dir, "switch", "--track", "origin/"+branch).Run()
}

var branchRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+@#=-]*$`)

// dropped are the variables that would have git work in another repository,
// ask in a window, or print the headers it signs in with.
var dropped = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE", "GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_CURL_VERBOSE", "SSH_ASKPASS", "DISPLAY_ASKPASS",
	"GIT_ASKPASS", "GIT_TERMINAL_PROMPT", "GIT_ALLOW_PROTOCOL", "GIT_SSH_COMMAND", "GCM_INTERACTIVE", "SSH_ASKPASS_REQUIRE", "LC_ALL", "LANGUAGE"}

// command is git in dir, with no way to ask for anything, or to fetch over
// anything but https and SSH whatever the user's own rules make of the
// address (url.<base>.insteadOf).
func command(ctx context.Context, dir string, args ...string) *cmdrun.Cmd {
	cmd := cmdrun.Git(ctx, dir, append([]string{"-c", "core.askPass="}, args...)...)
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropped, strings.ToUpper(name)) || strings.HasPrefix(strings.ToUpper(name), "GIT_TRACE")
	})
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never",
		"GIT_ALLOW_PROTOCOL=https:ssh", "LC_ALL=C", "GIT_SSH_COMMAND="+sshCommand(ctx))
	cmd.Detach()
	return cmd
}

// sshCommand is the ssh git would run, told never to ask: one that needs a
// passphrase, or doesn't know the host, fails.
func sshCommand(ctx context.Context) string {
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		if out, err := cmdrun.Command(ctx, "git", "config", "--get", "core.sshCommand").Output(); err == nil {
			ssh = strings.TrimSpace(string(out))
		}
	}
	if path := os.Getenv("GIT_SSH"); ssh == "" && path != "" {
		ssh = "'" + strings.ReplaceAll(filepath.ToSlash(path), "'", `'\''`) + "'"
	}
	if ssh == "" {
		ssh = "ssh"
	}
	if strings.Contains(strings.ToLower(ssh), "plink") { // PuTTY's
		return ssh + " -batch"
	}
	return ssh + " -oBatchMode=yes -oConnectTimeout=30"
}

// output reads what git says: its progress, and the rest for the error.
type output struct {
	progress func(Progress)
	line     []byte
	kept     []string
	last     Progress
}

const (
	maxLine = 4 << 10
	maxKept = 60
)

func (o *output) Write(b []byte) (int, error) {
	for rest := b; len(rest) > 0; {
		i := bytes.IndexAny(rest, "\r\n")
		if i < 0 {
			o.add(rest)
			break
		}
		o.add(rest[:i])
		o.flush()
		rest = rest[i+1:]
	}
	return len(b), nil
}

func (o *output) add(b []byte) {
	o.line = append(o.line, b[:min(len(b), maxLine-len(o.line))]...)
}

// flush ends the line read so far.
func (o *output) flush() {
	line := clean(string(o.line))
	o.line = o.line[:0]
	if line == "" {
		return
	}
	if p, ok := parseProgress(line); ok {
		if p != o.last && o.progress != nil {
			o.progress(p)
		}
		o.last = p
		return
	}
	if len(o.kept) == maxKept {
		o.kept = slices.Delete(o.kept, 0, 1)
	}
	o.kept = append(o.kept, line)
}

func (o *output) text() string { return strings.Join(o.kept, "\n") }

var (
	progressRE = regexp.MustCompile(`^(?:remote: )?([A-Z][a-z]+(?: [a-z]+)*): +(?:(\d{1,3})% |\d+[, ])`)
	secretRE   = regexp.MustCompile(`(://)[^/@\s]+@`)
	escapeRE   = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
)

// phases are git's words for its steps, as the page says them.
var phases = map[string]string{
	"Enumerating objects": "Preparing", "Counting objects": "Preparing", "Compressing objects": "Preparing",
	"Receiving objects": "Downloading", "Resolving deltas": "Unpacking", "Updating files": "Writing files", "Filtering content": "Writing files",
}

func parseProgress(line string) (Progress, bool) {
	m := progressRE.FindStringSubmatch(line)
	if m == nil || phases[m[1]] == "" {
		return Progress{}, false
	}
	p := Progress{Phase: phases[m[1]], Percent: -1}
	if n, err := strconv.Atoi(m[2]); err == nil && p.Phase != "Preparing" {
		p.Percent = min(n, 100)
	}
	return p, true
}

// clean is a line from git, or from the host through it, fit to show: with no
// control characters, and no user name or password in an address.
func clean(line string) string {
	line = escapeRE.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		if isControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(line, "?"))
	return strings.TrimSpace(secretRE.ReplaceAllString(line, "$1"))
}
