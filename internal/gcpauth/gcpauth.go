// Package gcpauth says which Google accounts are in use, for debugging:
// the Application Default Credentials xf's own Google calls sign in with,
// and the gcloud CLI's active account, which can be another one.
package gcpauth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/toolpath"
)

// LoginCommand signs xf's credentials in again, and CLILoginCommand the
// gcloud CLI's; the hints say to run them.
const (
	LoginCommand     = "gcloud auth application-default login"
	CLILoginCommand  = "gcloud auth login"
	LoginHint        = "run `" + LoginCommand + "`"
	CLILoginHint     = "run `" + CLILoginCommand + "`"
	GcloudInstallURL = "https://cloud.google.com/sdk/docs/install"
	gcloudNotFound   = "gcloud not found on PATH"
)

// The steps of setting a computer up that sign in to Google, by the names xf
// web asks for them with (check.Steps). StepCLILogin signs the gcloud CLI
// in, which xf doesn't need, so it is an Alert's alone.
const (
	StepGcloud   = "gcloud"
	StepSignIn   = "signin"
	StepCLILogin = "gcloud-login"
)

// LoginCommandFor is LoginCommand, for a computer with no browser to open
// (headless) with the flag that has gcloud print the sign-in link and ask
// for the code it gives.
func LoginCommandFor(headless bool) string {
	return loginFor(LoginCommand, headless)
}

// CLILoginCommandFor is CLILoginCommand, as LoginCommandFor is LoginCommand.
func CLILoginCommandFor(headless bool) string {
	return loginFor(CLILoginCommand, headless)
}

func loginFor(login string, headless bool) string {
	if headless {
		return login + " --no-launch-browser"
	}
	return login
}

// Headless says a browser that gcloud opened wouldn't be seen: xf runs over
// SSH, or on a Linux with no display.
func Headless(goos string, getenv func(string) string) bool {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return true
	}
	return goos == "linux" && getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == ""
}

// GcloudInstallCommand returns a command to install the Google Cloud CLI on
// platforms with a single standard one available, or "" elsewhere (use GcloudInstallURL).
func GcloudInstallCommand() string { return GcloudInstallCommandFor(runtime.GOOS, toolpath.LookPath) }

// GcloudInstallCommandFor is GcloudInstallCommand on a computer running goos,
// whose programs lookPath finds.
func GcloudInstallCommandFor(goos string, lookPath func(string) (string, error)) string {
	if goos == "darwin" && lookPath != nil {
		if _, err := lookPath("brew"); err == nil {
			return "brew install --cask gcloud-cli"
		}
	}
	return ""
}

// GcloudInstallHint describes how to install the Google Cloud CLI.
func GcloudInstallHint() string { return gcloudInstallHint(runtime.GOOS, toolpath.LookPath) }

func gcloudInstallHint(goos string, lookPath func(string) (string, error)) string {
	if cmd := GcloudInstallCommandFor(goos, lookPath); cmd != "" {
		return "install the Google Cloud CLI (`" + cmd + "`, or " + GcloudInstallURL + ")"
	}
	return "install the Google Cloud CLI (" + GcloudInstallURL + ")"
}

// InCI reports whether xf is running in a CI environment (GitHub Actions,
// GitLab CI, or generic CI=true), where interactive `gcloud` login is not
// applicable.
func InCI(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	return getenv("CI") == "true" || getenv("GITHUB_ACTIONS") == "true" || getenv("GITLAB_CI") == "true"
}

// GcloudFound reports whether the gcloud binary is available on PATH.
func GcloudFound() bool {
	_, err := toolpath.LookPath("gcloud")
	return err == nil
}

// AuthHintForEnv returns the sign-in guidance for missing or expired ADC,
// accounting for CI environments and whether gcloud is installed locally.
func AuthHintForEnv(inCI, gcloudInstalled bool) string {
	if inCI {
		return "export " + EnvFile + " (service account key or workload identity federation config)"
	}
	if gcloudInstalled {
		return LoginHint
	}
	return GcloudInstallHint() + ", then " + LoginHint
}

// AuthHintFor returns the local sign-in guidance for missing or expired ADC:
// LoginHint when gcloud is installed, or an install-first instruction when not.
func AuthHintFor(gcloudInstalled bool) string {
	return AuthHintForEnv(false, gcloudInstalled)
}

// AuthHint returns sign-in guidance for the current environment (CI vs local,
// and whether gcloud is on PATH). While $GOOGLE_APPLICATION_CREDENTIALS names
// a file of the user's own, a gcloud login writes one that nothing reads.
func AuthHint() string {
	inCI := InCI(os.Getenv)
	if !inCI && envNamesOwnFile() {
		return "check $" + EnvFile
	}
	return AuthHintForEnv(inCI, GcloudFound())
}

// reauthText is the value that says an account must sign in again.
const reauthText = "(reauthentication required)"

// MetadataServer is the Type of credentials that come from no file but
// from the machine, as in Cloud Shell or on a VM. The other types are the
// ones Google's credential files name, e.g. authorized_user.
const MetadataServer = "metadata_server"

// EnvFile is the variable that names a credential file to use in place of
// the gcloud CLI's.
const EnvFile = "GOOGLE_APPLICATION_CREDENTIALS"

const (
	scope        = "https://www.googleapis.com/auth/cloud-platform"
	tokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"
)

// ADC is the Application Default Credentials: what xf's BigQuery, lineage
// and Dataform API calls sign in with.
type ADC struct {
	// Account is the email they sign in as, "" when Google doesn't say.
	Account string `json:"account"`
	// Type is the credential file's type, or MetadataServer.
	Type string `json:"type"`
	// Source is the credential file and SourceFrom what chose it:
	// "$GOOGLE_APPLICATION_CREDENTIALS" or "gcloud's default file".
	Source     string `json:"source"`
	SourceFrom string `json:"sourceFrom"`
	// QuotaProject is the project xf's calls are counted against.
	QuotaProject string `json:"quotaProject"`
	// Error is why there are no credentials, or why they don't work, and
	// Reauth whether that is because they must sign in again.
	Error  string `json:"error,omitempty"`
	Reauth bool   `json:"reauth,omitempty"`
}

// CLI is the gcloud CLI's active account and project.
type CLI struct {
	Account string `json:"account"`
	Project string `json:"project"`
	// Error is why gcloud didn't say.
	Error string `json:"error,omitempty"`
	// NotFound is true when the gcloud binary was not found on PATH.
	NotFound bool `json:"notFound,omitempty"`
	// SignInError is why the account didn't get a token, and Reauth
	// whether that is because it must sign in again. bq and gcloud's own
	// commands use this account; xf's calls use the ADC.
	SignInError string `json:"signInError,omitempty"`
	Reauth      bool   `json:"reauth,omitempty"`
}

// IsNotFound reports whether the gcloud CLI could not be found on PATH.
func (c CLI) IsNotFound() bool {
	return c.NotFound || c.Error == gcloudNotFound
}

// Lookup finds the accounts. The zero value asks Google and runs gcloud.
type Lookup struct {
	TokenInfoURL string       // "" for Google's
	GcloudBin    string       // the gcloud binary, "" for gcloud on PATH
	HTTP         *http.Client // nil for http.DefaultClient
	// Offline skips network calls (token refresh, tokeninfo, and
	// `gcloud auth print-access-token`), inspecting local config/files only.
	Offline bool
}

// ADC reads the Application Default Credentials and signs in with them,
// which says whether they still work, and as whom.
func (l Lookup) ADC(ctx context.Context) ADC {
	var a ADC
	creds, err := google.FindDefaultCredentials(ctx, scope)
	if err != nil {
		a.Error = "no Application Default Credentials"
		if os.Getenv(EnvFile) != "" {
			a.Error = fmt.Sprintf("$%s: %v", EnvFile, err)
			a.Source, a.SourceFrom = sourceFile()
		}
		return a
	}
	var file struct {
		Type             string `json:"type"`
		ClientEmail      string `json:"client_email"`
		QuotaProject     string `json:"quota_project_id"`
		ImpersonationURL string `json:"service_account_impersonation_url"`
	}
	_ = json.Unmarshal(creds.JSON, &file) // metadata-server credentials have no JSON
	a.Type, a.QuotaProject = file.Type, file.QuotaProject
	if len(creds.JSON) == 0 {
		a.Type = MetadataServer
	} else {
		a.Source, a.SourceFrom = sourceFile()
	}
	a.Account = cmp.Or(file.ClientEmail, impersonated(file.ImpersonationURL))
	if l.Offline {
		return a
	}

	tok, err := creds.TokenSource.Token()
	if err != nil {
		a.Error = tokenError(ctx, err)
		a.Reauth = IsReauth(a.Error)
		return a
	}
	if a.Account == "" {
		// Best effort: a login without the email scope has no email.
		a.Account, _ = l.email(ctx, tok.AccessToken)
	}
	return a
}

// sourceFile is the credential file the Google library reads, by its rules.
func sourceFile() (path, from string) {
	if f := os.Getenv(EnvFile); f != "" {
		return f, "$" + EnvFile
	}
	return gcloudFile(), "gcloud's default file"
}

// gcloudFile is the file a gcloud login writes.
func gcloudFile() string {
	const name = "application_default_credentials.json"
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("APPDATA"), "gcloud", name)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "gcloud", name)
}

// OwnFile is the credential file a gcloud login wouldn't mend, and where its
// path is from (see ADC.OwnFile); ok is false for any other. It only reads the
// file.
func OwnFile() (path, from string, ok bool) {
	path, from = sourceFile()
	var file struct {
		Type string `json:"type"`
	}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &file) // no type, as for a file that can't be read
	}
	return path, from, ADC{Type: file.Type, Source: path, SourceFrom: from}.OwnFile()
}

var impersonationRE = regexp.MustCompile(`/serviceAccounts/([^/:]+):`)

// impersonated is the service account an impersonation URL names.
func impersonated(u string) string {
	if m := impersonationRE.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

func tokenError(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "timed out signing in"
	}
	if re, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		switch {
		case re.ErrorDescription != "":
			return re.ErrorDescription
		case re.ErrorCode != "":
			return re.ErrorCode
		}
		return "token refresh failed"
	}
	return err.Error()
}

// email asks Google whose access token it is. The token goes in the
// request's body, not its URL, so that no log holds it.
func (l Lookup) email(ctx context.Context, token string) (string, error) {
	body := strings.NewReader(url.Values{"access_token": {token}}.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(l.TokenInfoURL, tokenInfoURL), body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := l.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var info struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return "", err
	}
	return info.Email, nil
}

// Gcloud asks the gcloud CLI for its active account and project, and then
// for a token, which says whether the account still signs in: gcloud
// config list is happy with an account that needs reauthentication.
func (l Lookup) Gcloud(ctx context.Context) CLI {
	bin := cmp.Or(l.GcloudBin, "gcloud")
	out, err := cmdrun.Command(ctx, bin, "config", "list", "--format=json").Output()
	if err != nil {
		return CLI{Error: gcloudError(ctx, err), NotFound: errors.Is(err, exec.ErrNotFound)}
	}
	var cfg struct {
		Core struct {
			Account string `json:"account"`
			Project string `json:"project"`
		} `json:"core"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		return CLI{Error: "gcloud config list printed no JSON"}
	}
	c := CLI{Account: cfg.Core.Account, Project: cfg.Core.Project}
	if c.Account == "" || l.Offline {
		return c
	}
	// The token goes nowhere (Output only keeps stderr for the error).
	// With no terminal to prompt on, gcloud says it needs
	// reauthentication rather than asking.
	if _, err := cmdrun.Command(ctx, bin, "auth", "print-access-token").Output(); err != nil {
		c.SignInError = gcloudError(ctx, err)
		c.Reauth = IsReauth(c.SignInError)
	}
	return c
}

// gcloudError says why a gcloud command failed: its first line on stderr
// when it said one.
func gcloudError(ctx context.Context, err error) string {
	switch exitErr, exited := errors.AsType[*exec.ExitError](err); {
	case errors.Is(err, exec.ErrNotFound):
		return gcloudNotFound
	case ctx.Err() != nil:
		return "gcloud timed out"
	case exited:
		if l := cmdrun.FirstLine(cmdrun.StripANSI(string(exitErr.Stderr))); l != "" {
			return strings.TrimSpace(gcloudPrefix.ReplaceAllString(l, ""))
		}
	}
	return err.Error()
}

// gcloudPrefix is how gcloud starts an error: "ERROR: (gcloud.auth.x) ".
var gcloudPrefix = regexp.MustCompile(`^ERROR: \([^)]*\) `)

// IsReauth reports whether a sign-in error, gcloud's or Google's token
// endpoint's, asks to sign in again: a reauthentication (RAPT) policy,
// as Google Workspace accounts often have, ends a login after some hours.
func IsReauth(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "reauth") || strings.Contains(msg, "invalid_rapt")
}

// TypeText says a credential type in words.
func TypeText(t string) string {
	switch t {
	case "authorized_user":
		return "user login"
	case "service_account":
		return "service account key"
	case "impersonated_service_account":
		return "impersonated service account"
	case "external_account":
		return "workload identity federation"
	case "external_account_authorized_user":
		return "workforce identity login"
	case MetadataServer:
		return "metadata server"
	}
	return t
}

// IsUserCredential reports whether a's credential type uses interactive gcloud
// login (no credentials yet, or authorized_user), as opposed to a service
// account key or workload identity federation file.
func (a ADC) IsUserCredential() bool {
	return a.Type == "" || a.Type == "authorized_user"
}

// OwnFile reports whether a comes from a file that a gcloud login doesn't
// write or wouldn't replace, so one that fails is mended there: a key or a
// federation file, or any that $GOOGLE_APPLICATION_CREDENTIALS names other
// than gcloud's own.
func (a ADC) OwnFile() bool {
	return !a.IsUserCredential() || a.SourceFrom == "$"+EnvFile && !isGcloudFile(a.Source)
}

// envNamesOwnFile reports whether $GOOGLE_APPLICATION_CREDENTIALS names a
// file that a gcloud login doesn't write.
func envNamesOwnFile() bool {
	path := os.Getenv(EnvFile)
	return path != "" && !isGcloudFile(path)
}

func isGcloudFile(path string) bool {
	path = filepath.Clean(path)
	return path == gcloudFile() || runtime.GOOS == "windows" && strings.EqualFold(path, gcloudFile())
}

// Rows are a's rows in the project info and in xf config --auth: a label,
// a value and a note each. dbt adds that dbt itself signs in its own way.
func (a ADC) Rows(dbt bool) [][3]string {
	return a.RowsWithGcloud(dbt, false)
}

// RowsWithGcloud is Rows, tailoring the sign-in hint when gcloudMissing is true
// so users aren't told to run `gcloud` before installing it.
func (a ADC) RowsWithGcloud(dbt, gcloudMissing bool) [][3]string {
	hintRow := [3]string{"", LoginHint, ""}
	if a.OwnFile() {
		where := cmp.Or(a.SourceFrom, a.Source, "your credentials file")
		hintRow = [3]string{"", "check " + where, ""}
	} else if gcloudMissing {
		if cmd := GcloudInstallCommand(); cmd != "" {
			hintRow = [3]string{"", "run `" + cmd + "`", "then " + LoginHint + " (or see " + GcloudInstallURL + ")"}
		} else {
			hintRow = [3]string{"", GcloudInstallHint(), "then " + LoginHint}
		}
	}
	if a.Error != "" && a.Type == "" {
		return [][3]string{{"xf uses", "(not signed in)", a.Error}, hintRow}
	}
	account, note := cmp.Or(a.Account, "(unknown account)"), ""
	if a.Error != "" {
		account, note = "(sign-in failed)", a.Error
		if a.Reauth {
			account = reauthText
		}
		if a.Account != "" {
			account = a.Account + " " + account
		}
	}
	rows := [][3]string{{"xf uses", account, note}}
	if a.Error != "" {
		rows = append(rows, hintRow)
	}
	typeNote := ""
	if dbt {
		typeNote = "for xf's own calls; dbt signs in as profiles.yml says"
	}
	return append(rows,
		[3]string{"", TypeText(a.Type), typeNote},
		[3]string{"", a.Source, a.SourceFrom},
		[3]string{"quota", cmp.Or(a.QuotaProject, "(no quota project)"), ""},
	)
}

// Rows are c's rows, beside those of adc: they say when gcloud's account
// isn't the one xf uses, and when it can't sign in.
func (c CLI) Rows(adc ADC) [][3]string {
	if c.Error != "" {
		if c.IsNotFound() && adc.Error != "" {
			return [][3]string{{"gcloud", "(not installed)", c.Error}}
		}
		return [][3]string{{"gcloud", "(unknown)", c.Error}}
	}
	note := ""
	if c.Project != "" {
		note = "project " + c.Project
	}
	account := cmp.Or(c.Account, "(no account)")
	switch {
	case c.Reauth:
		account += " " + reauthText
	case c.SignInError != "":
		account += " (sign-in failed)"
	}
	rows := [][3]string{{"gcloud", account, note}}
	if c.SignInError != "" {
		rows = append(rows, [3]string{"", CLILoginHint, c.otherTools(adc)})
		if !c.Reauth {
			rows = append(rows, [3]string{"", "", c.SignInError})
		}
	}
	if c.Account != "" && adc.Account != "" && !strings.EqualFold(c.Account, adc.Account) {
		rows = append(rows, [3]string{"", "differs from the account xf uses", ""})
	}
	return rows
}

// otherTools says what c failing to sign in stops, beside adc.
func (c CLI) otherTools(adc ADC) string {
	if adc.Error == "" && adc.Type != "" {
		return "xf's own calls still work; bq and gcloud commands don't"
	}
	return "bq and gcloud commands fail until then"
}

// Warn reports whether a row of Rows is a problem to show in amber.
func Warn(row [3]string) bool {
	v := row[1]
	return v == LoginHint || v == CLILoginHint || v == "(not signed in)" ||
		strings.HasPrefix(v, "run `") || strings.HasPrefix(v, "install the Google Cloud CLI") ||
		strings.HasPrefix(v, "check ") ||
		strings.HasSuffix(v, reauthText) || strings.HasSuffix(v, "(sign-in failed)")
}

// Alert is a sign-in problem worth a banner: what is wrong, the command
// that mends it and what it stops.
type Alert struct {
	Message string `json:"message"`
	Command string `json:"command,omitempty"`
	Note    string `json:"note,omitempty"`
	// Step names what Command does, one of the Step constants.
	Step string `json:"step,omitempty"`
}

// Alerts are adc's and c's problems worth a banner: xf's own credentials
// missing or failing, and the gcloud CLI needing reauthentication. When ADC
// is missing or failing and gcloud itself is not installed, the alert tells
// the user to install gcloud first instead of running a missing binary.
func Alerts(adc ADC, c CLI) []Alert {
	var out []Alert
	const xfCalls = "xf's BigQuery, lineage and Dataform API calls fail until then"
	if adc.Reauth || adc.Error != "" {
		var msg string
		switch {
		case adc.Reauth:
			msg = "xf's Google sign-in needs reauthentication"
		case adc.Type == "" && !adc.OwnFile():
			msg = "xf has no Google sign-in (Application Default Credentials)"
		default:
			msg = "xf's Google sign-in failed: " + adc.Error
		}
		switch {
		case adc.OwnFile():
			where := cmp.Or(adc.SourceFrom, adc.Source, "your credentials file")
			out = append(out, Alert{Message: msg, Note: "check " + where + " — " + xfCalls})
		case c.IsNotFound():
			msg += " — gcloud isn't installed"
			cmd := GcloudInstallCommand()
			note := "then " + LoginHint + " — " + xfCalls
			if cmd == "" {
				note = GcloudInstallHint() + ", then " + LoginHint + " — " + xfCalls
			}
			out = append(out, Alert{Message: msg, Command: cmd, Note: note, Step: StepGcloud})
		default:
			out = append(out, Alert{Message: msg, Command: LoginCommand, Note: xfCalls, Step: StepSignIn})
		}
	}
	if c.Reauth {
		out = append(out, Alert{Message: "gcloud needs reauthentication", Command: CLILoginCommand, Note: c.otherTools(adc), Step: StepCLILogin})
	}
	return out
}
