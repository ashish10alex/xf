package bigquery

import (
	"context"
	"encoding/json"
	"github.com/ashish10alex/xf/internal/warehouse"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGraphExists(t *testing.T) {
	status, path, query := 0, "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Configuration struct {
				DryRun bool                   `json:"dryRun"`
				Query  struct{ Query string } `json:"query"`
			} `json:"configuration"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Configuration.DryRun {
			t.Error("not a dry run")
		}
		path, query = r.URL.Path, req.Configuration.Query.Query
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"message":"m"}}`))
	}))
	defer srv.Close()
	c := newClient(srv.Client(), srv.URL, "")
	for _, tt := range []struct {
		status                 int
		want, fails, forbidden bool
	}{
		{http.StatusOK, true, false, false},
		{http.StatusNotFound, false, false, false},
		{http.StatusForbidden, false, true, true},
		{http.StatusBadRequest, true, false, false},
	} {
		status = tt.status
		ok, err := c.GraphExists(context.Background(), "jobs", "p", "d", "g")
		if ok != tt.want || (err != nil) != tt.fails || warehouse.IsForbidden(err) != tt.forbidden {
			t.Errorf("%d: %v %v", tt.status, ok, err)
		}
	}
	if !strings.Contains(path, "/projects/jobs/") || !strings.Contains(query, "`p.d.g`") {
		t.Errorf("asked %s with %s", path, query)
	}
}

// BigQuery plans a graph whose dataset isn't made yet in the US, where the
// tables it reads may not be.
func TestCheckPlansAGraphWhereItsTablesAre(t *testing.T) {
	var locations []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if !strings.HasSuffix(r.URL.Path, "/projects/p/datasets/raw") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"location":"EU"}`))
			return
		}
		var req struct {
			JobReference  struct{ Location string } `json:"jobReference"`
			Configuration struct {
				Query struct{ Query string } `json:"query"`
			} `json:"configuration"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		locations = append(locations, req.JobReference.Location)
		if req.JobReference.Location == "EU" {
			_, _ = w.Write([]byte(`{"statistics":{"query":{"statementType":"CREATE_PROPERTY_GRAPH"}}}`))
			return
		}
		ds := "raw"
		if strings.Contains(req.Configuration.Query.Query, "gone") {
			ds = "gone"
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"Not found: Dataset p:` + ds + ` was not found in location US"}}`))
	}))
	defer srv.Close()
	c := newClient(srv.Client(), srv.URL, "")
	for _, tt := range []struct {
		location, sql string
		ok            bool
		asked         string
	}{
		{"", "CREATE OR REPLACE PROPERTY GRAPH `p.new.g` NODE TABLES (`p.raw.t` AS T)", true, " EU"},
		{"", "CREATE OR REPLACE PROPERTY GRAPH `p.new.g` NODE TABLES (`p.gone.t` AS T)", false, ""},
		{"US", "CREATE OR REPLACE PROPERTY GRAPH `p.new.g` NODE TABLES (`p.raw.t` AS T)", false, "US"},
		{"", "SELECT * FROM `p.raw.t`", false, ""},
	} {
		locations = nil
		_, err := c.Check(context.Background(), "p", tt.location, tt.sql)
		if (err == nil) != tt.ok || strings.Join(locations, " ") != tt.asked {
			t.Errorf("%s in %q: err %v, asked in %q", tt.sql, tt.location, err, locations)
		}
	}
}

func TestDeferCalls(t *testing.T) {
	var got []string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/tables/there"):
			_, _ = w.Write([]byte(`{"id":"x","type":"VIEW","labels":{"dataform_tools_proxy":"true"},"lastModifiedTime":"1000","view":{"query":"SELECT 1"}}`))
		case strings.HasSuffix(r.URL.Path, "/tables/denied"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"Access Denied"}}`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost:
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &body)
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/tables"):
			_, _ = w.Write([]byte(`{"tables":[{"tableReference":{"tableId":"a"},"type":"VIEW","labels":{"k":"v"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"Not found"}}`))
		}
	}))
	defer srv.Close()
	c := newClient(srv.Client(), srv.URL, "")
	ctx := context.Background()

	if ok, err := c.Exists(ctx, "p", "d", "there", false); !ok || err != nil {
		t.Errorf("there: %v %v", ok, err)
	}
	if ok, err := c.Exists(ctx, "p", "d", "gone", false); ok || err != nil {
		t.Errorf("gone: %v %v", ok, err)
	}
	if _, err := c.Exists(ctx, "p", "d", "denied", false); !warehouse.IsForbidden(err) {
		t.Errorf("denied: %v", err)
	}
	v, err := c.View(ctx, "p", "d", "there")
	if err != nil || v.Labels["dataform_tools_proxy"] != "true" || v.Query != "SELECT 1" || v.LastModified.UnixMilli() != 1000 {
		t.Errorf("view %+v %v", v, err)
	}
	if v, err := c.View(ctx, "p", "d", "gone"); v != nil || err != nil {
		t.Errorf("a missing view is nil: %+v %v", v, err)
	}
	ts, err := c.ListTablesLabelled(ctx, "p", "d")
	if err != nil || len(ts) != 1 || ts[0].Labels["k"] != "v" {
		t.Errorf("tables %+v %v", ts, err)
	}
	if err := c.CreateView(ctx, warehouse.ViewSpec{Project: "p", Dataset: "d", Table: "t", Query: "SELECT 2", Labels: map[string]string{"l": "true"}}); err != nil {
		t.Fatal(err)
	}
	if body["view"].(map[string]any)["useLegacySql"] != false || body["tableReference"].(map[string]any)["tableId"] != "t" {
		t.Errorf("create body %v", body)
	}
	if err := c.DeleteTable(ctx, "p", "d", "t"); err != nil {
		t.Errorf("a 204 delete is no error: %v", err)
	}
}
