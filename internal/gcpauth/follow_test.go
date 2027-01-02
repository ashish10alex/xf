package gcpauth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// writeADC writes an authorized_user credential file naming quota, which
// Google's library reads without going to the network, and dates it at,
// so two writes in the same instant still differ.
func writeADC(t *testing.T, path, quota string, at time.Time) {
	t.Helper()
	body := fmt.Sprintf(`{"type":"authorized_user","client_id":"id","client_secret":"secret","refresh_token":"token","quota_project_id":%q}`, quota)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestGenerationFollowsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "adc.json")
	t.Setenv(EnvFile, path)
	at := time.Date(2026, 10, 26, 22, 31, 0, 0, time.UTC)
	writeADC(t, path, "one", at)

	g := Generation()
	if Generation() != g {
		t.Fatal("the generation moved with the file unchanged")
	}
	writeADC(t, path, "two", at.Add(time.Minute))
	g2 := Generation()
	if g2 == g {
		t.Fatal("a rewritten file kept its generation")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if Generation() == g2 {
		t.Fatal("a removed file kept its generation")
	}
}

// A new login is used from the next call; a file gone fails with
// ErrNoCredentials, and one back again is used at once.
func TestCredentialsFollowTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "adc.json")
	t.Setenv(EnvFile, path)
	at := time.Date(2026, 10, 26, 22, 31, 0, 0, time.UTC)
	writeADC(t, path, "one", at)

	c, err := NewCredentials(scope)
	if err != nil {
		t.Fatal(err)
	}
	if q := c.QuotaProject(); q != "one" {
		t.Fatalf("quota project = %q, want one", q)
	}
	writeADC(t, path, "two", at.Add(time.Minute))
	if q := c.QuotaProject(); q != "two" {
		t.Fatalf("after a new login, quota project = %q, want two", q)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Client().Get("http://127.0.0.1:1/never")
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("with the file gone: %v, want ErrNoCredentials", err)
	}
	if q := c.QuotaProject(); q != "" {
		t.Fatalf("with the file gone, quota project = %q", q)
	}

	writeADC(t, path, "three", at.Add(2*time.Minute))
	if q := c.QuotaProject(); q != "three" {
		t.Fatalf("with the file back, quota project = %q, want three", q)
	}
}

func TestNewCredentialsFailsWithNone(t *testing.T) {
	t.Setenv(EnvFile, filepath.Join(t.TempDir(), "missing.json"))
	if _, err := NewCredentials(scope); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("got %v, want ErrNoCredentials", err)
	}
}

// A service account key without quota_project_id must keep QuotaProject()
// empty (so X-Goog-User-Project is never forced onto every API call), while
// Project() exposes its project_id for BigQuery job billing fallback.
func TestServiceAccountKeySeparatesQuotaAndProject(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: mustPKCS8(t, key),
	})
	raw, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "sa-home-proj",
		"private_key":  string(pemBytes),
		"client_email": "bench@sa-home-proj.iam.gserviceaccount.com",
		"token_uri":    "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, path)

	c, err := NewCredentials(scope)
	if err != nil {
		t.Fatal(err)
	}
	if q := c.QuotaProject(); q != "" {
		t.Fatalf("QuotaProject() = %q, want empty for SA key without quota_project_id", q)
	}
	if p := c.Project(); p != "sa-home-proj" {
		t.Fatalf("Project() = %q, want sa-home-proj", p)
	}
}

func mustPKCS8(t *testing.T, key *rsa.PrivateKey) []byte {
	t.Helper()
	b, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A credential file no token can be made from is no credentials: Google's
// library says so in words alone, as it does when the network is down, which
// isn't the file's fault.
func TestCredentialsNoTokenCanBeMadeFrom(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"invalid_grant",` + "\n" + `"error_description":"no such pool"}`))
	}))
	defer srv.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	good := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: mustPKCS8(t, key)}))
	serviceAccount := func(key, tokenURL string) map[string]any {
		return map[string]any{"type": "service_account", "private_key": key, "client_email": "ci@acme.iam.gserviceaccount.com", "token_uri": tokenURL}
	}
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("subject"), 0o600); err != nil {
		t.Fatal(err)
	}
	federated := func(file, tokenURL string) map[string]any {
		return map[string]any{"type": "external_account", "audience": "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/p",
			"subject_token_type": "urn:ietf:params:oauth:token-type:jwt", "token_url": tokenURL, "credential_source": map[string]any{"file": file}}
	}
	down := "http://127.0.0.1:1/token"
	for _, c := range []struct {
		name   string
		file   map[string]any
		status int
		none   bool // ErrNoCredentials
		google bool // Google's own reason, as before
		says   string
	}{
		{name: "a broken key", file: serviceAccount("not a key", srv.URL), none: true, says: "private key"},
		{name: "a token file that isn't there", file: federated(filepath.Join(t.TempDir(), "gone"), srv.URL), none: true, says: "gone"},
		{name: "an identity Google refuses", file: federated(token, srv.URL), status: http.StatusBadRequest, none: true, says: "no such pool"},
		{name: "a deleted key", file: serviceAccount(good, srv.URL), status: http.StatusBadRequest, google: true},
		{name: "Google failing", file: federated(token, srv.URL), status: http.StatusServiceUnavailable},
		{name: "a key, offline", file: serviceAccount(good, down)},
		{name: "federated, offline", file: federated(token, down)},
	} {
		t.Run(c.name, func(t *testing.T) {
			status = c.status
			if status == 0 {
				status = http.StatusOK
			}
			raw, err := json.Marshal(c.file)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "adc.json")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv(EnvFile, path)
			creds, err := NewCredentials(scope)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := creds.Client().Get("http://127.0.0.1:1/never")
			if resp != nil {
				_ = resp.Body.Close()
			}
			var re *oauth2.RetrieveError
			if err == nil || errors.Is(err, ErrNoCredentials) != c.none || errors.As(err, &re) != c.google {
				t.Fatalf("got %v; want no credentials %v, Google's reason %v", err, c.none, c.google)
			}
			if !strings.Contains(err.Error(), c.says) || c.none && strings.Contains(err.Error(), "\n") {
				t.Errorf("says %q, want %q in one line", err, c.says)
			}
		})
	}
}
