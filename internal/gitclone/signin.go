package gitclone

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/forge"
)

// Step is one thing to do before a host lets Git in.
type Step struct {
	Text string `json:"text"`
	// Command does it in a terminal, where it may ask for more.
	Command string `json:"command,omitempty"`
	// Link is a page to do it on, which LinkText names.
	Link     string `json:"link,omitempty"`
	LinkText string `json:"linkText,omitempty"`
	// Copy is a text to paste there: this computer's public SSH key.
	Copy string `json:"copy,omitempty"`
}

// Computer is what the steps depend on here.
type Computer struct {
	GOOS     string
	LookPath func(string) (string, error)
	// Key is the computer's public SSH key, "" for none, and KeyFile the
	// private one's path.
	Key, KeyFile string
	// Keeps says Git keeps what is typed at its prompt (a credential helper).
	Keeps bool
}

// publicKeys are the keys ssh offers by itself, the ones to suggest first.
var publicKeys = []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub", "id_ed25519_sk.pub", "id_ecdsa_sk.pub"}

// ReadComputer fills in what of c is read from the disk, for u.
func (c Computer) ReadComputer(ctx context.Context, home string, u URL) Computer {
	for _, name := range publicKeys {
		path := filepath.Join(home, ".ssh", name)
		b, err := os.ReadFile(path)
		key := strings.TrimSpace(string(b))
		if home != "" && err == nil && key != "" && len(key) < 8<<10 && !strings.ContainsFunc(key, isControl) {
			c.Key, c.KeyFile = key, strings.TrimSuffix(path, ".pub")
			break
		}
	}
	if !u.SSH {
		out, err := cmdrun.Command(ctx, "git", "config", "--get-urlmatch", "credential.helper", u.String()).Output()
		c.Keeps = err == nil && strings.TrimSpace(string(out)) != ""
	}
	return c
}

// Steps are what to do about f, a download of u that failed, where kind is
// what its host runs, "" when xf can't tell: none when signing in is no help.
func (c Computer) Steps(f *Failure, u URL, kind forge.Kind) []Step {
	over := u
	if f.SSH && !u.SSH { // the user's Git settings changed the protocol
		over.SSH, over.User = true, "git"
	}
	switch {
	case f.Kind == HostKey:
		return []Step{trustStep(over, kind)}
	case f.Kind != SignIn && f.Kind != NoAccess:
		return nil
	case f.SSH:
		return c.sshSteps(over, kind)
	}
	return c.httpsSteps(u, kind)
}

func (c Computer) httpsSteps(u URL, kind forge.Kind) []Step {
	host := u.HostName()
	test := Step{Text: "Sign in where Git asks, in the terminal. Git keeps it for the download.", Command: "git ls-remote " + u.String()}
	if !c.Keeps {
		test.Text = "Git on this computer has nowhere to keep a password, so set up a credential helper first. Then sign in where Git asks, in the terminal."
		test.Link, test.LinkText = "https://git-scm.com/doc/credential-helpers", "Git's credential helpers"
	}
	switch kind {
	case forge.GitHub:
		login := "gh auth login --hostname " + host + " --git-protocol https --web"
		if _, err := c.LookPath("gh"); err == nil {
			return []Step{{Text: "Sign in to " + host + " with GitHub's own tool, gh. It opens your browser, and sets Git up too.", Command: login}}
		}
		if _, err := c.LookPath("brew"); err == nil {
			return []Step{{Text: "Install GitHub's own tool, gh, and sign in to " + host + " with it. It opens your browser, and sets Git up too.", Command: "brew install gh && " + login}}
		}
		return []Step{{Text: "Install GitHub's own tool, gh, then run this. It opens your browser, and sets Git up too.", Command: login,
			Link: "https://cli.github.com", LinkText: "Get gh"}}
	case forge.GitLab:
		return []Step{
			{Text: "Make a token on " + host + " that can read repositories, and write them if you will push. Copy it.",
				Link: "https://" + u.Host + "/-/user_settings/personal_access_tokens?name=git&scopes=read_repository,write_repository", LinkText: "Make a token"},
			{Text: strings.Replace(test.Text, "Git asks", "Git asks: your "+host+" user name, and the token as the password", 1),
				Command: test.Command, Link: test.Link, LinkText: test.LinkText},
		}
	}
	return []Step{test}
}

func (c Computer) sshSteps(u URL, kind forge.Kind) []Step {
	host := webHost(u)
	var steps []Step
	if c.Key == "" {
		steps = append(steps, Step{Text: "Make an SSH key for this computer. Press enter to accept the file it suggests.", Command: "ssh-keygen -t ed25519"})
	}
	add := Step{Text: "Add this computer's public key to your " + host + " account.", Copy: c.Key}
	if c.Key == "" {
		add.Text = "Try the download again, and xf shows the key to add to your " + host + " account."
	}
	if page := keyPage(kind, host); page != "" && c.Key != "" {
		add.Link, add.LinkText = page, "Your SSH keys on "+host
	}
	steps = append(steps, add)
	if c.Key != "" {
		steps = append(steps, Step{Text: "If your key has a passphrase, unlock it for this session.", Command: "ssh-add"})
	}
	return steps
}

// trustStep has ssh show the host's key, which the user says yes to.
func trustStep(u URL, kind forge.Kind) Step {
	host, port, hasPort := strings.Cut(u.Host, ":")
	s := Step{Text: "Connect once in the terminal. Compare the fingerprint it shows with the ones " + host + " publishes, then answer yes.",
		Command: "ssh -T " + cmp.Or(u.User, "git") + "@" + host}
	if hasPort {
		s.Command = "ssh -T -p " + port + " " + cmp.Or(u.User, "git") + "@" + host
	}
	switch {
	case webHost(u) == "github.com":
		s.Link = "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints"
	case webHost(u) == "gitlab.com":
		s.Link = "https://docs.gitlab.com/user/gitlab_com/#ssh-host-keys-fingerprints"
	case kind == forge.GitLab:
		s.Link = "https://" + webHost(u) + "/help/instance_configuration#ssh-host-keys-fingerprints"
	default:
		s.Text = "Connect once in the terminal. Ask whoever runs " + host + " for its key's fingerprint, and answer yes when it is the one shown."
		return s
	}
	s.LinkText = host + "'s fingerprints"
	return s
}

// webHost is the host of u's web pages.
func webHost(u URL) string {
	switch h := u.HostName(); h {
	case "ssh.github.com":
		return "github.com"
	case "altssh.gitlab.com":
		return "gitlab.com"
	default:
		return h
	}
}

// keyPage is the host's page for adding an SSH key, "" when xf can't tell.
func keyPage(kind forge.Kind, host string) string {
	switch kind {
	case forge.GitHub:
		return "https://" + host + "/settings/ssh/new"
	case forge.GitLab:
		return "https://" + host + "/-/user_settings/ssh_keys"
	}
	return ""
}

// HostKind guesses what u's host runs from its name: "" when that doesn't say.
func HostKind(u URL) forge.Kind {
	for label := range strings.SplitSeq(webHost(u), ".") {
		switch {
		case strings.HasPrefix(label, "github"):
			return forge.GitHub
		case strings.HasPrefix(label, "gitlab"):
			return forge.GitLab
		}
	}
	return ""
}
