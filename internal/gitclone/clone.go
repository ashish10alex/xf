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

// Clone downloads a repository into a folder it makes, with one branch checked
// out. It fails with a *TakenError or an error about the folder before git
// runs, or with a *Failure, having removed what it wrote and nothing else. It
// never asks for anything: git and ssh fail where they would. asked is false
// when Branch names one the remote doesn't have, and its own was taken.
func Clone(ctx context.Context, o Options) (asked bool, err error) {
	dir, err := claimFolder(o.Dir)
	if err != nil {
		return false, err
	}
	g := newGit(ctx)
	out := &output{progress: o.Progress}
	// The address goes after --, so it can't be an option. The files come
	// after, once, from the branch wanted: a switch from one to the other
	// could stop halfway.
	err = g.run(ctx, filepath.Dir(o.Dir), out, "-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=120",
		"clone", "--no-checkout", "--progress", "--origin", "origin", "--", o.URL.String(), o.Dir)
	downloaded := err == nil
	if downloaded {
		asked, err = g.checkout(ctx, o.Dir, o.Branch, out)
	}
	if err != nil {
		f := explain(ctx, o.URL, out.text(), err)
		if downloaded && f.Kind == Other {
			f.Message = "Git downloaded it, but couldn't write out its files, so the download was removed."
		}
		if dir.remove() != nil {
			f.Left = o.Dir
		}
		return false, f
	}
	return asked, nil
}

// checkout writes out the files of branch when the remote has it, else of the
// remote's own, when asked is false unless branch is "". A repository with no
// commits has no files. Refs are named in full, as a tag may have a branch's
// name.
func (g git) checkout(ctx context.Context, dir, branch string, out *output) (asked bool, err error) {
	asked = branch == ""
	if g.branchName(ctx, dir, branch) {
		remote := "refs/remotes/origin/" + branch
		asked, err = g.has(ctx, dir, "show-ref", "--verify", "--quiet", remote)
		if err != nil {
			return false, err
		}
		own, _ := g.command(ctx, dir, "symbolic-ref", "--quiet", "HEAD").Output() // fails on a detached HEAD
		if head := strings.TrimSpace(string(own)); asked && head != "refs/heads/"+branch {
			// The remote's own goes first, as git clone --branch never makes
			// it: where case doesn't count, main is in the way of Main.
			if head != "" {
				if err := g.run(ctx, dir, out, "update-ref", "--no-deref", "HEAD", remote); err != nil {
					return false, err
				}
				if err := g.run(ctx, dir, out, "update-ref", "-d", head); err != nil {
					return false, err
				}
			}
			return true, g.run(ctx, dir, out, "switch", "--progress", "--create", branch, "--track", remote)
		}
	}
	// Not rev-parse: before the first commit it takes a tag named HEAD for it.
	if commits, err := g.has(ctx, dir, "show-ref", "--verify", "--quiet", "HEAD"); err != nil || !commits {
		return asked, err
	}
	return asked, g.run(ctx, dir, out, "checkout", "--progress")
}

// branchName says whether git takes name as a branch's, as it is: not HEAD or
// @, an option, or one of its short ways to say another, which it would print.
func (g git) branchName(ctx context.Context, dir, name string) bool {
	if name == "" || name == "@" || strings.ContainsFunc(name, isControl) {
		return false
	}
	out, err := g.command(ctx, dir, "check-ref-format", "--branch", name).Output()
	return err == nil && strings.TrimRight(string(out), "\r\n") == name
}

// has is the answer of a git command that exits with 1 for no.
func (g git) has(ctx context.Context, dir string, args ...string) (bool, error) {
	err := g.command(ctx, dir, args...).Run()
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// dropped are the variables that would have git work in another repository,
// ask in a window, or print the headers it signs in with.
var dropped = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE", "GIT_CONFIG", "GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_CURL_VERBOSE", "SSH_ASKPASS", "DISPLAY_ASKPASS",
	"GIT_ASKPASS", "GIT_TERMINAL_PROMPT", "GIT_ALLOW_PROTOCOL", "GIT_SSH_COMMAND", "GCM_INTERACTIVE", "SSH_ASKPASS_REQUIRE", "LC_ALL", "LANGUAGE"}

// git runs git with no way to ask for anything, or to fetch over anything but
// https and SSH whatever the user's own rules make of the address
// (url.<base>.insteadOf).
type git struct{ env []string }

func newGit(ctx context.Context) git {
	return git{env: append(scrubbed(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never",
		"GIT_ALLOW_PROTOCOL=https:ssh", "GIT_SSH_COMMAND="+sshCommand(ctx))}
}

func (g git) command(ctx context.Context, dir string, args ...string) *cmdrun.Cmd {
	cmd := cmdrun.Git(ctx, dir, append([]string{"-c", "core.askPass="}, args...)...)
	cmd.Env = g.env
	cmd.Detach()
	return cmd
}

// run is a command whose words go to out. It fails when ctx ended, too.
func (g git) run(ctx context.Context, dir string, out *output, args ...string) error {
	cmd := g.command(ctx, dir, args...)
	cmd.Stderr = out
	err := cmd.Run()
	out.flush()
	if errors.Is(err, exec.ErrWaitDelay) { // git's own monitor holds its output
		err = nil
	}
	if err == nil {
		err = ctx.Err()
	}
	return err
}

// scrubbed is xf's environment without the dropped variables.
func scrubbed() []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropped, strings.ToUpper(name)) || strings.HasPrefix(strings.ToUpper(name), "GIT_TRACE")
	})
	return append(env, "LC_ALL=C")
}

// userConfig is a setting of the user's own Git, "" when unset. It is read in
// no repository, whose settings are for that one alone, and may be another
// user's in a shared temporary folder: GIT_DIR is a place where none can be.
func userConfig(ctx context.Context, args ...string) string {
	cmd := cmdrun.Command(ctx, "git", append([]string{"config"}, args...)...)
	cmd.Dir = os.TempDir()
	cmd.Env = append(scrubbed(), "GIT_DIR="+os.DevNull)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// sshCommand is the ssh git would run, told never to ask: one that needs a
// passphrase, or doesn't know the host, fails.
func sshCommand(ctx context.Context) string {
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		ssh = userConfig(ctx, "--get", "core.sshCommand")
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
	secretRE   = regexp.MustCompile(`(://)[^/\s]*@`)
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
