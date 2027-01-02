package gitclone

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

// Kind is why a download failed.
type Kind string

const (
	// SignIn is a host that wants a sign-in git has none for, or refused it.
	SignIn Kind = "signin"
	// NoAccess is a host that knows who asks, or says so little that it may,
	// and has no such repository for them.
	NoAccess Kind = "noaccess"
	// HostKey is an SSH host this computer hasn't met; HostKeyChanged one
	// whose key isn't the one it met.
	HostKey        Kind = "hostkey"
	HostKeyChanged Kind = "hostkey-changed"
	Offline        Kind = "offline"
	Certificate    Kind = "certificate"
	NoSpace        Kind = "space"
	FileName       Kind = "filename"
	Permission     Kind = "permission"
	NoGit          Kind = "nogit"
	NoSSH          Kind = "nossh"
	Cancelled      Kind = "cancelled"
	Other          Kind = "other"
)

// Failure is a download that failed.
type Failure struct {
	Kind Kind
	// SSH says it went over SSH, which the user's Git settings can make of an
	// https address.
	SSH bool
	// Message says what happened, and Output is git's own words, cleaned.
	Message string
	Output  string
	// Left is the folder when what was written couldn't be removed.
	Left string
}

func (f *Failure) Error() string { return f.Message }

// signs are words of git, ssh, curl, GitHub and GitLab that tell each kind, in
// the order to look for them. All are as LC_ALL=C has them.
var signs = []struct {
	kind Kind
	ssh  bool
	any  []string
}{
	{NoSpace, false, []string{"no space left on device", "not enough space", "disk quota exceeded", "disk full"}},
	{HostKeyChanged, true, []string{"remote host identification has changed"}},
	{HostKey, true, []string{"host key verification failed", "host key is not cached", "host key does not match"}},
	{NoSSH, true, []string{"cannot run ssh", "ssh: not found", "ssh: command not found"}},
	{SignIn, true, []string{"permission denied (", "too many authentication failures", "no supported authentication methods"}},
	{SignIn, false, []string{"could not read username", "could not read password", "terminal prompts disabled", "authentication failed",
		"returned error: 401", "invalid username or password", "invalid username or token", "access denied"}},
	{NoAccess, false, []string{"returned error: 403", "returned error: 404", "repository not found", "could not be found", "not found",
		"does not appear to be a git repository", "permission to ", "could not read from remote repository", "don't have permission"}},
	{Certificate, false, []string{"ssl certificate", "certificate verification failed", "certificate verify failed", "schannel", "unable to get local issuer"}},
	{Offline, false, []string{"could not resolve", "failed to connect", "couldn't connect", "connection timed out", "operation timed out", "network is unreachable",
		"no route to host", "connection refused", "connection reset", "connection closed", "operation too slow", "timed out"}},
	{FileName, false, []string{"invalid path", "filename too long", "file name too long", "unable to create file", "illegal byte sequence"}},
	{Permission, false, []string{"permission denied", "read-only file system", "operation not permitted"}},
}

// unreachable are the words of a host ssh didn't reach, which git follows with
// "Could not read from remote repository" whatever went wrong.
var unreachable = []string{"could not resolve hostname", "connect to host", "connection closed by", "connection reset by", "kex_exchange_identification"}

// explain is why git failed to download u, from what it said.
func explain(ctx context.Context, u URL, out string, err error) *Failure {
	f := &Failure{Kind: Other, SSH: u.SSH, Output: out}
	low := strings.ToLower(out)
	has := func(words []string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch {
	case ctx.Err() != nil:
		f.Kind = Cancelled
	case errors.Is(err, exec.ErrNotFound):
		f.Kind = NoGit
	case has(unreachable) && !strings.Contains(low, "host key verification failed"):
		f.Kind = Offline
	default:
		for _, s := range signs {
			if has(s.any) {
				f.Kind, f.SSH = s.kind, f.SSH || s.ssh
				break
			}
		}
	}
	host := u.HostName()
	over := "HTTPS"
	if f.SSH {
		over = "SSH"
	}
	switch f.Kind {
	case SignIn:
		f.Message = host + " wants you to sign in: Git on this computer has no sign-in for it over " + over + " that works."
	case NoAccess:
		f.Message = host + " says there is no " + strings.TrimSuffix(u.Path, ".git") + ", or the account Git signs in with can't read it."
	case HostKey:
		f.Message = "This computer hasn't connected to " + host + " over SSH before, so you need to say that you trust it."
	case HostKeyChanged:
		f.Message = host + " isn't showing the SSH key it showed this computer before. Its owner may have changed it, or something between you and it is pretending to be it. Ask whoever runs " + host + " before you go on."
	case Offline:
		f.Message = "Git couldn't reach " + host + ". Check your connection, and your VPN if " + host + " needs one."
	case Certificate:
		f.Message = "Git doesn't trust " + host + "'s certificate. A company's own host often needs its certificate added to Git: ask whoever runs it."
	case NoSpace:
		f.Message = "The disk is full, so the download was removed. Free some space, or choose a folder on another disk."
	case FileName:
		f.Message = "The repository has a file whose name this computer can't save, so the download was removed."
	case Permission:
		f.Message = "xf can't write in that folder. Choose another."
	case NoGit:
		f.Message = "Git isn't installed on this computer."
	case NoSSH:
		f.Message = "SSH isn't installed on this computer, and " + host + "'s address uses it."
	case Cancelled:
		f.Message = "Download cancelled."
	default:
		f.Message = "Git couldn't download it."
	}
	return f
}
