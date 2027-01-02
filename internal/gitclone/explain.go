package gitclone

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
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
	// NoLFS is a repository that keeps files in Git LFS, which isn't here.
	NoLFS     Kind = "nolfs"
	Cancelled Kind = "cancelled"
	Other     Kind = "other"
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

// signs tell each kind by the words of git, ssh, curl and the hosts, in the
// order to look for them: what one says for certain, before what several do.
// All are as LC_ALL=C has them, in any case; ^ and $ are a line's.
//
// Git ends most failures over SSH with "Could not read from remote
// repository", and many programs say "not found", so neither says anything by
// itself: a host without the repository has words of its own.
var signs = []struct {
	kind Kind
	said *regexp.Regexp
}{
	{NoSpace, anyOf(`no space left on device|not enough space|disk quota exceeded|disk full`)},
	{NoLFS, anyOf(`git-lfs.*(?:not found|no such file)|'lfs' is not a git command`)},
	{HostKeyChanged, anyOf(`remote host identification has changed`)},
	{HostKey, anyOf(`host key verification failed|host key is not cached|host key does not match`)},
	// The shell git starts ssh with names the whole command first (sshCommand).
	{NoSSH, anyOf(`cannot run ssh|(?:-oConnectTimeout=30| -batch): .*(?:not found|no such file or directory|permission denied|cannot execute.*)$`)},
	{SignIn, anyOf(`permission denied \(|too many authentication failures|no supported authentication methods`)},
	{SignIn, anyOf(`could not read (?:username|password)|terminal prompts disabled|authentication failed|returned error: 401|` +
		`invalid username or (?:password|token)|http basic: access denied`)},
	{NoAccess, anyOf(`returned error: 40[34]|repository not found|^fatal: repository '.*' not found|does not appear to be a git repository|` +
		`project you were looking for could not be found|don't have permission to view|permission to \S+ denied|` +
		`repository does not exist|does not exist or you do not have (?:access|permission)|may not have access to this repository|enforced saml sso|` +
		`not allowed to download code from this project|not permitted to access this repository|you need the git '\w+' permission|` +
		`^(?:remote: )?unauthorized\.?$`)},
	{Certificate, anyOf(`ssl certificate|certificate verif|certificate subject name|unable to get local issuer|sec_e_untrusted_root|sec_e_wrong_principal|cert_e_|crypt_e_`)},
	{Offline, anyOf(`could not resolve|name resolution|failed to connect|couldn't connect|connect to host|connection (?:timed out|refused|reset|closed|aborted)|` +
		`timed out|operation too slow|network is unreachable|no route to host|kex_exchange_identification|closed by remote host|` +
		`from proxy after connect|connect tunnel failed|proxy connect aborted|empty reply from server|rpc failed|early eof`)},
	{FileName, anyOf(`invalid path '|file ?name too long|illegal byte sequence|unable to create file .*: invalid argument`)},
	{Permission, anyOf(`^(?:error|fatal): .*(?:permission denied|read-only file system|operation not permitted|insufficient permission)`)},
}

func anyOf(words string) *regexp.Regexp { return regexp.MustCompile("(?im)" + words) }

var (
	// overSSH is git's word for a host it lost over SSH, whatever went wrong.
	overSSH = regexp.MustCompile(`(?im)^fatal: could not read from remote repository`)
	// silent are git's own lines when the host closed without a word.
	silent = regexp.MustCompile(`(?im)^(?:cloning into .*|fatal: could not read from remote repository\.|` +
		`please make sure you have the correct access rights|and the repository exists\.|warning: permanently added .*)$`)
)

// explain is why git failed to download u, from what it said.
func explain(ctx context.Context, u URL, out string, err error) *Failure {
	f := &Failure{Kind: Other, SSH: u.SSH || overSSH.MatchString(out), Output: out}
	switch {
	case ctx.Err() != nil:
		f.Kind = Cancelled
	case errors.Is(err, exec.ErrNotFound):
		f.Kind = NoGit
	default:
		said := strings.TrimSpace(silent.ReplaceAllString(out, ""))
		if said == "" && overSSH.MatchString(out) {
			f.Kind = NoAccess
		}
		for _, s := range signs {
			if s.said.MatchString(said) {
				f.Kind = s.kind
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
		f.Message = "Git couldn't reach " + host + ", or lost the connection. Check your connection, and your VPN or proxy if " + host + " needs one."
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
		f.Message = "Git couldn't start SSH, which it uses for " + host + ". Install SSH, or check core.sshCommand in your Git settings."
	case NoLFS:
		f.Message = "The repository keeps files in Git LFS, which isn't on this computer. Install it from git-lfs.com, then try again."
	case Cancelled:
		f.Message = "Download cancelled."
	default:
		f.Message = "Git couldn't download it."
	}
	return f
}
