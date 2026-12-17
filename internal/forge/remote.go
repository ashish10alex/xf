package forge

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"net"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
)

// PushRemote is the remote branch pushes to, as git push picks it:
// branch.<name>.pushRemote, remote.pushDefault, branch.<name>.remote, else
// origin.
func PushRemote(ctx context.Context, dir, branch string) string {
	for _, key := range []string{"branch." + branch + ".pushRemote", "remote.pushDefault", "branch." + branch + ".remote"} {
		if v := gitConfig(ctx, dir, key); v != "" && v != "." {
			return v
		}
	}
	return "origin"
}

func gitConfig(ctx context.Context, dir, key string) string {
	out, err := cmdrun.Git(ctx, dir, "config", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// RemoteURL is the URL remote pushes to.
func RemoteURL(ctx context.Context, dir, remote string) (string, error) {
	out, err := cmdrun.Git(ctx, dir, "remote", "get-url", "--push", remote).Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("no remote " + remote)
	}
	return strings.TrimSpace(string(out)), nil
}

// Remotes are the names of the remotes configured in dir.
func Remotes(ctx context.Context, dir string) []string {
	out, err := cmdrun.Git(ctx, dir, "remote").Output()
	if err != nil {
		return nil
	}
	var names []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// RemoteHosts are the hosts dir's remotes push to, each once, as the store
// names the ones xf knows; an SSH alias is the host it stands for.
func RemoteHosts(ctx context.Context, s *Store, dir string) []string {
	out, err := cmdrun.Git(ctx, dir, "remote", "-v").Output()
	if err != nil {
		return nil
	}
	var hosts []string
	for line := range strings.SplitSeq(string(out), "\n") {
		// origin<tab>git@host:path (push)
		_, u, _ := strings.Cut(strings.TrimSpace(line), "\t")
		u, ok := strings.CutSuffix(u, " (push)")
		if !ok {
			continue
		}
		r, ok := ParseRemote(u)
		if !ok {
			continue
		}
		host := RemoteHost(ctx, r)
		if a, ok := Match(ctx, s, r); ok {
			host = a.Name
		}
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// RemoteHost is r's host, the real one for an SSH alias; not its IP
// address, which its web pages seldom answer at.
func RemoteHost(ctx context.Context, r Remote) string {
	if r.SSH {
		if h := SSHHost(ctx, r.Host); net.ParseIP(h) == nil {
			return h
		}
	}
	return r.Host
}

// Remote is a remote's URL in parts: its host, the project's path on it,
// and whether it goes over SSH, where the host may be an alias of
// ~/.ssh/config.
type Remote struct {
	Host, Path string
	SSH        bool
}

// ParseRemote reads a remote's URL: git@host:group/project.git,
// ssh://git@host:22/group/project.git or https://host/group/project.git.
// An https URL keeps its port, which its API is on too; an SSH one drops
// it.
func ParseRemote(raw string) (Remote, bool) {
	raw = strings.TrimSpace(raw)
	var r Remote
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return Remote{}, false
		}
		switch u.Scheme {
		case "ssh", "git+ssh", "ssh+git":
			r.SSH, r.Host = true, u.Hostname()
		case "https", "http":
			r.Host = u.Host
		default:
			return Remote{}, false
		}
		r.Path = u.Path
	} else {
		// scp-like: [user@]host:path
		host, path, ok := strings.Cut(raw, ":")
		if !ok || strings.Contains(host, "/") {
			return Remote{}, false
		}
		if _, h, ok := strings.Cut(host, "@"); ok {
			host = h
		}
		r.SSH, r.Host, r.Path = true, host, path
	}
	r.Host = strings.ToLower(r.Host)
	r.Path = strings.TrimSuffix(strings.Trim(r.Path, "/"), ".git")
	r.Path = strings.Trim(r.Path, "/")
	if r.Host == "" || r.Path == "" {
		return Remote{}, false
	}
	return r, true
}

// sshFronts are the hosts that take SSH on port 443 for another.
var sshFronts = map[string]string{"ssh.github.com": "github.com", "altssh.gitlab.com": "gitlab.com"}

// sshHosts are the real hosts of the SSH aliases asked about so far.
var sshHosts sync.Map

// SSHHost is the host an SSH alias stands for, as `ssh -G` resolves it
// from ~/.ssh/config; the alias itself when ssh says nothing else or
// isn't there.
func SSHHost(ctx context.Context, alias string) string {
	if strings.HasPrefix(alias, "-") {
		return alias // an option to ssh, not a host
	}
	if v, ok := sshHosts.Load(alias); ok {
		return v.(string)
	}
	host := alias
	if out, err := exec.CommandContext(ctx, "ssh", "-G", alias).Output(); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			if k, v, ok := strings.Cut(sc.Text(), " "); ok && k == "hostname" && v != "" {
				host = strings.ToLower(strings.TrimSpace(v))
				break
			}
		}
		sshHosts.Store(alias, cmp.Or(sshFronts[host], host))
	}
	return cmp.Or(sshFronts[host], host)
}

// Match is the host xf knows that a remote is on, trying an SSH alias's
// real host first, then the alias as an entry may name it.
func Match(ctx context.Context, s *Store, r Remote) (Access, bool) {
	if r.SSH {
		if h := SSHHost(ctx, r.Host); h != r.Host {
			if a, ok := s.Lookup(h); ok {
				return a, true
			}
		}
	}
	return s.Lookup(r.Host)
}
