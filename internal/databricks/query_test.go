package databricks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// queryWorkspace is a workspace that runs one query: PENDING for a poll
// while its SQL warehouse starts, then three rows in two chunks, the first
// in a result file behind a presigned link and the second inline.
type queryWorkspace struct {
	mu        sync.Mutex
	submitted map[string]any
	polls     int
	state     string // the state after the first poll
	cancelled bool
	fileReads int
}

func (q *queryWorkspace) serve(t *testing.T) (*Client, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		q.submitted = nil
		_ = json.NewDecoder(r.Body).Decode(&q.submitted)
		q.mu.Unlock()
		_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"PENDING"}}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/q1", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		q.polls++
		first, state := q.polls == 1, q.state
		q.mu.Unlock()
		switch {
		case first:
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"PENDING"}}`)
		case state == "FAILED":
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"FAILED","error":{"error_code":"BAD_REQUEST","message":"[TABLE_OR_VIEW_NOT_FOUND] The table nope cannot be found."}}}`)
		case state != "SUCCEEDED":
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"`+state+`"}}`)
		default:
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"SUCCEEDED"},
				"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"id","type_text":"BIGINT"},{"name":"name","type_text":"STRING"}]},
					"total_chunk_count":2,"total_row_count":3},
				"result":{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/0","http_headers":{"x-ms-blob-type":"BlockBlob"}}]}}`)
		}
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/q1/result/chunks/{n}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("n") == "0" {
			_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/0","http_headers":{"x-ms-blob-type":"BlockBlob"}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"chunk_index":1,"data_array":[["3",null]]}`)
	})
	mux.HandleFunc("POST /api/2.0/sql/statements/q1/cancel", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		q.cancelled = true
		q.mu.Unlock()
		_, _ = io.WriteString(w, `{}`)
	})
	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("the workspace's token went to a presigned link")
		}
		if r.Header.Get("x-ms-blob-type") != "BlockBlob" {
			t.Errorf("the link's headers weren't sent")
		}
		q.mu.Lock()
		q.fileReads++
		q.mu.Unlock()
		_, _ = io.WriteString(w, `[["1","ada"],["2","grace"]]`)
	})
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/files/") {
			files.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer dapi-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return New(Config{Host: srv.URL, Warehouse: "wh1", Catalog: "workspace", Schema: "shop", Token: static("dapi-test"), HTTP: srv.Client()}), srv
}

// A query is submitted without waiting, polled to its end, and its rows
// paged a chunk at a time: from a result file, then inline.
func TestQueryPagesItsResult(t *testing.T) {
	q := &queryWorkspace{state: "SUCCEEDED"}
	c, _ := q.serve(t)
	ctx := context.Background()
	ref, err := c.StartQuery(ctx, warehouse.QueryOptions{SQL: "select * from people where name = :f0", Params: map[string]string{"f0": "ada"}})
	if err != nil {
		t.Fatal(err)
	}
	if ref.ID != "q1" || ref.Project != "workspace" {
		t.Errorf("ref = %+v", ref)
	}
	sub := q.submitted
	if sub["disposition"] != "EXTERNAL_LINKS" || sub["wait_timeout"] != "0s" || sub["catalog"] != "workspace" || sub["schema"] != "shop" || sub["warehouse_id"] != "wh1" {
		t.Errorf("submitted %v", sub)
	}
	if p, _ := json.Marshal(sub["parameters"]); string(p) != `[{"name":"f0","type":"STRING","value":"ada"}]` {
		t.Errorf("parameters = %s", p)
	}
	st, err := c.QueryJob(ctx, ref)
	if err != nil || st.State != "PENDING" || st.StatementType != "SELECT" || st.Started.IsZero() {
		t.Fatalf("first poll: %+v, %v", st, err)
	}
	if st, _ = c.QueryJob(ctx, ref); st.State != "DONE" || st.Error != "" || st.Ended.IsZero() || st.DMLRows != -1 {
		t.Fatalf("second poll: %+v", st)
	}
	page, err := c.Rows(ctx, ref, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Schema) != 2 || page.Schema[0].Type != "BIGINT" || len(page.Rows) != 1 || page.Rows[0][1] != "ada" || page.NextToken != "0:1" {
		t.Fatalf("first page = %+v", page)
	}
	if page, err = c.Rows(ctx, ref, page.NextToken, 500); err != nil || len(page.Rows) != 1 || page.Rows[0][0] != "2" || page.NextToken != "1:0" {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	if page, err = c.Rows(ctx, ref, page.NextToken, 500); err != nil || len(page.Rows) != 1 || page.Rows[0][0] != "3" || page.Rows[0][1] != nil || page.NextToken != "" {
		t.Fatalf("last page = %+v, %v", page, err)
	}
	if q.fileReads != 1 {
		t.Errorf("the result file was read %d times, want once", q.fileReads)
	}
}

func TestQueryFails(t *testing.T) {
	q := &queryWorkspace{state: "FAILED"}
	c, _ := q.serve(t)
	ctx := context.Background()
	ref, _ := c.StartQuery(ctx, warehouse.QueryOptions{SQL: "insert into nope values (1)"})
	_, _ = c.QueryJob(ctx, ref)
	st, err := c.QueryJob(ctx, ref)
	if err != nil || st.State != "DONE" || !strings.Contains(st.Error, "TABLE_OR_VIEW_NOT_FOUND") || st.StatementType != "INSERT" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if _, err := c.Rows(ctx, ref, "", 10); err == nil {
		t.Error("a failed query had rows")
	}
}

func TestQueryCancelled(t *testing.T) {
	q := &queryWorkspace{state: "CANCELED"}
	c, _ := q.serve(t)
	ctx := context.Background()
	ref, _ := c.StartQuery(ctx, warehouse.QueryOptions{SQL: "select 1"})
	if err := c.CancelQuery(ctx, ref); err != nil || !q.cancelled {
		t.Fatalf("cancel: %v, %v", err, q.cancelled)
	}
	_, _ = c.QueryJob(ctx, ref)
	if st, _ := c.QueryJob(ctx, ref); !st.Cancelled || st.State != "DONE" {
		t.Errorf("status = %+v", st)
	}
}

func TestQueryResultGone(t *testing.T) {
	q := &queryWorkspace{state: "CLOSED"}
	c, _ := q.serve(t)
	ctx := context.Background()
	ref := warehouse.JobRef{Project: "workspace", ID: "q1"}
	_, _ = c.QueryJob(ctx, ref)
	if _, err := c.Rows(ctx, ref, "", 10); !errors.Is(err, ErrResultGone) {
		t.Errorf("rows of a closed statement: %v", err)
	}
}

func TestQueryNeedsAWarehouse(t *testing.T) {
	c := New(Config{Host: "https://x", Token: static("t")})
	if _, err := c.StartQuery(context.Background(), warehouse.QueryOptions{SQL: "select 1"}); !errors.Is(err, warehouse.ErrNoWarehouse) {
		t.Errorf("err = %v", err)
	}
}

func TestQueryRefreshesExpiredPresignedLink(t *testing.T) {
	var chunkCalls, linkCalls int
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.0/sql/statements/q1", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"SUCCEEDED"},
			"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"id","type_text":"BIGINT"}]},"total_chunk_count":1,"total_row_count":1}}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/q1/result/chunks/0", func(w http.ResponseWriter, r *http.Request) {
		chunkCalls++
		if chunkCalls == 1 {
			_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/expired"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/fresh"}]}`)
	})
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files/expired" {
			linkCalls++
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "Signature expired")
			return
		}
		if r.URL.Path == "/files/fresh" {
			linkCalls++
			_, _ = io.WriteString(w, `[["42"]]`)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})
	page, err := c.Rows(context.Background(), warehouse.JobRef{ID: "q1"}, "", 10)
	if err != nil {
		t.Fatalf("Rows failed after expired link: %v", err)
	}
	if chunkCalls != 2 || linkCalls != 2 || len(page.Rows) != 1 || page.Rows[0][0] != "42" {
		t.Fatalf("chunkCalls=%d linkCalls=%d rows=%v", chunkCalls, linkCalls, page.Rows)
	}
}

func TestQueryPresignedEdgeCases(t *testing.T) {
	t.Run("GCS 400 ExpiredToken refreshes once", func(t *testing.T) {
		var chunkCalls int
		var srv *httptest.Server
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/2.0/sql/statements/q1", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"SUCCEEDED"},
				"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"id","type_text":"BIGINT"}]},"total_chunk_count":1,"total_row_count":1}}`)
		})
		mux.HandleFunc("GET /api/2.0/sql/statements/q1/result/chunks/0", func(w http.ResponseWriter, r *http.Request) {
			chunkCalls++
			if chunkCalls == 1 {
				_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/expired"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/fresh"}]}`)
		})
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/files/expired":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `<Error><Code>ExpiredToken</Code><Message>Request has expired</Message></Error>`)
			case "/files/fresh":
				_, _ = io.WriteString(w, `[["7"]]`)
			default:
				mux.ServeHTTP(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})
		page, err := c.Rows(context.Background(), warehouse.JobRef{ID: "q1"}, "", 10)
		if err != nil || chunkCalls != 2 || len(page.Rows) != 1 || page.Rows[0][0] != "7" {
			t.Fatalf("chunkCalls=%d err=%v page=%+v", chunkCalls, err, page)
		}
	})

	t.Run("second expiry returns ErrResultGone", func(t *testing.T) {
		var chunkCalls int
		var srv *httptest.Server
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/2.0/sql/statements/q1", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"SUCCEEDED"},
				"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"id","type_text":"BIGINT"}]},"total_chunk_count":1,"total_row_count":1}}`)
		})
		mux.HandleFunc("GET /api/2.0/sql/statements/q1/result/chunks/0", func(w http.ResponseWriter, r *http.Request) {
			chunkCalls++
			_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/files/expired"}]}`)
		})
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/files/expired" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			mux.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})
		if _, err := c.Rows(context.Background(), warehouse.JobRef{ID: "q1"}, "", 10); !errors.Is(err, ErrResultGone) || chunkCalls != 2 {
			t.Fatalf("chunkCalls=%d err=%v, want 2 and ErrResultGone", chunkCalls, err)
		}
	})

	t.Run("chunk endpoint 404 returns ErrResultGone without retry", func(t *testing.T) {
		var chunkCalls int
		mux := http.NewServeMux()
		mux.HandleFunc("GET /api/2.0/sql/statements/q1", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"statement_id":"q1","status":{"state":"SUCCEEDED"},
				"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"id","type_text":"BIGINT"}]},"total_chunk_count":1,"total_row_count":1}}`)
		})
		mux.HandleFunc("GET /api/2.0/sql/statements/q1/result/chunks/0", func(w http.ResponseWriter, r *http.Request) {
			chunkCalls++
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Statement result expired"}`)
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		c := New(Config{Host: srv.URL, Warehouse: "wh1", Token: static("dapi-test"), HTTP: srv.Client()})
		if _, err := c.Rows(context.Background(), warehouse.JobRef{ID: "q1"}, "", 10); !errors.Is(err, ErrResultGone) || chunkCalls != 1 {
			t.Fatalf("chunkCalls=%d err=%v, want 1 and ErrResultGone", chunkCalls, err)
		}
	})

	t.Run("StartQuery omits schema when catalog differs or is empty", func(t *testing.T) {
		q := &queryWorkspace{state: "SUCCEEDED"}
		c, _ := q.serve(t)
		if _, err := c.StartQuery(context.Background(), warehouse.QueryOptions{Project: "samples", SQL: "select 1"}); err != nil {
			t.Fatal(err)
		}
		if q.submitted["catalog"] != "samples" || q.submitted["schema"] != nil {
			t.Errorf("different catalog should omit schema, got %v", q.submitted)
		}
		c2 := New(Config{Host: c.Host(), Warehouse: "wh1", Schema: "shop", Token: static("dapi-test"), HTTP: c.http})
		if _, err := c2.StartQuery(context.Background(), warehouse.QueryOptions{SQL: "select 1"}); err != nil {
			t.Fatal(err)
		}
		if q.submitted["catalog"] != nil || q.submitted["schema"] != nil {
			t.Errorf("empty catalog should omit schema, got %v", q.submitted)
		}
	})
}

func TestSplitSQLStatements(t *testing.T) {
	tests := []struct {
		name string
		sql  string
		want int
	}{
		{"single trailing semicolon", "SELECT 1; -- done\n", 1},
		{"two statements", "CREATE OR REPLACE TABLE t AS SELECT 1;\nSELECT * FROM t;", 2},
		{"semicolons in strings and comments", "SELECT ';', 'a''b;c', /* ; */ `col;name` -- ;\n; SELECT 2", 2},
		{"dollar quoted string", "SELECT $tag$a;b$tag$; SELECT 2", 2},
		{"sql scripting compound block", "BEGIN\n  DECLARE x INT = 1;\n  IF x > 0 THEN\n    SELECT CASE WHEN x = 1 THEN 'a' ELSE 'b' END;\n  END IF;\nEND;", 1},
		{"alias named begin does not swallow semicolon", "SELECT 1 AS begin; SELECT 2", 2},
		{"unqualified column named begin does not swallow semicolon", "SELECT begin FROM t; SELECT 2", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := warehouse.SplitSQLStatements(tc.sql)
			if len(got) != tc.want {
				t.Errorf("SplitSQLStatements(%q) = %q (len %d), want %d", tc.sql, got, len(got), tc.want)
			}
		})
	}
}

func TestMultiStatementScratchScript(t *testing.T) {
	var submitted []string
	var cancelled []string
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/2.0/sql/statements", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Statement string `json:"statement"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		submitted = append(submitted, req.Statement)
		id := "st-" + string(rune('0'+len(submitted)))
		_, _ = io.WriteString(w, `{"statement_id":"`+id+`","status":{"state":"PENDING"}}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "st-1" {
			_, _ = io.WriteString(w, `{"statement_id":"st-1","status":{"state":"SUCCEEDED"},"manifest":{"format":"JSON_ARRAY","schema":{"columns":[]},"total_chunk_count":0,"total_row_count":0}}`)
			return
		}
		_, _ = io.WriteString(w, `{"statement_id":"`+id+`","status":{"state":"SUCCEEDED"},"manifest":{"format":"JSON_ARRAY","schema":{"columns":[{"name":"info","type_text":"struct<id:int,name:string>"}]},"total_chunk_count":1,"total_row_count":1}}`)
	})
	mux.HandleFunc("GET /api/2.0/sql/statements/{id}/result/chunks/0", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"chunk_index":0,"external_links":[{"external_link":"`+srv.URL+`/rows"}]}`)
	})
	mux.HandleFunc("POST /api/2.0/sql/statements/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		cancelled = append(cancelled, r.PathValue("id"))
		_, _ = io.WriteString(w, `{}`)
	})
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rows" {
			_, _ = io.WriteString(w, `[["{\"id\":1,\"name\":\"a\"}"]]`)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	c := New(Config{Host: srv.URL, Warehouse: "wh1", Catalog: "main", Token: static("dapi-test"), HTTP: srv.Client()})
	ctx := context.Background()
	ref, err := c.StartQuery(ctx, warehouse.QueryOptions{SQL: "CREATE OR REPLACE TABLE main.s.t AS SELECT 1; SELECT info FROM main.s.t"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref.ID, "script:") || len(submitted) != 1 {
		t.Fatalf("ref=%+v submitted=%q", ref, submitted)
	}
	// First poll finishes st-1 and submits st-2.
	st1, err := c.QueryJob(ctx, ref)
	if err != nil || st1.State != "RUNNING" || st1.StatementType != "SCRIPT" || st1.NumChild != 2 || len(submitted) != 2 {
		t.Fatalf("poll 1 = %+v err=%v submitted=%q", st1, err, submitted)
	}
	// Second poll finishes st-2 and completes the script.
	st2, err := c.QueryJob(ctx, ref)
	if err != nil || st2.State != "DONE" || st2.Error != "" || st2.StatementType != "SCRIPT" {
		t.Fatalf("poll 2 = %+v err=%v", st2, err)
	}
	children, err := c.ChildJobs(ctx, ref)
	if err != nil || len(children) != 2 || children[0].ID != "st-1" || children[0].HasRows || children[1].ID != "st-2" || !children[1].HasRows {
		t.Fatalf("ChildJobs = %+v err=%v", children, err)
	}
	// Rows on the script ref reads the last child with rows and enriches struct Fields.
	page, err := c.Rows(ctx, ref, "", 10)
	if err != nil || len(page.Rows) != 1 || len(page.Schema) != 1 || len(page.Schema[0].Fields) != 2 {
		t.Fatalf("Rows = %+v err=%v", page, err)
	}
	// CancelQuery cancels the active statement.
	ref2, err := c.StartQuery(ctx, warehouse.QueryOptions{SQL: "SELECT 1; SELECT 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CancelQuery(ctx, ref2); err != nil {
		t.Fatal(err)
	}
	stCancel, err := c.QueryJob(ctx, ref2)
	if err != nil || !stCancel.Cancelled || stCancel.State != "DONE" || len(cancelled) != 1 {
		t.Fatalf("after cancel = %+v err=%v cancelled=%v", stCancel, err, cancelled)
	}
	canceledKids, err := c.ChildJobs(ctx, ref2)
	if err != nil || len(canceledKids) == 0 || canceledKids[0].State != "DONE" || canceledKids[0].Error == "" {
		t.Fatalf("cancelled child = %+v err=%v", canceledKids, err)
	}
	// Unknown script ID returns ErrResultGone instead of calling the API with "script:...".
	missing := warehouse.JobRef{Project: "main", ID: "script:evicted"}
	if _, err := c.QueryJob(ctx, missing); !errors.Is(err, ErrResultGone) {
		t.Errorf("QueryJob(missing script) = %v, want ErrResultGone", err)
	}
	if _, err := c.Rows(ctx, missing, "", 10); !errors.Is(err, ErrResultGone) {
		t.Errorf("Rows(missing script) = %v, want ErrResultGone", err)
	}
	if _, err := c.ChildJobs(ctx, missing); !errors.Is(err, ErrResultGone) {
		t.Errorf("ChildJobs(missing script) = %v, want ErrResultGone", err)
	}
	if err := c.CancelQuery(ctx, missing); !errors.Is(err, ErrResultGone) {
		t.Errorf("CancelQuery(missing script) = %v, want ErrResultGone", err)
	}
}
