package gcpauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/testutil"
)

// fakeGoogle stands in for Google's token and tokeninfo endpoints: a refresh
// with the token "good" gets an access token, which is email's.
func fakeGoogle(t *testing.T, email string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			if r.Form.Get("refresh_token") == "rapt" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error": "invalid_grant", "error_description": "reauth related error (invalid_rapt)", "error_subtype": "invalid_rapt"}`))
				return
			}
			if r.Form.Get("refresh_token") != "good" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error": "invalid_grant", "error_description": "Token has been expired or revoked."}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token": "access", "token_type": "Bearer", "expires_in": 3600}`))
		case "/tokeninfo":
			if r.URL.RawQuery != "" || r.Form.Get("access_token") != "access" {
				t.Errorf("tokeninfo asked with query %q, token %q", r.URL.RawQuery, r.Form.Get("access_token"))
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"email": email})
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// writeCreds makes file the Application Default Credentials.
func writeCreds(t *testing.T, file map[string]string) string {
	t.Helper()
	return writeCredsAt(t, filepath.Join(t.TempDir(), "creds.json"), file)
}

// writeLogin is writeCreds with the file where gcloud's login writes it.
func writeLogin(t *testing.T, file map[string]string) string {
	t.Helper()
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(k, home)
	}
	return writeCredsAt(t, gcloudFile(), file)
}

func writeCredsAt(t *testing.T, path string, file map[string]string) string {
	t.Helper()
	data, _ := json.Marshal(file)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, path)
	return path
}

func TestADCUserLogin(t *testing.T) {
	srv := fakeGoogle(t, "me@work.example")
	path := writeCreds(t, map[string]string{
		"type": "authorized_user", "client_id": "id", "client_secret": "secret", "refresh_token": "good",
		"token_uri": srv.URL + "/token", "quota_project_id": "sandbox",
	})
	got := Lookup{TokenInfoURL: srv.URL + "/tokeninfo"}.ADC(context.Background())
	want := ADC{Account: "me@work.example", Type: "authorized_user", Source: path, SourceFrom: "$" + EnvFile, QuotaProject: "sandbox"}
	if got != want {
		t.Errorf("ADC = %+v, want %+v", got, want)
	}
	rows := got.Rows(true)
	wantRows := [][3]string{
		{"xf uses", "me@work.example", ""},
		{"", "user login", "for xf's own calls; dbt signs in as profiles.yml says"},
		{"", path, "$" + EnvFile},
		{"quota", "sandbox", ""},
	}
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("rows = %q, want %q", rows, wantRows)
	}
}

func TestADCExpiredLogin(t *testing.T) {
	srv := fakeGoogle(t, "")
	path := writeLogin(t, map[string]string{
		"type": "authorized_user", "client_id": "id", "client_secret": "secret", "refresh_token": "stale",
		"token_uri": srv.URL + "/token",
	})
	got := Lookup{TokenInfoURL: srv.URL + "/tokeninfo"}.ADC(context.Background())
	if got.Error != "Token has been expired or revoked." || got.Type != "authorized_user" || got.Source != path {
		t.Errorf("ADC = %+v", got)
	}
	rows := got.Rows(false)
	if rows[0] != [3]string{"xf uses", "(sign-in failed)", "Token has been expired or revoked."} || rows[1][1] != LoginHint || len(rows) != 5 {
		t.Errorf("rows = %q", rows)
	}
}

func TestADCNamesTheAccountInTheFile(t *testing.T) {
	// The key signs nothing, but the file says whose it is.
	const account = "runner@proj.iam.gserviceaccount.com"
	writeCreds(t, map[string]string{"type": "service_account", "client_email": account, "private_key": "not a key"})
	got := Lookup{}.ADC(context.Background())
	if got.Account != account || got.Type != "service_account" || got.Error == "" {
		t.Errorf("ADC = %+v", got)
	}
	if row := got.Rows(false)[0]; row[1] != account+" (sign-in failed)" {
		t.Errorf("first row = %q", row)
	}
	if got := impersonated("https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/sa@p.iam.gserviceaccount.com:generateAccessToken"); got != "sa@p.iam.gserviceaccount.com" {
		t.Errorf("impersonated = %q", got)
	}
}

func TestADCWithoutCredentials(t *testing.T) {
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "missing.json"))
	got := Lookup{}.ADC(context.Background())
	if got.Type != "" || !strings.HasPrefix(got.Error, "$"+EnvFile+": ") {
		t.Errorf("ADC = %+v", got)
	}
	rows := got.Rows(false)
	if len(rows) != 2 || rows[0][1] != "(not signed in)" || rows[1][1] != "check $"+EnvFile {
		t.Errorf("rows = %q", rows)
	}
}

func TestGcloud(t *testing.T) {
	l := Lookup{GcloudBin: testutil.FakeCLI(t, "gcloud")}
	t.Setenv("FAKE_GCLOUD_CONFIG", `{"core": {"account": "me@home.example", "project": "my-proj"}}`)
	got := l.Gcloud(context.Background())
	if want := (CLI{Account: "me@home.example", Project: "my-proj"}); got != want {
		t.Errorf("Gcloud = %+v, want %+v", got, want)
	}
	// Another account than xf's is said, in whatever case.
	wantRows := [][3]string{{"gcloud", "me@home.example", "project my-proj"}, {"", "differs from the account xf uses", ""}}
	if rows := got.Rows(ADC{Account: "me@work.example"}); !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("rows = %q, want %q", rows, wantRows)
	}
	if rows := got.Rows(ADC{Account: "Me@Home.example"}); len(rows) != 1 {
		t.Errorf("rows for the same account = %q", rows)
	}

	// A gcloud with nothing set.
	t.Setenv("FAKE_GCLOUD_CONFIG", `{}`)
	if rows := l.Gcloud(context.Background()).Rows(ADC{Account: "me@work.example"}); !reflect.DeepEqual(rows, [][3]string{{"gcloud", "(no account)", ""}}) {
		t.Errorf("rows with nothing set = %q", rows)
	}

	t.Setenv("FAKE_GCLOUD_ERROR", "ERROR: (gcloud.config.list) broken\nmore")
	if got := l.Gcloud(context.Background()); got.Error != "broken" {
		t.Errorf("failing gcloud = %+v", got)
	}

	missing := Lookup{GcloudBin: filepath.Join(t.TempDir(), "no-gcloud")}.Gcloud(context.Background())
	if rows := missing.Rows(ADC{}); missing.Error == "" || rows[0][1] != "(unknown)" {
		t.Errorf("missing gcloud = %+v, rows %q", missing, rows)
	}
	t.Setenv("PATH", t.TempDir())
	if got := (Lookup{}).Gcloud(context.Background()); got.Error != "gcloud not found on PATH" {
		t.Errorf("gcloud off PATH = %+v", got)
	}
}

func TestADCNeedsReauthentication(t *testing.T) {
	srv := fakeGoogle(t, "")
	writeLogin(t, map[string]string{
		"type": "authorized_user", "client_id": "id", "client_secret": "secret", "refresh_token": "rapt",
		"token_uri": srv.URL + "/token",
	})
	got := Lookup{TokenInfoURL: srv.URL + "/tokeninfo"}.ADC(context.Background())
	if !got.Reauth || got.Error != "reauth related error (invalid_rapt)" {
		t.Errorf("ADC = %+v", got)
	}
	rows := got.Rows(false)
	if rows[0] != [3]string{"xf uses", "(reauthentication required)", "reauth related error (invalid_rapt)"} || rows[1][1] != LoginHint {
		t.Errorf("rows = %q", rows)
	}
	if !Warn(rows[0]) || !Warn(rows[1]) || Warn(rows[2]) {
		t.Errorf("amber rows of %q are wrong", rows)
	}
	want := []Alert{{Message: "xf's Google sign-in needs reauthentication", Command: LoginCommand,
		Note: "xf's BigQuery, lineage and Dataform API calls fail until then", Step: StepSignIn}}
	if alerts := Alerts(got, CLI{Account: "me@home.example"}); !reflect.DeepEqual(alerts, want) {
		t.Errorf("alerts = %+v, want %+v", alerts, want)
	}
}

func TestGcloudNeedsReauthentication(t *testing.T) {
	l := Lookup{GcloudBin: testutil.FakeCLI(t, "gcloud")}
	t.Setenv("FAKE_GCLOUD_CONFIG", `{"core": {"account": "me@home.example", "project": "my-proj"}}`)
	t.Setenv("FAKE_GCLOUD_TOKEN_ERROR", "ERROR: (gcloud.auth.print-access-token) There was a problem refreshing your current auth tokens: Reauthentication failed. cannot prompt during non-interactive execution.\nPlease run:")
	got := l.Gcloud(context.Background())
	if !got.Reauth || got.SignInError != "There was a problem refreshing your current auth tokens: Reauthentication failed. cannot prompt during non-interactive execution." {
		t.Errorf("Gcloud = %+v", got)
	}
	adc := ADC{Account: "me@home.example", Type: "authorized_user"}
	wantRows := [][3]string{
		{"gcloud", "me@home.example (reauthentication required)", "project my-proj"},
		{"", CLILoginHint, "xf's own calls still work; bq and gcloud commands don't"},
	}
	rows := got.Rows(adc)
	if !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("rows = %q, want %q", rows, wantRows)
	}
	if !Warn(rows[0]) || !Warn(rows[1]) {
		t.Errorf("rows %q aren't amber", rows)
	}
	want := []Alert{{Message: "gcloud needs reauthentication", Command: CLILoginCommand, Note: "xf's own calls still work; bq and gcloud commands don't", Step: StepCLILogin}}
	if alerts := Alerts(adc, got); !reflect.DeepEqual(alerts, want) {
		t.Errorf("alerts = %+v, want %+v", alerts, want)
	}

	// Both failing: the gcloud one doesn't say xf's calls work.
	alerts := Alerts(ADC{Error: "no Application Default Credentials"}, got)
	if len(alerts) != 2 || alerts[0].Command != LoginCommand || alerts[1].Note != "bq and gcloud commands fail until then" {
		t.Errorf("alerts with no ADC = %+v", alerts)
	}

	// Another failure is said, but isn't worth a banner.
	t.Setenv("FAKE_GCLOUD_TOKEN_ERROR", "ERROR: (gcloud.auth.print-access-token) Your current active account does not have any valid credentials")
	got = l.Gcloud(context.Background())
	if got.Reauth || got.SignInError != "Your current active account does not have any valid credentials" {
		t.Errorf("Gcloud = %+v", got)
	}
	if rows := got.Rows(adc); rows[0][1] != "me@home.example (sign-in failed)" || rows[2][2] != got.SignInError {
		t.Errorf("rows = %q", rows)
	}
	if alerts := Alerts(adc, got); len(alerts) != 0 {
		t.Errorf("alerts = %+v", alerts)
	}

	// No account: no token asked for, and nothing to warn of.
	t.Setenv("FAKE_GCLOUD_CONFIG", `{}`)
	if got := l.Gcloud(context.Background()); got.SignInError != "" || len(Alerts(adc, got)) != 0 {
		t.Errorf("Gcloud with no account = %+v", got)
	}
}

func TestAlertsAndRowsWhenGcloudNotInstalled(t *testing.T) {
	noADC := ADC{Error: "no Application Default Credentials"}
	noGcloud := CLI{Error: "gcloud not found on PATH", NotFound: true}

	alerts := Alerts(noADC, noGcloud)
	if len(alerts) != 1 {
		t.Fatalf("alerts = %+v, want 1", alerts)
	}
	if !strings.Contains(alerts[0].Message, "gcloud isn't installed") {
		t.Errorf("alert message = %q, want mention of gcloud not installed", alerts[0].Message)
	}
	if alerts[0].Command == LoginCommand {
		t.Errorf("alert command = %q, shouldn't tell user to run missing gcloud binary directly", alerts[0].Command)
	}
	if !strings.Contains(alerts[0].Note, LoginHint) {
		t.Errorf("alert note = %q, want %q", alerts[0].Note, LoginHint)
	}

	adcRows := noADC.RowsWithGcloud(false, true)
	if len(adcRows) != 2 || !Warn(adcRows[0]) || !Warn(adcRows[1]) {
		t.Errorf("RowsWithGcloud = %q, want both rows warned", adcRows)
	}
	if adcRows[1][1] == LoginHint {
		t.Errorf("RowsWithGcloud hint = %q, shouldn't be bare LoginHint when gcloud is missing", adcRows[1][1])
	}

	// CLI.Rows reports (not installed) without duplicating a Warn row.
	cliRows := noGcloud.Rows(noADC)
	if len(cliRows) != 1 || cliRows[0][1] != "(not installed)" || Warn(cliRows[0]) {
		t.Errorf("CLI.Rows without ADC = %q, want (not installed) non-warn so ADC owns the fix", cliRows)
	}

	// A failing service-account key suggests checking the file, not installing gcloud.
	badKey := ADC{Type: "service_account", Account: "sa@proj.iam.gserviceaccount.com", SourceFrom: "$" + EnvFile, Error: "bad key"}
	keyAlerts := Alerts(badKey, noGcloud)
	if len(keyAlerts) != 1 || keyAlerts[0].Command != "" || !strings.Contains(keyAlerts[0].Note, "$"+EnvFile) {
		t.Errorf("bad key alerts = %+v, want file check note with no gcloud command", keyAlerts)
	}
	keyRows := badKey.RowsWithGcloud(false, true)
	if !strings.Contains(keyRows[1][1], "$"+EnvFile) {
		t.Errorf("bad key rows = %q, want file check hint", keyRows)
	}
}

func TestGcloudInstallHintsByOSAndCI(t *testing.T) {
	hasBrew := func(name string) (string, error) {
		if name == "brew" {
			return "/opt/homebrew/bin/brew", nil
		}
		return "", os.ErrNotExist
	}
	noBrew := func(string) (string, error) { return "", os.ErrNotExist }

	if got := GcloudInstallCommandFor("darwin", hasBrew); got != "brew install --cask gcloud-cli" {
		t.Errorf("darwin+brew cmd = %q", got)
	}
	if got := GcloudInstallCommandFor("darwin", noBrew); got != "" {
		t.Errorf("darwin without brew cmd = %q, want empty", got)
	}
	if got := gcloudInstallHint("darwin", noBrew); strings.Contains(got, "brew") || !strings.Contains(got, GcloudInstallURL) {
		t.Errorf("darwin without brew hint = %q", got)
	}
	for _, goos := range []string{"linux", "windows"} {
		if got := GcloudInstallCommandFor(goos, hasBrew); got != "" {
			t.Errorf("%s cmd = %q, want empty", goos, got)
		}
		if got := gcloudInstallHint(goos, hasBrew); strings.Contains(got, "brew") || !strings.Contains(got, GcloudInstallURL) {
			t.Errorf("%s hint = %q", goos, got)
		}
	}

	if got := AuthHintForEnv(true, false); !strings.Contains(got, EnvFile) || strings.Contains(got, "gcloud") {
		t.Errorf("CI auth hint = %q, want $%s without gcloud", got, EnvFile)
	}
	if !InCI(func(k string) string { return map[string]string{"GITHUB_ACTIONS": "true"}[k] }) {
		t.Error("InCI missed GITHUB_ACTIONS=true")
	}
	if InCI(func(string) string { return "" }) {
		t.Error("InCI true for empty env")
	}
}

func TestOfflineLookupSkipsNetwork(t *testing.T) {
	path := writeCreds(t, map[string]string{
		"type": "authorized_user", "client_id": "id", "client_secret": "secret", "refresh_token": "stale",
		"token_uri": "http://127.0.0.1:1/should-not-be-called", "quota_project_id": "sandbox",
	})
	got := Lookup{Offline: true}.ADC(context.Background())
	if got.Error != "" || got.Type != "authorized_user" || got.Source != path || got.QuotaProject != "sandbox" {
		t.Errorf("offline ADC = %+v", got)
	}
	l := Lookup{GcloudBin: testutil.FakeCLI(t, "gcloud"), Offline: true}
	t.Setenv("FAKE_GCLOUD_CONFIG", `{"core": {"account": "me@home.example", "project": "my-proj"}}`)
	t.Setenv("FAKE_GCLOUD_TOKEN_ERROR", "should not be called")
	cli := l.Gcloud(context.Background())
	if cli.Account != "me@home.example" || cli.SignInError != "" {
		t.Errorf("offline Gcloud = %+v, want no token check", cli)
	}
}

// A browser opened over SSH or without a display isn't seen, so the login
// prints its link instead.
func TestHeadlessLogin(t *testing.T) {
	for _, c := range []struct {
		goos string
		env  string
		want bool
	}{
		{"darwin", "", false}, {"windows", "", false}, {"linux", "", true},
		{"linux", "DISPLAY", false}, {"linux", "WAYLAND_DISPLAY", false},
		{"darwin", "SSH_CONNECTION", true}, {"linux", "SSH_TTY", true}, {"windows", "SSH_CONNECTION", true},
	} {
		got := Headless(c.goos, func(name string) string {
			if name == c.env {
				return "set"
			}
			return ""
		})
		if got != c.want {
			t.Errorf("Headless(%s with $%s) = %v, want %v", c.goos, c.env, got, c.want)
		}
	}
	if got := LoginCommandFor(false); got != LoginCommand {
		t.Errorf("with a browser: %q", got)
	}
	if got := CLILoginCommandFor(true); got != CLILoginCommand+" --no-launch-browser" || CLILoginCommandFor(false) != CLILoginCommand {
		t.Errorf("gcloud's own: %q", got)
	}
	if got := LoginCommandFor(true); got != LoginCommand+" --no-launch-browser" {
		t.Errorf("without: %q", got)
	}
}

// $GOOGLE_APPLICATION_CREDENTIALS naming a file that isn't there is mended
// there: a login would be ignored, so nothing says to run one.
func TestMissingCredentialsFile(t *testing.T) {
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "gone.json"))
	adc := Lookup{}.ADC(context.Background())
	if adc.Error == "" || adc.Type != "" || !adc.OwnFile() {
		t.Fatalf("ADC = %+v", adc)
	}
	for _, cli := range []CLI{{}, {NotFound: true}} {
		alerts := Alerts(adc, cli)
		if len(alerts) != 1 || alerts[0].Command != "" || alerts[0].Step != "" ||
			!strings.Contains(alerts[0].Message, EnvFile) || strings.Contains(alerts[0].Note, LoginCommand) {
			t.Errorf("alerts = %+v", alerts)
		}
	}
	for _, row := range adc.RowsWithGcloud(false, true) {
		if strings.Contains(strings.Join(row[:], " "), LoginCommand) {
			t.Errorf("row %q", row)
		}
	}
	if (ADC{Error: "no Application Default Credentials"}).OwnFile() || (ADC{Type: "authorized_user", Source: gcloudFile(), SourceFrom: "$" + EnvFile}).OwnFile() {
		t.Error("gcloud's login counts as a file of the user's own")
	}
	if !(ADC{Type: "authorized_user", Source: filepath.Join(t.TempDir(), "login.json"), SourceFrom: "$" + EnvFile}).OwnFile() {
		t.Error("a login kept elsewhere counts as gcloud's")
	}
}

// A login is only offered when it writes the file that is read.
func TestAuthHintFollowsTheCredentialsFile(t *testing.T) {
	for _, k := range []string{"CI", "GITHUB_ACTIONS", "GITLAB_CI"} {
		t.Setenv(k, "")
	}
	login := AuthHintForEnv(false, GcloudFound())
	for path, want := range map[string]string{
		"":                                     login,
		gcloudFile():                           login,
		filepath.Join(t.TempDir(), "key.json"): "check $" + EnvFile,
	} {
		t.Setenv(EnvFile, path)
		if got := AuthHint(); got != want {
			t.Errorf("with %q: %q, want %q", path, got, want)
		}
	}
}
