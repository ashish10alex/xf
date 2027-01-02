// Package gitclone downloads a Git repository whose address came from
// somewhere else: a Dataform repository's settings in Google Cloud. It says
// which addresses git may be given, where a download may go, runs git clone
// with no prompt nobody would see, and words what went wrong (ADR 0058).
package gitclone

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// URL is a repository's address, checked: https, or SSH as ssh:// or
// user@host:path. It holds no password or token.
type URL struct {
	// Host is lower-case, and has its port when the address gives one.
	Host string
	// Path is the repository's on the host, with no slash before it.
	Path string
	// User is the SSH user, "" for https.
	User string
	SSH  bool
	// scp is an SSH address written user@host:path, whose path is from the
	// user's home unless abs says it began with a slash.
	scp, abs bool
}

// ErrURL is an address xf doesn't give git. It never has the address, which
// may hold a password.
var ErrURL = errors.New("its Git address is neither an https:// nor an SSH one")

var (
	hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	portRE = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
	userRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	// pathRE has nothing a shell reads, as the sign-in help's commands hold
	// the path, and no colon or backslash.
	pathRE = regexp.MustCompile(`^([A-Za-z0-9._~/+@=,-]|%[0-9A-Fa-f]{2})+$`)
)

// ParseURL checks raw, an address nobody here typed, and takes it apart. A
// user name or password in an https address is dropped, as is the password in
// an SSH one. Everything else is refused: git's ext:: runs a command, and
// file:// and a plain path read this computer.
func ParseURL(raw string) (URL, error) {
	raw = strings.TrimSpace(raw)
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return parseSCP(raw)
	}
	var u URL
	switch strings.ToLower(scheme) {
	case "https":
	case "ssh":
		u.SSH = true
	default:
		return URL{}, ErrURL
	}
	authority, path, ok := strings.Cut(rest, "/")
	if !ok {
		return URL{}, ErrURL
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		if u.SSH {
			u.User, _, _ = strings.Cut(authority[:i], ":")
		}
		authority = authority[i+1:]
	}
	if u.SSH && u.User == "" {
		u.User = "git"
	}
	u.Host, u.Path = strings.ToLower(authority), path
	return u.check()
}

// parseSCP reads user@host:path. The user is needed: git takes C:/x for a
// folder, and name::x for a program to run.
func parseSCP(raw string) (URL, error) {
	who, path, ok := strings.Cut(raw, ":")
	user, host, at := strings.Cut(who, "@")
	if !ok || !at || user == "" {
		return URL{}, ErrURL
	}
	u := URL{Host: strings.ToLower(host), User: user, SSH: true, scp: true}
	u.Path, u.abs = strings.CutPrefix(path, "/")
	if !hostRE.MatchString(u.Host) { // no port in this form
		return URL{}, ErrURL
	}
	return u.check()
}

func (u URL) check() (URL, error) {
	host, port, hasPort := strings.Cut(u.Host, ":")
	u.Path = strings.TrimSuffix(u.Path, "/")
	number, _ := strconv.Atoi(port)
	switch {
	case !hostRE.MatchString(host), strings.Contains(host, ".."):
	case hasPort && (!portRE.MatchString(port) || number > 65535):
	case u.SSH && !userRE.MatchString(u.User):
	case !pathRE.MatchString(u.Path), strings.HasPrefix(u.Path, "-"), strings.HasPrefix(u.Path, "/"):
	case u.Name() == "":
	default:
		for part := range strings.SplitSeq(u.Path, "/") {
			if p, err := url.PathUnescape(part); err != nil || p == "" || p == ".." || p == "." || strings.ContainsFunc(p, isControl) {
				return URL{}, ErrURL
			}
		}
		return u, nil
	}
	return URL{}, ErrURL
}

func isControl(r rune) bool { return r < ' ' || r == 0x7f }

// String is the address as git takes it.
func (u URL) String() string {
	switch {
	case u.scp && u.abs:
		return u.User + "@" + u.Host + ":/" + u.Path
	case u.scp:
		return u.User + "@" + u.Host + ":" + u.Path
	case u.SSH:
		return "ssh://" + u.User + "@" + u.Host + "/" + u.Path
	}
	return "https://" + u.Host + "/" + u.Path
}

// Short is the address as it is shown: github.com/acme/orders.
func (u URL) Short() string { return u.Host + "/" + strings.TrimSuffix(u.Path, ".git") }

// Name is the repository's name, the last part of its path: "" for none.
func (u URL) Name() string {
	last := u.Path[strings.LastIndex(u.Path, "/")+1:]
	if p, err := url.PathUnescape(last); err == nil {
		last = p
	}
	return strings.TrimSuffix(last, ".git")
}

// HostName is the host without its port.
func (u URL) HostName() string {
	host, _, _ := strings.Cut(u.Host, ":")
	return host
}

// Protocol is what the address goes over, as it is shown.
func (u URL) Protocol() string {
	if u.SSH {
		return "SSH"
	}
	return "HTTPS"
}

// Other is the address over the other protocol, where GitHub and GitLab have
// both at the same path: false for an address with a port, as the other
// protocol's is another.
func (u URL) Other() (URL, bool) {
	if u.Host != u.HostName() || u.abs {
		return URL{}, false
	}
	if u.SSH {
		return URL{Host: u.Host, Path: u.Path}, true
	}
	return URL{Host: u.Host, Path: u.Path, User: "git", SSH: true, scp: true}, true
}
