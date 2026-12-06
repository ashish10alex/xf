package databricks

import (
	"bufio"
	"bytes"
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
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// Setup is what says where a Databricks project connects and as whom
// (ADR 0042): xf's settings, the dbt target xf compiles with, and the
// environment.
type Setup struct {
	// Warehouse is the databricksWarehouse setting: a SQL warehouse's ID or
	// HTTP path; Profile is databricksProfile, a ~/.databrickscfg profile.
	Warehouse, Profile string
	// Host, HTTPPath, Token, AuthType, ClientID, ClientSecret, Catalog and
	// Schema are the dbt target's, "" where it says nothing, or says it in
	// Jinja xf doesn't read.
	Host, HTTPPath, Token, AuthType, ClientID, ClientSecret, Catalog, Schema string
	// Getenv reads the environment; nil is os.Getenv.
	Getenv func(string) string
	// ConfigFile is the Databricks CLI's config; "" is
	// $DATABRICKS_CONFIG_FILE, else ~/.databrickscfg.
	ConfigFile string
	// CLI runs the Databricks CLI with args and returns its stdout; nil
	// runs databricks from PATH.
	CLI func(ctx context.Context, args ...string) ([]byte, error)
	// HTTP makes OAuth M2M token exchange calls; nil uses warehouse.NewHTTPClient().
	HTTP *http.Client
}

// Connection is where a Databricks project connects, and as whom.
type Connection struct {
	Config
	// Profile is the ~/.databrickscfg profile the token or host comes
	// from, "" for none.
	Profile string
	// TokenFrom says where the token comes from: $DATABRICKS_TOKEN,
	// profiles.yml, ~/.databrickscfg or the Databricks CLI.
	TokenFrom string
}

// ProfileInfo is a named workspace section in ~/.databrickscfg.
type ProfileInfo struct {
	Name string
	Host string
}

// configFile is the Databricks CLI's config path: file when set, else
// $DATABRICKS_CONFIG_FILE, else ~/.databrickscfg.
func configFile(file string, getenv func(string) string) string {
	if getenv == nil {
		getenv = os.Getenv
	}
	if file = cmp.Or(file, getenv("DATABRICKS_CONFIG_FILE")); file != "" {
		return file
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".databrickscfg")
	}
	return ""
}

// ListProfiles returns the profiles in ~/.databrickscfg that name a host,
// in file order. An empty [DEFAULT] (as `databricks auth login` leaves) is
// skipped because it names no workspace to connect to.
func ListProfiles(file string, getenv func(string) string) []ProfileInfo {
	var out []ProfileInfo
	for _, p := range readProfiles(configFile(file, getenv)) {
		if h := NormalizeHost(p.values["host"]); h != "" {
			out = append(out, ProfileInfo{Name: p.name, Host: h})
		}
	}
	return out
}

// Resolve works out the connection s describes. The workspace is the dbt
// target's host, else the profile's, else $DATABRICKS_HOST. The warehouse
// is the setting's, else the dbt target's http_path, else $DATABRICKS_WAREHOUSE_ID
// or $DATABRICKS_HTTP_PATH, else the profile's. Credentials resolve in order:
// $DATABRICKS_TOKEN, $DATABRICKS_CLIENT_ID/$DATABRICKS_CLIENT_SECRET (OAuth M2M),
// the dbt target's token or OAuth M2M credentials, the profile's token or OAuth
// M2M credentials, else `databricks auth token` which refreshes an OAuth login.
// The profile is the setting's, else $DATABRICKS_CONFIG_PROFILE, else the one
// whose host is the workspace's, else DEFAULT.
func Resolve(s Setup) Connection {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	profiles := readProfiles(configFile(s.ConfigFile, getenv))
	host := plain(s.Host)
	name := cmp.Or(s.Profile, strings.TrimSpace(getenv("DATABRICKS_CONFIG_PROFILE")))
	// The profile is the one for the target's host, else $DATABRICKS_HOST's:
	// a target that gives its host in Jinja leaves only that.
	if want := cmp.Or(host, getenv("DATABRICKS_HOST")); name == "" && want != "" {
		for _, p := range profiles {
			if sameHost(p.values["host"], want) {
				name = p.name
				break
			}
		}
	}
	if name == "" && profiles.find("DEFAULT") != nil {
		name = "DEFAULT"
	}
	prof := profiles.find(name)
	if prof == nil {
		name = ""
		prof = &cfgProfile{values: map[string]string{}}
	}
	host = cmp.Or(host, prof.values["host"], getenv("DATABRICKS_HOST"))
	normHost := NormalizeHost(host)
	profSameHost := prof.values["host"] == "" || sameHost(prof.values["host"], normHost)
	// Explicit databricksProfile setting may override credentials for the target
	// host, whereas implicit DEFAULT or $DATABRICKS_CONFIG_PROFILE never leaks
	// another workspace's token, OAuth secret, or SQL warehouse ID.
	profCredsAllowed := s.Profile != "" || profSameHost
	envHost := NormalizeHost(getenv("DATABRICKS_HOST"))
	envMatchesHost := envHost == "" || normHost == "" || sameHost(envHost, normHost)

	var profWh string
	if profSameHost {
		profWh = cmp.Or(WarehouseID(prof.values["warehouse_id"]), WarehouseID(prof.values["http_path"]))
	}
	var envWh string
	if envMatchesHost {
		envWh = cmp.Or(WarehouseID(getenv("DATABRICKS_WAREHOUSE_ID")), WarehouseID(getenv("DATABRICKS_HTTP_PATH")))
	}
	wh := cmp.Or(
		WarehouseID(s.Warehouse),
		WarehouseID(plain(s.HTTPPath)),
		envWh,
		profWh,
	)
	c := Connection{Config: Config{
		Host:      normHost,
		Warehouse: wh,
		Catalog:   plain(s.Catalog),
		Schema:    plain(s.Schema),
		HTTP:      s.HTTP,
	}, Profile: name}

	var profAuthType, profToken, profCID, profCSec string
	if profCredsAllowed {
		profAuthType = prof.values["auth_type"]
		profToken = prof.values["token"]
		profCID, profCSec = prof.values["client_id"], prof.values["client_secret"]
	}
	authType := strings.ToLower(cmp.Or(strings.TrimSpace(getenv("DATABRICKS_AUTH_TYPE")), plain(s.AuthType), profAuthType))
	envToken := getenv("DATABRICKS_TOKEN")
	envCID, envCSec := strings.TrimSpace(getenv("DATABRICKS_CLIENT_ID")), strings.TrimSpace(getenv("DATABRICKS_CLIENT_SECRET"))
	targetCID, targetCSec := plain(s.ClientID), plain(s.ClientSecret)
	hasM2MCreds := (envMatchesHost && envCID != "" && envCSec != "") || (targetCID != "" && targetCSec != "") || (profCID != "" && profCSec != "")
	forceM2M := authType == "oauth-m2m" || (authType == "oauth" && hasM2MCreds)

	switch {
	case !forceM2M && envMatchesHost && envToken != "":
		c.Token, c.TokenFrom = static(envToken), "$DATABRICKS_TOKEN"
	case envCID != "" && envCSec != "" && !envMatchesHost:
		c.TokenFrom = "$DATABRICKS_CLIENT_ID (OAuth M2M)"
		c.Token = func(context.Context) (string, error) {
			return "", authErr(fmt.Errorf("refusing to send $DATABRICKS_CLIENT_SECRET to %s (does not match $DATABRICKS_HOST %s)", c.Host, envHost))
		}
	case envMatchesHost && envCID != "" && envCSec != "":
		c.Token, c.TokenFrom = oauthM2MToken(c.Host, envCID, envCSec, s.HTTP), "$DATABRICKS_CLIENT_ID (OAuth M2M)"
	case !forceM2M && plain(s.Token) != "":
		c.Token, c.TokenFrom = static(plain(s.Token)), "profiles.yml"
	case targetCID != "" && targetCSec != "":
		c.Token, c.TokenFrom = oauthM2MToken(c.Host, targetCID, targetCSec, s.HTTP), "profiles.yml (OAuth M2M)"
	case !forceM2M && profToken != "":
		c.Token, c.TokenFrom = static(profToken), "~/.databrickscfg"
	case profCID != "" && profCSec != "":
		c.Token, c.TokenFrom = oauthM2MToken(c.Host, profCID, profCSec, s.HTTP), "~/.databrickscfg (OAuth M2M)"
	case authType == "oauth-m2m":
		c.TokenFrom = "oauth-m2m"
		c.Token = func(context.Context) (string, error) {
			return "", authErr(errors.New("auth_type is oauth-m2m, but client_id and client_secret are not set"))
		}
	default:
		// The CLI is asked by profile when the profile names the host,
		// else by host: an empty [DEFAULT] has none to sign in to.
		args := []string{"auth", "token", "--host", c.Host}
		if name != "" && profCredsAllowed && (prof.values["host"] != "" || c.Host == "") {
			args = []string{"auth", "token", "--profile", name}
		}
		c.TokenFrom = "databricks " + strings.Join(args, " ")
		c.Token = cliToken(s.CLI, args)
	}
	return c
}

// WarehouseID is the ID of the SQL warehouse s names: an ID, or an HTTP
// path /sql/1.0/warehouses/<id>; "" for a cluster's path, which is no
// SQL warehouse.
func WarehouseID(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "/warehouses/"); i >= 0 {
		return strings.Trim(s[i+len("/warehouses/"):], "/")
	}
	if strings.Contains(s, "/") {
		return ""
	}
	return s
}

// plain is v unless it is Jinja xf didn't read.
func plain(v string) string {
	if strings.Contains(v, "{{") || strings.Contains(v, "{%") {
		return ""
	}
	return strings.TrimSpace(v)
}

func sameHost(a, b string) bool {
	return a != "" && strings.EqualFold(NormalizeHost(a), NormalizeHost(b))
}

func static(tok string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return tok, nil }
}

// isSecureTokenHost allows https:// hosts, plus loopback http:// for local tests.
func isSecureTokenHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") {
		return u.Host != ""
	}
	if strings.EqualFold(u.Scheme, "http") {
		h := u.Hostname()
		return h == "127.0.0.1" || h == "localhost" || h == "::1"
	}
	return false
}

// oauthM2MToken exchanges a Databricks Service Principal client_id and
// client_secret for a bearer access token via POST <host>/oidc/v1/token
// (OAuth 2.0 client credentials grant, scope=all-apis), caching it until a
// minute before it expires.
func oauthM2MToken(host, clientID, clientSecret string, hc *http.Client) func(context.Context) (string, error) {
	if hc == nil {
		hc = warehouse.NewHTTPClient()
	}
	form := url.Values{
		"grant_type": {"client_credentials"},
		"scope":      {"all-apis"},
	}.Encode()
	var mu sync.Mutex
	var tok string
	var until time.Time
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if tok != "" && time.Now().Before(until) {
			return tok, nil
		}
		if host == "" {
			return "", authErr(errors.New("OAuth M2M requires a Databricks workspace host"))
		}
		if !isSecureTokenHost(host) {
			return "", authErr(fmt.Errorf("refusing to send OAuth M2M credentials over non-HTTPS host %q", host))
		}
		endpoint := host + "/oidc/v1/token"
		resp, err := warehouse.DoWithRetry(ctx, hc, func() (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetBasicAuth(clientID, clientSecret)
			return req, nil
		}, warehouse.RetryPolicy{RetryServerErrors: true})
		if err != nil {
			return "", authErr(fmt.Errorf("OAuth M2M token request failed: %w", err))
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return "", authErr(fmt.Errorf("read OAuth M2M token response: %w", err))
		}
		if resp.StatusCode/100 != 2 {
			var oe struct {
				Error       string `json:"error"`
				Description string `json:"error_description"`
				Message     string `json:"message"`
			}
			_ = json.Unmarshal(body, &oe)
			msg := cmp.Or(oe.Description, oe.Message, oe.Error, strings.TrimSpace(string(body)), resp.Status)
			return "", authErr(fmt.Errorf("OAuth M2M token exchange failed (%s): %s", resp.Status, msg))
		}
		var tr struct {
			AccessToken string `json:"access_token"`
			ExpiresIn   int64  `json:"expires_in"`
		}
		if err := json.Unmarshal(body, &tr); err != nil || tr.AccessToken == "" {
			return "", authErr(errors.New("OAuth M2M token endpoint returned no access_token"))
		}
		ttl := 5 * time.Minute
		if tr.ExpiresIn > 0 {
			dur := time.Duration(tr.ExpiresIn) * time.Second
			if dur > 2*time.Minute {
				ttl = dur - time.Minute
			} else {
				ttl = dur / 2
			}
		}
		tok, until = tr.AccessToken, time.Now().Add(ttl)
		return tok, nil
	}
}

// cliToken asks the Databricks CLI for a token, keeping it until a minute
// before it expires.
func cliToken(run func(ctx context.Context, args ...string) ([]byte, error), args []string) func(context.Context) (string, error) {
	if run == nil {
		run = runCLI
	}
	var mu sync.Mutex
	var tok string
	var until time.Time
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if tok != "" && time.Now().Before(until) {
			return tok, nil
		}
		out, err := run(ctx, args...)
		if err != nil {
			return "", authErr(err)
		}
		var t struct {
			AccessToken string `json:"access_token"`
			Expiry      string `json:"expiry"`
		}
		if err := json.Unmarshal(out, &t); err != nil || t.AccessToken == "" {
			return "", authErr(fmt.Errorf("databricks %s gave no token", strings.Join(args, " ")))
		}
		tok, until = t.AccessToken, time.Now().Add(5*time.Minute)
		if exp, err := time.Parse(time.RFC3339Nano, t.Expiry); err == nil {
			until = exp.Add(-time.Minute)
		}
		return tok, nil
	}
}

// errNoCLI is why there is no token when nothing gives one.
var errNoCLI = errors.New("no token: set DATABRICKS_TOKEN, set DATABRICKS_CLIENT_ID and DATABRICKS_CLIENT_SECRET (OAuth M2M), or install the Databricks CLI and run `databricks auth login`")

func runCLI(ctx context.Context, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("databricks")
	if err != nil {
		return nil, errNoCLI
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		return nil, fmt.Errorf("databricks %s: %s", strings.Join(args, " "), cmp.Or(msg, err.Error()))
	}
	return out, nil
}

// cfgProfile is a section of ~/.databrickscfg.
type cfgProfile struct {
	name   string
	values map[string]string
}

type cfgProfiles []cfgProfile

func (ps cfgProfiles) find(name string) *cfgProfile {
	for i := range ps {
		if ps[i].name == name {
			return &ps[i]
		}
	}
	return nil
}

// readProfiles reads the profiles of an INI file; none when it can't.
func readProfiles(file string) cfgProfiles {
	if file == "" {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out cfgProfiles
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "" || l[0] == '#' || l[0] == ';':
		case l[0] == '[' && strings.HasSuffix(l, "]"):
			out = append(out, cfgProfile{name: strings.TrimSpace(l[1 : len(l)-1]), values: map[string]string{}})
		case len(out) > 0:
			if k, v, ok := strings.Cut(l, "="); ok {
				out[len(out)-1].values[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
	}
	return out
}
