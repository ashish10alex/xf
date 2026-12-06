package databricks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// historyWorkspace answers Query History in two pages: dbt's runs of
// main.shop.orders with the prod and dev targets, the describe dbt runs
// after a build, an older prod build, and a query with no dbt comment.
func historyWorkspace(t *testing.T) (*Client, *[]string) {
	t.Helper()
	var asked []string
	day := time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC).UnixMilli()
	comment := func(target, node string) string {
		return `/* {"app": "dbt", "dbt_version": "1.9.0", "profile_name": "shop", "target_name": "` + target + `", "node_id": "` + node + `"} */` + "\n"
	}
	q := func(id, typ, text string, start, dur, read int64) string {
		out, _ := json.Marshal(map[string]any{"query_id": id, "status": "FINISHED", "statement_type": typ, "warehouse_id": "wh1",
			"query_start_time_ms": start, "duration": dur, "rows_produced": 5, "query_text": text,
			"metrics": map[string]any{"read_bytes": read, "rows_read_count": read / 100, "rows_produced_count": 1200}})
		return string(out)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.0/sql/history/queries", func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); len(body) > 0 {
			t.Errorf("GET /api/2.0/sql/history/queries must not send a request body, got %q", body)
		}
		asked = append(asked, r.URL.RawQuery)
		if r.URL.Query().Get("page_token") == "" {
			if r.URL.Query().Get("filter_by.query_start_time_range.start_time_ms") == "" || r.URL.Query().Get("include_metrics") != "true" {
				t.Errorf("first page asked %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"res":[`+
				q("d1", "DESCRIBE", comment("prod", "model.shop.orders")+"describe table extended main.shop.orders", day+60_000, 300, 0)+","+
				q("b2", "CREATE", comment("prod", "model.shop.orders")+"create or replace table main.shop.orders as select 1", day, 151_000, 4<<30)+","+
				q("dev", "CREATE", comment("dev", "model.shop.orders")+"create or replace table dev.shop.orders as select 1", day+120_000, 9_000, 1<<20)+","+
				q("x", "SELECT", "select 1", day, 10, 0)+
				`],"next_page_token":"p2","has_next_page":true}`)
			return
		}
		_, _ = io.WriteString(w, `{"res":[`+
			q("b1", "", comment("prod", "model.shop.orders")+"create or replace table main.shop.orders as select 0", day-86_400_000, 90_000, 2<<30)+
			`],"has_next_page":false}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"warehouses":[{"id":"wh1","name":"Prod jobs","state":"STOPPED"}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(Config{Host: srv.URL, Token: static("dapi-test"), HTTP: srv.Client()}), &asked
}

func TestDbtRunsFromQueryHistory(t *testing.T) {
	c, asked := historyWorkspace(t)
	h, err := c.DbtRuns(context.Background(), time.Now().AddDate(0, 0, -HistoryDays), "prod")
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 2 || h.Queries != 5 || h.Dbt != 4 || h.Targets["prod"] != 3 || h.Targets["dev"] != 1 || h.Truncated {
		t.Errorf("read %d pages, %+v", len(*asked), h)
	}
	r, ok := h.Runs["model.shop.orders"]
	if !ok || r.QueryID != "b2" || r.Target != "prod" || r.Warehouse != "Prod jobs" || r.Duration != 151*time.Second ||
		r.ReadBytes != 4<<30 || r.ProducedRows != 1200 || r.StatementType != "CREATE" {
		t.Errorf("run = %+v; want the latest prod build, not its describe, nor dev's", r)
	}
	if h, _ := c.DbtRuns(context.Background(), time.Now(), "staging"); len(h.Runs) != 0 || h.Dbt != 4 {
		t.Errorf("another target found %+v", h.Runs)
	}
}

func TestDbtRunsForBurstGroupingMetadataAndEarlyExit(t *testing.T) {
	pages := 0
	day := time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC).UnixMilli()
	comment := `/* {"app": "dbt", "target_name": "prod", "node_id": "model.shop.orders"} */` + "\n"
	q := func(id, typ string, start, dur, read int64) string {
		out, _ := json.Marshal(map[string]any{
			"query_id": id, "status": "FINISHED", "statement_type": typ, "warehouse_id": "wh1",
			"query_start_time_ms": start, "duration": dur, "query_text": comment + typ,
			"metrics": map[string]any{"read_bytes": read, "rows_read_count": read / 10},
		})
		return string(out)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.0/sql/history/queries", func(w http.ResponseWriter, r *http.Request) {
		pages++
		if pages > 1 {
			t.Errorf("expected early exit after page 1 once %d bursts found, got page %d", minRunsForEarlyExit, pages)
		}
		// 5 distinct runs: latest run is a 2-statement burst (CREATE TEMP + MERGE 20s apart).
		_, _ = io.WriteString(w, `{"res":[`+
			q("m5", "MERGE", day+20_000, 10_000, 1<<30)+","+
			q("c5", "CREATE", day, 40_000, 3<<30)+","+
			q("r4", "MERGE", day-1*86_400_000, 30_000, 2<<30)+","+
			q("r3", "MERGE", day-2*86_400_000, 30_000, 2<<30)+","+
			q("r2", "MERGE", day-3*86_400_000, 20_000, 1<<30)+","+
			q("r1", "MERGE", day-4*86_400_000, 20_000, 1<<30)+
			`],"next_page_token":"p2","has_next_page":true}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"warehouses":[{"id":"wh1","name":"Prod jobs","state":"RUNNING","cluster_size":"Medium","enable_serverless_compute":true}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Token: static("dapi-test"), HTTP: srv.Client()})

	h, err := c.DbtRunsFor(context.Background(), time.Now().AddDate(0, 0, -30), "prod", []string{"model.shop.orders"})
	if err != nil {
		t.Fatal(err)
	}
	if pages != 1 || h.Truncated {
		t.Fatalf("pages=%d truncated=%v, want 1 and false", pages, h.Truncated)
	}
	run := h.Runs["model.shop.orders"]
	if run.StatementCount != 2 || run.QueryID != "c5" || run.ReadBytes != 4<<30 || run.Duration != 50*time.Second {
		t.Fatalf("burst run = %+v", run)
	}
	if run.Warehouse != "Prod jobs" || run.WarehouseSize != "Medium" || !run.Serverless {
		t.Fatalf("warehouse metadata = %+v", run)
	}
	if !h.Sampled || run.RunCount != 5 || run.MedianReadBytes != 2<<30 || run.MedianDuration != 30*time.Second {
		t.Fatalf("sampled=%v cadence/medians = %+v", h.Sampled, run)
	}
}

func TestDbtRunsIncludesRefreshStatements(t *testing.T) {
	day := time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC).UnixMilli()
	comment := `/* {"app": "dbt", "target_name": "prod", "node_id": "model.shop.mv_orders"} */` + "\n"
	metaComment := `/* {"app": "dbt", "target_name": "prod", "node_id": "model.shop.meta_only"} */` + "\n"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.0/sql/history/queries", func(w http.ResponseWriter, r *http.Request) {
		if body, _ := io.ReadAll(r.Body); len(body) > 0 {
			t.Errorf("unexpected GET body: %q", body)
		}
		out, _ := json.Marshal(map[string]any{
			"res": []map[string]any{
				{
					"query_id": "ref1", "status": "FINISHED", "statement_type": "REFRESH", "warehouse_id": "wh1",
					"query_start_time_ms": day, "duration": 12_000, "query_text": comment + "REFRESH MATERIALIZED VIEW main.shop.mv_orders",
					"metrics": map[string]any{"read_bytes": 512 << 20, "rows_read_count": 1000},
				},
				{
					"query_id": "ref2", "status": "FINISHED", "statement_type": "REFRESH", "warehouse_id": "wh1",
					"query_start_time_ms": day, "duration": 100, "query_text": metaComment + "REFRESH TABLE main.shop.meta_only",
					"metrics": map[string]any{"read_bytes": 0, "rows_read_count": 0},
				},
			},
			"has_next_page": false,
		})
		_, _ = w.Write(out)
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"warehouses":[{"id":"wh1","name":"Prod","state":"RUNNING"}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Token: static("dapi-test"), HTTP: srv.Client()})
	h, err := c.DbtRuns(context.Background(), time.Now().AddDate(0, 0, -HistoryDays), "prod")
	if err != nil {
		t.Fatal(err)
	}
	r, ok := h.Runs["model.shop.mv_orders"]
	if !ok || r.QueryID != "ref1" || r.StatementType != "REFRESH" || r.ReadBytes != 512<<20 {
		t.Fatalf("refresh run = %+v, ok=%v", r, ok)
	}
	if _, ok := h.Runs["model.shop.meta_only"]; ok {
		t.Errorf("metadata REFRESH TABLE should not be counted as a build run")
	}
}

func TestDbtRunsFromSystemTablesAndFallback(t *testing.T) {
	day := time.Date(2026, 11, 17, 6, 0, 0, 0, time.UTC).UnixMilli()
	comment := `/* {"app": "dbt", "target_name": "prod", "node_id": "model.shop.orders"} */` + "\n"
	failSys := false
	var gotSQL string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Statement string `json:"statement"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotSQL = req.Statement
		if failSys {
			_, _ = io.WriteString(w, `{"statement_id":"s1","status":{"state":"FAILED","error":{"message":"INSUFFICIENT_PERMISSIONS on system.query.history"}}}`)
			return
		}
		// Multi-chunk result (chunk 0 inline + chunk 1 via /result/chunks/1).
		out, _ := json.Marshal(map[string]any{
			"statement_id": "s1",
			"status":       map[string]any{"state": "SUCCEEDED"},
			"manifest":     map[string]any{"total_chunk_count": 2, "total_row_count": 2},
			"result": map[string]any{
				"chunk_index": 0,
				"data_array": [][]any{{
					"q-sys-1", "MERGE", comment + "MERGE INTO main.shop.orders", "svc", "wh1",
					"1794895200000", "25000", "2147483648", "50000", "100",
				}},
			},
		})
		_, _ = w.Write(out)
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/s1/result/chunks/1", func(w http.ResponseWriter, r *http.Request) {
		otherComment := `/* {"app": "dbt", "target_name": "prod", "node_id": "model.shop.customers"} */` + "\n"
		out, _ := json.Marshal(map[string]any{
			"chunk_index": 1,
			"data_array": [][]any{{
				"q-sys-2", "CREATE", otherComment + "CREATE OR REPLACE TABLE main.shop.customers AS SELECT 1", "svc", "wh1",
				"1794895200000", "10000", "1048576", "100", "50",
			}},
		})
		_, _ = w.Write(out)
	})
	mux.HandleFunc("GET /api/2.0/sql/warehouses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Databricks-Org-Id", "987654321")
		_, _ = io.WriteString(w, `{"warehouses":[{"id":"wh1","name":"Prod SQL","state":"RUNNING","cluster_size":"Small","enable_serverless_compute":true}]}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/history/queries", func(w http.ResponseWriter, r *http.Request) {
		out, _ := json.Marshal(map[string]any{
			"res": []map[string]any{{
				"query_id": "q-rest-1", "status": "FINISHED", "statement_type": "CREATE", "warehouse_id": "wh1",
				"query_start_time_ms": day, "duration": 5000, "query_text": comment + "CREATE OR REPLACE TABLE main.shop.orders AS SELECT 1",
				"metrics": map[string]any{"read_bytes": 1024},
			}},
			"has_next_page": false,
		})
		_, _ = w.Write(out)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})

	h, err := c.DbtRunsFromSystemTables(context.Background(), time.Now().AddDate(0, 0, -30), "prod", []string{"model.shop.orders", "model.shop.customers"})
	if err != nil {
		t.Fatal(err)
	}
	if h.UsedWarehouse != "Prod SQL" || h.FallbackWarning != "" {
		t.Fatalf("UsedWarehouse=%q FallbackWarning=%q", h.UsedWarehouse, h.FallbackWarning)
	}
	if !strings.Contains(gotSQL, "CAST(workspace_id AS STRING) = '987654321'") {
		t.Errorf("system.query.history query missing workspace_id filter:\n%s", gotSQL)
	}
	if r := h.Runs["model.shop.orders"]; r.QueryID != "q-sys-1" || r.ReadBytes != 2<<30 || r.Duration != 25*time.Second || !r.Serverless {
		t.Fatalf("system run = %+v (sql=%s)", r, gotSQL)
	}
	if r2 := h.Runs["model.shop.customers"]; r2.QueryID != "q-sys-2" || r2.ReadBytes != 1<<20 {
		t.Fatalf("second chunk run missing: %+v", r2)
	}

	// Fallback to REST when system.query.history fails (still records UsedWarehouse).
	failSys = true
	h2, err := c.DbtRunsFromSystemTables(context.Background(), time.Now().AddDate(0, 0, -30), "prod", []string{"model.shop.orders"})
	if err != nil {
		t.Fatal(err)
	}
	if h2.FallbackWarning == "" || h2.UsedWarehouse != "Prod SQL" || h2.Runs["model.shop.orders"].QueryID != "q-rest-1" {
		t.Fatalf("fallback history = %+v", h2)
	}
}
