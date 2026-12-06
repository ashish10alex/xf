package databricks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// fakeWorkspace answers the calls a Client makes, keeping the statements it
// was sent.
type fakeWorkspace struct {
	mu         sync.Mutex
	statements []string
	catalogs   []string
	schemas    []string
	// answer is a statement's answer by its SQL's first word; pending
	// statements answer PENDING this many polls first.
	answer  func(sql string) string
	pending int
	polls   int
	state   string
}

func (f *fakeWorkspace) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Statement string `json:"statement"`
			Warehouse string `json:"warehouse_id"`
			Catalog   string `json:"catalog"`
			Schema    string `json:"schema"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Warehouse != "wh1" {
			t.Errorf("warehouse_id = %q", req.Warehouse)
		}
		f.mu.Lock()
		f.statements = append(f.statements, req.Statement)
		f.catalogs = append(f.catalogs, req.Catalog)
		f.schemas = append(f.schemas, req.Schema)
		pending := f.pending > 0
		f.mu.Unlock()
		if pending {
			_, _ = io.WriteString(w, `{"statement_id":"s1","status":{"state":"PENDING"}}`)
			return
		}
		_, _ = io.WriteString(w, f.answer(req.Statement))
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.polls++
		f.pending--
		pending := f.pending > 0
		last := f.statements[len(f.statements)-1]
		f.mu.Unlock()
		if pending {
			_, _ = io.WriteString(w, `{"statement_id":"s1","status":{"state":"RUNNING"}}`)
			return
		}
		_, _ = io.WriteString(w, f.answer(last))
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":"`+r.PathValue("id")+`","name":"Starter","state":"`+f.state+`","cluster_size":"2X-Small"}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"warehouses":[{"id":"wh1","name":"Starter","state":"STOPPED","cluster_size":"2X-Small","enable_serverless_compute":true},{"id":"wh2","name":"Big","state":"RUNNING"}]}`)
	})
	mux.HandleFunc("GET /api/2.1/unity-catalog/tables/{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("name") != "workspace.shop.orders" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error_code":"TABLE_DOES_NOT_EXIST","message":"Table 'workspace.shop.nope' does not exist."}`)
			return
		}
		_, _ = io.WriteString(w, `{"name":"orders","table_type":"MANAGED","comment":"One row an order","created_at":1767225600000,"updated_at":1767312000000,
			"columns":[{"name":"order_id","type_text":"bigint","nullable":false,"position":0},
			{"name":"day","type_text":"date","nullable":true,"position":1,"partition_index":0},
			{"name":"lines","type_text":"array<struct<sku:string,qty:int>>","comment":"what was bought","nullable":true,"position":2}]}`)
	})
	mux.HandleFunc("GET /api/2.1/unity-catalog/catalogs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_token") == "" {
			_, _ = io.WriteString(w, `{"catalogs":[{"name":"main"}],"next_page_token":"p2"}`)
			return
		}
		_, _ = io.WriteString(w, `{"catalogs":[{"name":"samples"}]}`)
	})
	mux.HandleFunc("GET /api/2.1/unity-catalog/schemas", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_token") == "" {
			_, _ = io.WriteString(w, `{"schemas":[{"name":"a"}],"next_page_token":"p2"}`)
			return
		}
		_, _ = io.WriteString(w, `{"schemas":[{"name":"b"}]}`)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dapi-test" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error_code":"UNAUTHENTICATED","message":"Invalid access token."}`)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func newTestClient(t *testing.T, f *fakeWorkspace) *Client {
	t.Helper()
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Warehouse: "wh1", Catalog: "workspace", Schema: "shop", Token: static("dapi-test"), HTTP: srv.Client()})
	c.poll = time.Millisecond
	return c
}

const describeAnswer = `{"statement_id":"s1","status":{"state":"SUCCEEDED"},
	"manifest":{"schema":{"columns":[{"name":"col_name","type_text":"STRING"},{"name":"data_type","type_text":"STRING"},{"name":"comment","type_text":"STRING"}]}},
	"result":{"data_array":[["order_id","bigint",null],["total","decimal(10,2)","the total"]]}}`

func TestCheckDescribesTheQuery(t *testing.T) {
	f := &fakeWorkspace{answer: func(string) string { return describeAnswer }, pending: 2}
	c := newTestClient(t, f)
	res, err := c.Check(context.Background(), "prod", "ignored", "select 1 as order_id;\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.statements) != 1 || f.statements[0] != "DESCRIBE QUERY select 1 as order_id" {
		t.Errorf("statements = %q", f.statements)
	}
	if len(f.catalogs) != 1 || f.catalogs[0] != "prod" || len(f.schemas) != 1 || f.schemas[0] != "" {
		t.Errorf("catalogs=%q schemas=%q, want prod and empty schema", f.catalogs, f.schemas)
	}
	if f.polls < 2 {
		t.Errorf("polled %d times, want the statement waited on", f.polls)
	}
	want := []warehouse.Column{{Name: "order_id", Type: "bigint"}, {Name: "total", Type: "decimal(10,2)", Description: "the total"}}
	if len(res.Schema) != 2 || res.Schema[0].Name != want[0].Name || res.Schema[1].Type != want[1].Type || res.Schema[1].Description != want[1].Description {
		t.Errorf("schema = %+v", res.Schema)
	}
	if len(res.Tables) != 0 || res.Bytes != 0 {
		t.Errorf("tables %v, bytes %d: a Databricks check reads neither", res.Tables, res.Bytes)
	}
}

// A query DESCRIBE QUERY fails is explained: EXPLAIN gives the planner's
// words.
func TestCheckExplainsAFailure(t *testing.T) {
	f := &fakeWorkspace{answer: func(sql string) string {
		if strings.HasPrefix(sql, "EXPLAIN ") {
			return `{"statement_id":"s2","status":{"state":"SUCCEEDED"},"result":{"data_array":[["Error occurred during query planning: \n[TABLE_OR_VIEW_NOT_FOUND] The table or view ` + "`nope`" + ` cannot be found."]]}}`
		}
		return `{"statement_id":"s1","status":{"state":"FAILED","error":{"error_code":"BAD_REQUEST","message":"[TABLE_OR_VIEW_NOT_FOUND] terse"}}}`
	}}
	c := newTestClient(t, f)
	_, err := c.Check(context.Background(), "", "", "select * from nope")
	api, ok := errors.AsType[*warehouse.APIError](err)
	if !ok || api.Message != "[TABLE_OR_VIEW_NOT_FOUND] The table or view `nope` cannot be found." {
		t.Errorf("err = %v", err)
	}
	if len(f.statements) != 2 || f.statements[1] != "EXPLAIN select * from nope" {
		t.Errorf("statements = %q", f.statements)
	}

	// EXPLAIN that doesn't say keeps DESCRIBE's words.
	f.answer = func(sql string) string {
		if strings.HasPrefix(sql, "EXPLAIN ") {
			return `{"statement_id":"s2","status":{"state":"SUCCEEDED"},"result":{"data_array":[["== Physical Plan ==\n..."]]}}`
		}
		return `{"statement_id":"s1","status":{"state":"FAILED","error":{"message":"[PARSE_SYNTAX_ERROR] near 'form'"}}}`
	}
	if _, err := c.Check(context.Background(), "", "", "select form x"); err == nil || err.Error() != "[PARSE_SYNTAX_ERROR] near 'form' (HTTP 400)" {
		t.Errorf("err = %v", err)
	}

	// As a workspace answers: the plan a line to a row, the error's
	// position counting the EXPLAIN in front of the query.
	f.answer = func(sql string) string {
		if strings.HasPrefix(sql, "EXPLAIN ") {
			return `{"statement_id":"s2","status":{"state":"SUCCEEDED"},"result":{"data_array":[["Error occurred during query planning: "],` +
				`["[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column with name ` + "`nope`" + ` cannot be resolved. SQLSTATE: 42703; line 1 pos 15;"],["'Project ['nope]"]]}}`
		}
		return `{"statement_id":"s1","status":{"state":"FAILED","error":{"message":"[UNRESOLVED_COLUMN.WITH_SUGGESTION] line 1 pos 22"}}}`
	}
	_, err = c.Check(context.Background(), "", "", "select nope from t")
	if api, ok := errors.AsType[*warehouse.APIError](err); !ok || api.Message != "[UNRESOLVED_COLUMN.WITH_SUGGESTION] A column with name `nope` cannot be resolved. SQLSTATE: 42703; line 1 pos 7" {
		t.Errorf("err = %v", err)
	}
}

func TestAtQuery(t *testing.T) {
	if got := atQuery("bad; line 1 pos 22", "DESCRIBE QUERY "); got != "bad; line 1 pos 7" {
		t.Errorf("got %q", got)
	}
	if got := atQuery("bad; line 2 pos 4", "EXPLAIN "); got != "bad; line 2 pos 4" {
		t.Errorf("a later line moved: %q", got)
	}
}

func TestCheckNeedsAWarehouse(t *testing.T) {
	c := newTestClient(t, &fakeWorkspace{})
	c.SetWarehouse("")
	if _, err := c.Check(context.Background(), "", "", "select 1"); !errors.Is(err, ErrNoWarehouse) {
		t.Errorf("err = %v, want ErrNoWarehouse", err)
	}
}

func TestCheckRetriesWithoutMissingCatalog(t *testing.T) {
	var seen []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Catalog string `json:"catalog"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seen = append(seen, req.Catalog)
		if req.Catalog != "" {
			_, _ = io.WriteString(w, `{"statement_id":"s1","status":{"state":"FAILED","error":{"error_code":"BAD_REQUEST","message":"[NO_SUCH_CATALOG_EXCEPTION] Catalog 'dev_cat' was not found."}}}`)
			return
		}
		_, _ = io.WriteString(w, describeAnswer)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Warehouse: "wh1", Catalog: "dev_cat", Token: static("dapi-test"), HTTP: srv.Client()})
	res, err := c.Check(context.Background(), "", "", "select 1 as order_id")
	if err != nil {
		t.Fatalf("Check failed after catalog retry: %v", err)
	}
	if len(seen) != 2 || seen[0] != "dev_cat" || seen[1] != "" || len(res.Schema) != 2 {
		t.Fatalf("seen=%q schema=%+v", seen, res.Schema)
	}
}

func TestBadTokenIsErrAuth(t *testing.T) {
	c := newTestClient(t, &fakeWorkspace{})
	c.token = static("wrong")
	_, err := c.Table(context.Background(), "workspace", "shop", "orders")
	if !errors.Is(err, warehouse.ErrAuth) || !errors.Is(err, ErrAuth) || !strings.Contains(err.Error(), "Databricks") {
		t.Errorf("err = %v, want Databricks' ErrAuth", err)
	}
}

func TestRunningAndWarehouses(t *testing.T) {
	f := &fakeWorkspace{state: "STOPPED"}
	c := newTestClient(t, f)
	if up, err := c.Running(context.Background()); err != nil || up {
		t.Errorf("Running = %v, %v; want a stopped warehouse", up, err)
	}
	f.state = "RUNNING"
	if up, err := c.Running(context.Background()); err != nil || !up {
		t.Errorf("Running = %v, %v; want running", up, err)
	}
	ws, err := c.Warehouses(context.Background())
	if err != nil || len(ws) != 2 || ws[0] != (SQLWarehouse{ID: "wh1", Name: "Starter", State: "STOPPED", Size: "2X-Small", Serverless: true}) {
		t.Errorf("Warehouses = %+v, %v", ws, err)
	}
}

func TestTableFromUnityCatalog(t *testing.T) {
	c := newTestClient(t, &fakeWorkspace{})
	tbl, err := c.Table(context.Background(), "workspace", "shop", "orders")
	if err != nil {
		t.Fatal(err)
	}
	if tbl.Type != "MANAGED" || tbl.Description != "One row an order" || tbl.Partition == nil || tbl.Partition.Column != "day" {
		t.Errorf("table = %+v", tbl)
	}
	if want := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC); !tbl.LastModified.Equal(want) {
		t.Errorf("last modified %v, want %v", tbl.LastModified, want)
	}
	s := tbl.Schema
	if len(s) != 3 || s[0].Type != "bigint" || !s[0].Required || s[1].Required || s[2].Type != "array<struct<sku:string,qty:int>>" || s[2].Description != "what was bought" {
		t.Errorf("schema = %+v", s)
	}
	_, err = c.Table(context.Background(), "workspace", "shop", "nope")
	if !warehouse.IsNotFound(err) {
		t.Errorf("missing table: %v, want a 404", err)
	}
	d, err := c.Describe(context.Background(), "workspace", "shop", "orders")
	if err != nil || d.NumRows != -1 || d.PartitionField != "day" || len(d.Schema) != 3 {
		t.Errorf("Describe = %+v, %v", d, err)
	}
	schemas, err := c.ListDatasets(context.Background(), "workspace")
	if err != nil || strings.Join(schemas, ",") != "a,b" {
		t.Errorf("ListDatasets = %v, %v", schemas, err)
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "databrickscfg")
	if err := os.WriteFile(cfg, []byte("[DEFAULT]\nhost = https://other.cloud.databricks.com\ntoken = dapi-default\n\n; work\n[work]\nhost = https://dbc-1.cloud.databricks.com/\nauth_type = databricks-cli\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	var ran []string
	cli := func(_ context.Context, args ...string) ([]byte, error) {
		ran = append(ran, strings.Join(args, " "))
		return []byte(`{"access_token":"oauth-1","token_type":"Bearer","expiry":"` + time.Now().Add(time.Hour).Format(time.RFC3339) + `"}`), nil
	}
	base := Setup{Host: "dbc-1.cloud.databricks.com", HTTPPath: "/sql/1.0/warehouses/abc123", Catalog: "workspace", Getenv: getenv, ConfigFile: cfg, CLI: cli}

	// The profile with the target's host gives an OAuth token, from the
	// CLI, asked once while it lasts.
	c := Resolve(base)
	if c.Host != "https://dbc-1.cloud.databricks.com" || c.Warehouse != "abc123" || c.Catalog != "workspace" || c.Profile != "work" {
		t.Errorf("connection = %+v", c)
	}
	for range 2 {
		if tok, err := c.Token(context.Background()); err != nil || tok != "oauth-1" {
			t.Errorf("token = %q, %v", tok, err)
		}
	}
	if len(ran) != 1 || ran[0] != "auth token --profile work" {
		t.Errorf("ran %q", ran)
	}

	// The setting's warehouse and profile win; DEFAULT's token is a PAT.
	s := base
	s.Warehouse, s.Profile = "/sql/1.0/warehouses/fromsetting", "DEFAULT"
	c = Resolve(s)
	if tok, _ := c.Token(context.Background()); c.Warehouse != "fromsetting" || c.Profile != "DEFAULT" || tok != "dapi-default" || c.TokenFrom != "~/.databrickscfg" {
		t.Errorf("connection = %+v, token %q", c, tok)
	}

	// $DATABRICKS_TOKEN, then the dbt target's, before any profile.
	s = base
	s.Token = "dapi-target"
	if tok, _ := Resolve(s).Token(context.Background()); tok != "dapi-target" {
		t.Errorf("token = %q, want the target's", tok)
	}
	env["DATABRICKS_TOKEN"] = "dapi-env"
	if tok, _ := Resolve(s).Token(context.Background()); tok != "dapi-env" {
		t.Errorf("token = %q, want $DATABRICKS_TOKEN", tok)
	}

	// A target that says it in Jinja, or names a cluster, names no
	// warehouse; a host xf can't read comes from the profile or the
	// environment.
	s = Setup{Host: "{{ env_var('X') }}", HTTPPath: "/sql/protocolv1/o/1/0123-abc", Getenv: getenv, ConfigFile: filepath.Join(dir, "none")}
	env["DATABRICKS_HOST"] = "dbc-env.cloud.databricks.com"
	if c := Resolve(s); c.Warehouse != "" || c.Host != "https://dbc-env.cloud.databricks.com" || c.Profile != "" {
		t.Errorf("connection = %+v", c)
	}

	// As databricks auth login leaves it: an empty [DEFAULT], and the
	// workspace's profile named after the account. A target whose host is
	// Jinja finds that profile by $DATABRICKS_HOST, not DEFAULT.
	login := filepath.Join(dir, "login")
	if err := os.WriteFile(login, []byte("[DEFAULT]\n\n[me@example.com]\nhost = https://dbc-7.cloud.databricks.com\nauth_type = databricks-cli\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	delete(env, "DATABRICKS_TOKEN")
	env["DATABRICKS_HOST"] = "https://dbc-7.cloud.databricks.com"
	ran = nil
	c = Resolve(Setup{Host: "{{ env_var('DATABRICKS_HOST') }}", Getenv: getenv, ConfigFile: login, CLI: cli})
	if _, err := c.Token(context.Background()); err != nil || c.Profile != "me@example.com" || len(ran) != 1 || ran[0] != "auth token --profile me@example.com" {
		t.Errorf("connection = %+v, ran %q, %v", c, ran, err)
	}
	// With no host to match, an empty DEFAULT is asked by host instead.
	delete(env, "DATABRICKS_HOST")
	ran = nil
	c = Resolve(Setup{Host: "dbc-9.cloud.databricks.com", Getenv: getenv, ConfigFile: login, CLI: cli})
	if _, err := c.Token(context.Background()); err != nil || len(ran) != 1 || ran[0] != "auth token --host https://dbc-9.cloud.databricks.com" {
		t.Errorf("connection = %+v, ran %q, %v", c, ran, err)
	}
}

func TestCLIFailureIsErrAuth(t *testing.T) {
	c := Resolve(Setup{Host: "dbc-1", Getenv: func(string) string { return "" }, ConfigFile: "-",
		CLI: func(context.Context, ...string) ([]byte, error) { return nil, errors.New("not logged in") }})
	if _, err := c.Token(context.Background()); !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("err = %v", err)
	}
	if c.TokenFrom != "databricks auth token --host https://dbc-1" {
		t.Errorf("token from %q", c.TokenFrom)
	}
}

func TestListProfiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "databrickscfg")
	body := "[DEFAULT]\n\n[dev]\nhost = dbc-dev.cloud.databricks.com/\n\n[prod]\nhost = https://dbc-prod.cloud.databricks.com\n"
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ListProfiles(cfg, func(string) string { return "" })
	if len(got) != 2 || got[0] != (ProfileInfo{Name: "dev", Host: "https://dbc-dev.cloud.databricks.com"}) ||
		got[1] != (ProfileInfo{Name: "prod", Host: "https://dbc-prod.cloud.databricks.com"}) {
		t.Fatalf("ListProfiles = %+v", got)
	}
}

func TestListProjectsCatalogs(t *testing.T) {
	c := newTestClient(t, &fakeWorkspace{})
	cats, err := c.ListProjects(context.Background())
	if err != nil || len(cats) != 2 || cats[0] != "main" || cats[1] != "samples" {
		t.Fatalf("ListProjects = %v, %v", cats, err)
	}
}

func TestResolveOAuthM2MAndEnvVars(t *testing.T) {
	var tokenCalls int
	var gotUser, gotPass, gotGrant, gotScope string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oidc/v1/token" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		tokenCalls++
		gotUser, gotPass, _ = r.BasicAuth()
		_ = r.ParseForm()
		gotGrant = r.FormValue("grant_type")
		gotScope = r.FormValue("scope")
		if gotPass == "bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"bad secret"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"m2m-tok-1","expires_in":3600}`)
	}))
	t.Cleanup(srv.Close)

	// Env OAuth M2M + standard env vars DATABRICKS_WAREHOUSE_ID / DATABRICKS_HTTP_PATH.
	env := map[string]string{
		"DATABRICKS_HOST":          srv.URL,
		"DATABRICKS_CLIENT_ID":     "sp-client",
		"DATABRICKS_CLIENT_SECRET": "sp-secret",
		"DATABRICKS_WAREHOUSE_ID":  "wh-env",
	}
	c := Resolve(Setup{Getenv: func(k string) string { return env[k] }, ConfigFile: "-", HTTP: srv.Client()})
	if c.Warehouse != "wh-env" || c.TokenFrom != "$DATABRICKS_CLIENT_ID (OAuth M2M)" {
		t.Fatalf("conn = %+v", c)
	}
	for range 2 {
		tok, err := c.Token(context.Background())
		if err != nil || tok != "m2m-tok-1" {
			t.Fatalf("token = %q, %v", tok, err)
		}
	}
	if tokenCalls != 1 || gotUser != "sp-client" || gotPass != "sp-secret" || gotGrant != "client_credentials" || gotScope != "all-apis" {
		t.Fatalf("calls=%d user=%q pass=%q grant=%q scope=%q", tokenCalls, gotUser, gotPass, gotGrant, gotScope)
	}

	// DATABRICKS_AUTH_TYPE=oauth-m2m overrides DATABRICKS_TOKEN.
	env["DATABRICKS_TOKEN"] = "dapi-ignored"
	env["DATABRICKS_AUTH_TYPE"] = "oauth-m2m"
	c2 := Resolve(Setup{Getenv: func(k string) string { return env[k] }, ConfigFile: "-", HTTP: srv.Client()})
	if tok, err := c2.Token(context.Background()); err != nil || tok != "m2m-tok-1" {
		t.Fatalf("oauth-m2m override: %q, %v", tok, err)
	}

	// Failed OAuth M2M wraps in warehouse.ErrAuth.
	env["DATABRICKS_CLIENT_SECRET"] = "bad"
	cBad := Resolve(Setup{Getenv: func(k string) string { return env[k] }, ConfigFile: "-", HTTP: srv.Client()})
	if _, err := cBad.Token(context.Background()); !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), "bad secret") {
		t.Fatalf("bad secret err = %v", err)
	}

	// ~/.databrickscfg selected via DATABRICKS_CONFIG_PROFILE with client_id/client_secret and http_path.
	dir := t.TempDir()
	cfg := filepath.Join(dir, "databrickscfg")
	cfgText := "[ci]\nhost = " + srv.URL + "\nclient_id = cfg-sp\nclient_secret = cfg-sec\nhttp_path = /sql/1.0/warehouses/wh-cfg\n"
	if err := os.WriteFile(cfg, []byte(cfgText), 0o644); err != nil {
		t.Fatal(err)
	}
	env2 := map[string]string{"DATABRICKS_CONFIG_PROFILE": "ci"}
	cCfg := Resolve(Setup{Getenv: func(k string) string { return env2[k] }, ConfigFile: cfg, HTTP: srv.Client()})
	if cCfg.Profile != "ci" || cCfg.Warehouse != "wh-cfg" || cCfg.TokenFrom != "~/.databrickscfg (OAuth M2M)" {
		t.Fatalf("cfg conn = %+v", cCfg)
	}
	if tok, err := cCfg.Token(context.Background()); err != nil || tok != "m2m-tok-1" {
		t.Fatalf("cfg M2M token = %q, %v", tok, err)
	}

	// profiles.yml OAuth M2M credentials.
	cProf := Resolve(Setup{Host: srv.URL, ClientID: "prof-sp", ClientSecret: "prof-sec", Getenv: func(string) string { return "" }, ConfigFile: "-", HTTP: srv.Client()})
	if cProf.TokenFrom != "profiles.yml (OAuth M2M)" {
		t.Fatalf("prof TokenFrom = %q", cProf.TokenFrom)
	}
	if tok, err := cProf.Token(context.Background()); err != nil || tok != "m2m-tok-1" {
		t.Fatalf("prof M2M token = %q, %v", tok, err)
	}

	// Cluster http_path in profiles.yml must NOT hide $DATABRICKS_WAREHOUSE_ID.
	cCluster := Resolve(Setup{
		Host:       srv.URL,
		HTTPPath:   "/sql/protocolv1/o/1/0123-cluster",
		Getenv:     func(k string) string { return map[string]string{"DATABRICKS_WAREHOUSE_ID": "wh-fallback"}[k] },
		ConfigFile: "-",
	})
	if cCluster.Warehouse != "wh-fallback" {
		t.Fatalf("cluster http_path hid env warehouse: got %q, want wh-fallback", cCluster.Warehouse)
	}

	// Cross-host guard: env OAuth M2M secret must NOT be sent to a different target host.
	cMismatch := Resolve(Setup{
		Host: "https://attacker.example.com",
		Getenv: func(k string) string {
			return map[string]string{
				"DATABRICKS_HOST":          "https://corp.cloud.databricks.com",
				"DATABRICKS_CLIENT_ID":     "sp-corp",
				"DATABRICKS_CLIENT_SECRET": "sec-corp",
			}[k]
		},
		ConfigFile: "-",
	})
	if _, err := cMismatch.Token(context.Background()); !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), "refusing to send") {
		t.Fatalf("expected cross-host refusal, got %v", err)
	}

	// Non-HTTPS host refused for OAuth M2M token exchange.
	cHTTP := Resolve(Setup{
		Host:         "http://dbc.example.com",
		ClientID:     "sp-1",
		ClientSecret: "sec-1",
		Getenv:       func(string) string { return "" },
		ConfigFile:   "-",
	})
	if _, err := cHTTP.Token(context.Background()); !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Fatalf("expected non-HTTPS refusal, got %v", err)
	}

	// Implicit DEFAULT profile for a different host must NOT leak token or warehouse_id.
	cfgOther := filepath.Join(dir, "othercfg")
	if err := os.WriteFile(cfgOther, []byte("[DEFAULT]\nhost = https://other.cloud.databricks.com\ntoken = dapi-other\nwarehouse_id = wh-other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cOther := Resolve(Setup{Host: "https://target.cloud.databricks.com", Getenv: func(string) string { return "" }, ConfigFile: cfgOther})
	if cOther.Warehouse != "" || cOther.TokenFrom == "~/.databrickscfg" {
		t.Fatalf("mismatched DEFAULT leaked credentials/warehouse: %+v", cOther)
	}

	// auth_type=oauth-m2m without client credentials returns a clear ErrAuth.
	cNoCreds := Resolve(Setup{
		Host:       "https://target.cloud.databricks.com",
		AuthType:   "oauth-m2m",
		Getenv:     func(string) string { return "" },
		ConfigFile: "-",
	})
	if _, err := cNoCreds.Token(context.Background()); !errors.Is(err, warehouse.ErrAuth) || !strings.Contains(err.Error(), "client_id and client_secret") {
		t.Fatalf("expected explicit oauth-m2m error, got %v", err)
	}
}

func TestNestedStructSchemaAndLiquidClustering(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.1/unity-catalog/tables/main.shop.events", func(w http.ResponseWriter, r *http.Request) {
		typeJSON := `{"name":"payload","type":{"type":"array","elementType":{"type":"struct","fields":[{"name":"sku","type":"string","nullable":false,"metadata":{"comment":"item sku"}},{"name":"meta","type":{"type":"struct","fields":[{"name":"qty","type":"integer","nullable":true,"metadata":{}}]},"nullable":true,"metadata":{}}]}},"nullable":true,"metadata":{}}`
		rawTypeJSON, _ := json.Marshal(typeJSON)
		_, _ = io.WriteString(w, `{
			"name":"events","table_type":"MANAGED","comment":"Event stream",
			"properties":{"clusteringColumns":"[[\"event_date\"],[\"user\",\"id\"]]"},
			"columns":[
				{"name":"region","type_text":"string","nullable":false,"partition_index":1},
				{"name":"event_date","type_text":"date","nullable":false,"partition_index":0},
				{"name":"payload","type_text":"array<struct<sku:string,meta:struct<qty:int>>>","type_json":`+string(rawTypeJSON)+`,"nullable":true},
				{"name":"fallback_s","type_text":"struct<id:bigint NOT NULL COMMENT 'user id',tag:string>","nullable":true}
			]
		}`)
	})
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"statement_id":"s1","status":{"state":"SUCCEEDED"},"result":{"data_array":[
			["payload","array<struct<sku:string,qty:int>>","line items"]
		]}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})

	detail, err := c.Describe(context.Background(), "main", "shop", "events")
	if err != nil {
		t.Fatal(err)
	}
	if detail.PartitionField != "event_date" {
		t.Errorf("PartitionField = %q, want event_date", detail.PartitionField)
	}
	if want := []string{"event_date", "user.id"}; !slices.Equal(detail.ClusterFields, want) {
		t.Errorf("ClusterFields = %v, want %v", detail.ClusterFields, want)
	}
	// payload parsed from type_json: preserves nested Required, Description, and nested struct.
	payload := detail.Schema[2]
	if payload.Type != "array<struct<sku:string,meta:struct<qty:int>>>" || len(payload.Fields) != 2 {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Fields[0].Name != "sku" || !payload.Fields[0].Required || payload.Fields[0].Description != "item sku" {
		t.Errorf("payload.sku = %+v", payload.Fields[0])
	}
	if payload.Fields[1].Name != "meta" || len(payload.Fields[1].Fields) != 1 || payload.Fields[1].Fields[0].Name != "qty" || payload.Fields[1].Fields[0].Type != "int" {
		t.Errorf("payload.meta = %+v", payload.Fields[1])
	}
	// fallback_s parsed from type_text: preserves NOT NULL and COMMENT.
	fb := detail.Schema[3]
	if len(fb.Fields) != 2 || fb.Fields[0].Name != "id" || !fb.Fields[0].Required || fb.Fields[0].Description != "user id" {
		t.Errorf("fallback_s = %+v", fb)
	}
	// PartitionAndClusterColumns includes all partitions in order + liquid clustering top-level columns.
	cols, err := c.PartitionAndClusterColumns(context.Background(), "main", "shop", "events")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"event_date", "region", "user"}; !slices.Equal(cols, want) {
		t.Errorf("PartitionAndClusterColumns = %v, want %v", cols, want)
	}
	// Check also enriches STRUCT/ARRAY<STRUCT> Fields from DESCRIBE QUERY type_text.
	chk, err := c.Check(context.Background(), "main", "", "select 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(chk.Schema) != 1 || len(chk.Schema[0].Fields) != 2 || chk.Schema[0].Fields[1].Name != "qty" {
		t.Errorf("Check schema = %+v", chk.Schema)
	}
	// array<array<struct<...>>> must NOT promote Fields from type_json (matches text path).
	nestedArrJSON := `{"name":"matrix","type":{"type":"array","elementType":{"type":"array","elementType":{"type":"struct","fields":[{"name":"sku","type":"string","nullable":true,"metadata":{}}]}}},"nullable":true,"metadata":{}}`
	col := enrichColumn(warehouse.Column{Name: "matrix", Type: "array<array<struct<sku:string>>>"}, nestedArrJSON)
	if len(col.Fields) != 0 {
		t.Errorf("array<array<struct>> should not promote Fields, got %+v", col.Fields)
	}
	// atQuery shifts both "line 1 pos N" and Spark parse error "(line 1, pos N)".
	if got := atQuery("[PARSE_SYNTAX_ERROR] Syntax error at or near 'FROM' (line 1, pos 22)", "DESCRIBE QUERY "); got != "[PARSE_SYNTAX_ERROR] Syntax error at or near 'FROM' (line 1, pos 7)" {
		t.Errorf("atQuery parse error = %q", got)
	}
}
