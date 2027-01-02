package gitclone

import (
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	for _, c := range []struct{ raw, git, short, name string }{
		{"https://github.com/acme/orders.git", "https://github.com/acme/orders.git", "github.com/acme/orders", "orders"},
		{" https://GitLab.Example.com:8443/data/team/marts/ ", "https://gitlab.example.com:8443/data/team/marts", "gitlab.example.com:8443/data/team/marts", "marts"},
		{"git@github.com:acme/orders.git", "git@github.com:acme/orders.git", "github.com/acme/orders", "orders"},
		{"git@host.example:/srv/git/orders.git", "git@host.example:/srv/git/orders.git", "host.example/srv/git/orders", "orders"},
		{"ssh://git@gitlab.example.com:2222/data/marts.git", "ssh://git@gitlab.example.com:2222/data/marts.git", "gitlab.example.com:2222/data/marts", "marts"},
		{"ssh://gitlab.example.com/data/marts", "ssh://git@gitlab.example.com/data/marts", "gitlab.example.com/data/marts", "marts"},
		{"https://dev.azure.com/acme/Data%20Team/_git/orders", "https://dev.azure.com/acme/Data%20Team/_git/orders", "dev.azure.com/acme/Data%20Team/_git/orders", "orders"},
		{"git@ssh.dev.azure.com:v3/acme/Data%20Team/orders", "git@ssh.dev.azure.com:v3/acme/Data%20Team/orders", "ssh.dev.azure.com/v3/acme/Data%20Team/orders", "orders"},
		// What signs in is dropped.
		{"https://oauth2:s3cret@github.com/acme/orders", "https://github.com/acme/orders", "github.com/acme/orders", "orders"},
		{"https://s3cret@github.com/acme/orders", "https://github.com/acme/orders", "github.com/acme/orders", "orders"},
		{"https://a@b:s3cret@github.com/acme/orders", "https://github.com/acme/orders", "github.com/acme/orders", "orders"},
		{"ssh://git:s3cret@github.com/acme/orders", "ssh://git@github.com/acme/orders", "github.com/acme/orders", "orders"},
	} {
		u, err := ParseURL(c.raw)
		if err != nil || u.String() != c.git || u.Short() != c.short || u.Name() != c.name {
			t.Errorf("ParseURL(%q) = %q, %q, %q, %v", c.raw, u, u.Short(), u.Name(), err)
		}
	}
}

func TestParseURLRefuses(t *testing.T) {
	for _, raw := range []string{
		"", "orders", "github.com/acme/orders", "https://", "https://github.com", "https://github.com/", "https:///acme/orders",
		// Programs, this computer, and protocols with no encryption.
		"ext::sh -c touch% x", "ext::https://github.com/a/b", "fd::17", "a@b::c", "file:///etc", "file://host/x", "FILE:///etc",
		"/etc/repo", "../repo", "./repo", "~/repo", `C:\repo`, "C:/repo", `\\server\share`, "c:repo",
		"https://h:0/a", "https://h:65536/a", "ssh://git@h:99999/a", "https://h:/a", "https://h/a//b", "git@h:a//b", "https://h/a//", "http://github.com/acme/orders", "git://github.com/acme/orders", "git+ssh://git@github.com/a/b", "ftp://h/a", "HTTPS2://h/a",
		// Options for git or ssh.
		"-uhttps://github.com/a/b", "--upload-pack=touch x", "-oProxyCommand=x@h:p", "git@-oProxyCommand=x:p", "ssh://-oProxyCommand=x/p",
		"ssh://-oX@h/p", "git@h:-p", "ssh://git@h/-p", "https://-h/p", "https://h/-p",
		// Characters with a meaning to a shell, a path or a page.
		"https://h/a b", "https://h/a;b", "https://h/$(x)", "https://h/`x`", "https://h/a\nb", "https://h/a\x00b", "https://h/a?b=c", "https://h/a#b",
		"https://h/a|b", "https://h/a'b", `https://h/a"b`, `https://h/a\b`, "https://h/a&b", "https://h/<b>", "https://h/a%0ab", "https://h/a%zz", "https://h/a%",
		"https://h/../b", "https://h/a/..", "https://h/%2e%2e", "https://h/a/./b", "https://h//a", "https://h/.git",
		"https://h:x/a", "https://h:/a", "https://h:123456/a", "https://h_x/a", "https://h../a", "https://[::1]/a", "https://héllo.com/a",
		"git@h:22:/a", "ssh://git@h", "@h:p", "git@:p", "git@h:", "ssh://g it@h/p",
	} {
		if u, err := ParseURL(raw); err == nil {
			t.Errorf("ParseURL(%q) = %q, want it refused", raw, u)
		}
	}
	// A refusal never repeats what may be a password.
	if _, err := ParseURL("http://u:s3cret@h/a"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("refusal = %v", err)
	}
}

func TestOtherProtocol(t *testing.T) {
	for raw, want := range map[string]string{
		"https://github.com/acme/orders.git":        "git@github.com:acme/orders.git",
		"git@github.com:acme/orders.git":            "https://github.com/acme/orders.git",
		"ssh://git@gitlab.example.com/a/b.git":      "https://gitlab.example.com/a/b.git",
		"https://gitlab.example.com:8443/a/b.git":   "",
		"ssh://git@gitlab.example.com:2222/a/b.git": "",
		"git@h.example:/srv/a.git":                  "",
	} {
		u, err := ParseURL(raw)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if o, ok := u.Other(); ok {
			got = o.String()
			if again, err := ParseURL(got); err != nil || again != o {
				t.Errorf("%q isn't an address xf takes: %v", got, err)
			}
		}
		if got != want {
			t.Errorf("Other(%q) = %q, want %q", raw, got, want)
		}
	}
}
