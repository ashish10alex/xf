package gitclone

import (
	"context"
	"errors"
	"testing"
)

// What git, ssh, curl and the hosts print, each as they print it. ssh's are
// followed by the lines git adds to any of them.
func TestExplain(t *testing.T) {
	const lost = "\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists."
	const shell = "ssh2 -i key -oBatchMode=yes -oConnectTimeout=30: "
	for _, c := range []struct {
		ssh  bool
		out  string
		want Kind
	}{
		// No such repository, or not for this account.
		{false, "remote: Repository not found.\nfatal: repository 'https://github.com/a/b/' not found", NoAccess},
		{false, "fatal: repository 'https://git.example/a/b/' not found", NoAccess},
		{false, "remote: The project you were looking for could not be found or you don't have permission to view it.\nfatal: repository 'https://gitlab.com/a/b.git/' not found", NoAccess},
		{false, "remote: TF401019: The Git repository with name or identifier b does not exist or you do not have permissions for the operation you are attempting.\nfatal: repository 'https://dev.azure.com/a/b/_git/b/' not found", NoAccess},
		{false, "remote: Write access to repository not granted.\nfatal: unable to access 'https://github.com/a/b/': The requested URL returned error: 403", NoAccess},
		{true, "ERROR: Repository not found." + lost, NoAccess},
		{true, "remote: \nremote: ========\nremote: \nremote: ERROR: The project you were looking for could not be found or you don't have permission to view it.\nremote: \nremote: ========\nremote: " + lost, NoAccess},
		{true, "ERROR: The 'acme' organization has enabled or enforced SAML SSO. To access this repository, you must use the HTTPS remote with a personal access token or SSH with an SSH key and passphrase that has been authorized for this organization." + lost, NoAccess},
		{true, "remote: \nremote: ERROR: You are not allowed to download code from this project.\nremote: " + lost, NoAccess},
		{true, "Unauthorized" + lost, NoAccess},
		{true, "remote: Unauthorized" + lost, NoAccess},
		{false, "remote: You are not permitted to access this repository.\nfatal: the remote end hung up unexpectedly", NoAccess},
		{true, "remote: TF401027: You need the Git 'GenericRead' permission to perform this action. Details: identity 'x', scope 'repository'." + lost, NoAccess},
		{true, "fatal: '/srv/b.git' does not appear to be a git repository" + lost, NoAccess},
		// A host that hangs up without a word may have meant that too.
		{true, "Cloning into '/x/disk full'..." + lost, NoAccess},

		{false, "fatal: could not read Username for 'https://github.com': terminal prompts disabled", SignIn},
		{false, "remote: HTTP Basic: Access denied. If a password was provided for Git authentication, the password was incorrect.\nfatal: Authentication failed for 'https://gitlab.com/a/b.git/'", SignIn},
		{false, "git-credential-x get: git-credential-x: command not found\nfatal: could not read Username for 'https://git.example': terminal prompts disabled", SignIn},
		{false, "remote: Unauthorized\nfatal: Authentication failed for 'https://git.example/a/b/'", SignIn},
		{false, "fatal: unable to access 'https://git.example/a/b/': The requested URL returned error: 401 Unauthorized", SignIn},
		{true, "git@github.com: Permission denied (publickey)." + lost, SignIn},
		{true, "Load key \"/home/x/.ssh/id_rsa\": Permission denied\ngit@github.com: Permission denied (publickey)." + lost, SignIn},
		{true, "Received disconnect from 192.0.2.1 port 22:2: Too many authentication failures\nDisconnected from 192.0.2.1 port 22" + lost, SignIn},

		{true, "No ED25519 host key is known for git.example and you have requested strict checking.\nHost key verification failed." + lost, HostKey},

		// A host that wasn't reached says nothing of a sign-in.
		{true, "Connection timed out during banner exchange\nConnection to 192.0.2.1 port 22 timed out" + lost, Offline},
		{true, "ssh: connect to host git.example port 22: Operation timed out" + lost, Offline},
		{true, "ssh: Could not resolve hostname git.example: Name or service not known" + lost, Offline},
		{true, "ssh: Could not resolve hostname git.example: No such host is known. " + lost, Offline},
		{true, "ssh: Could not resolve hostname git.example: Temporary failure in name resolution" + lost, Offline},
		{true, "kex_exchange_identification: Connection closed by remote host\nConnection closed by 192.0.2.1 port 22" + lost, Offline},
		{false, "fatal: unable to access 'https://git.example/a/': Could not resolve host: git.example; Host not found", Offline},
		{false, "fatal: unable to access 'https://git.example/a/': Could not resolve proxy: proxy.example", Offline},
		{false, "fatal: unable to access 'https://git.example/a/': CONNECT tunnel failed, response 403", Offline},
		{false, "fatal: unable to access 'https://git.example/a/': Received HTTP code 407 from proxy after CONNECT", Offline},
		{false, "fatal: unable to access 'https://git.example/a/': Failed to connect to 192.0.2.1 port 9 after 0 ms: Couldn't connect to server", Offline},
		{false, "error: RPC failed; curl 18 transfer closed with outstanding read data remaining\nfetch-pack: unexpected disconnect while reading sideband packet\nfatal: early EOF", Offline},

		// ssh, or the command set in its place, didn't start: bash, dash.
		{true, shell + "ssh2: command not found" + lost, NoSSH},
		{true, shell + "line 1: ssh2: command not found" + lost, NoSSH},
		{true, shell + "1: ssh2: not found" + lost, NoSSH},
		{true, shell + "/opt/ssh2: No such file or directory" + lost, NoSSH},
		{true, shell + "/opt/ssh2: Permission denied" + lost, NoSSH},
		{true, "command-line: line 0: Bad configuration option: nope" + lost, Other},
		{true, "bash: git-upload-pack: command not found" + lost, Other},

		{false, "git-lfs filter-process: git-lfs: command not found\nfatal: the remote end hung up unexpectedly", NoLFS},
		{false, "git-lfs smudge -- 'a.bin': git-lfs: command not found\nerror: external filter 'git-lfs smudge -- %f' failed 127\nfatal: a.bin: smudge filter lfs failed", NoLFS},

		{false, "fatal: unable to access 'https://git.example/a/': SSL certificate problem: self signed certificate in certificate chain", Certificate},
		{false, "fatal: unable to access 'https://git.example/a/': schannel: SEC_E_UNTRUSTED_ROOT (0x80090325)", Certificate},
		{false, "fatal: write error: No space left on device\nfatal: early EOF", NoSpace},
		{false, "error: unable to create file a: Permission denied", Permission},
		{false, "error: invalid path 'aux.sql'", FileName},
		{false, "error: unable to create file a/b: Filename too long", FileName},
		{false, "remote: Unauthorized use of this host is logged.\nfatal: bad object", Other},
		{false, "git: 'remote-https' is not a git command. See 'git --help'.", Other},
	} {
		raw := "https://git.example/a/b"
		if c.ssh {
			raw = "git@git.example:a/b"
		}
		if f := explain(context.Background(), mustURL(t, raw), c.out, errors.New("exit status 128")); f.Kind != c.want || f.SSH != c.ssh {
			t.Errorf("%q: %s, ssh %v, want %s", c.out, f.Kind, f.SSH, c.want)
		}
	}
	// The user's Git settings can send an https address over SSH.
	if f := explain(context.Background(), mustURL(t, "https://git.example/a/b"), "ERROR: Repository not found."+lost, errors.New("exit status 128")); !f.SSH {
		t.Errorf("over SSH: %+v", f)
	}
}
