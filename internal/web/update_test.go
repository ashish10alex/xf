package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func doUpdateReq(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, bytes.NewBufferString(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUpdateCheckCacheAndOffline(t *testing.T) {
	var checks atomic.Int32
	var latestTag atomic.Value
	latestTag.Store("v0.2.0")
	var failCheck atomic.Bool

	srv, err := New(Config{
		Updater: &Updater{
			Info: func() UpdateInfo {
				return UpdateInfo{
					Current:     "v0.1.0",
					Version:     "v0.1.0",
					Method:      "release",
					CanUpdate:   true,
					ReleasesURL: "https://github.com/ashish10alex/xf/releases",
				}
			},
			Latest: func(ctx context.Context) (string, error) {
				checks.Add(1)
				if failCheck.Load() {
					return "", errors.New("network unreachable")
				}
				return latestTag.Load().(string), nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h := srv.Handler()

	// GET /api/update does not hit the network.
	rec := doUpdateReq(t, h, http.MethodGet, "/api/update", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/update = %d: %s", rec.Code, rec.Body.String())
	}
	var st UpdateStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.State != "idle" || checks.Load() != 0 {
		t.Fatalf("initial status = %+v, checks = %d", st, checks.Load())
	}

	// Automatic check failing when offline stays idle quietly.
	failCheck.Store(true)
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":false}`, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.State != "idle" || st.Error != "" {
		t.Fatalf("offline auto check = %+v, want quiet idle", st)
	}

	// Explicit check failing reports error.
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":true}`, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.State != "error" || st.Error == "" {
		t.Fatalf("offline forced check = %+v, want error", st)
	}

	// Online check finds update and caches for subsequent non-forced checks.
	failCheck.Store(false)
	before := checks.Load()
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":false}`, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.State != "available" || !st.Available || st.Latest != "v0.2.0" || st.ReleaseURL != "https://github.com/ashish10alex/xf/releases/tag/v0.2.0" {
		t.Fatalf("available check = %+v", st)
	}
	if checks.Load() != before+1 {
		t.Fatalf("checks = %d, want %d", checks.Load(), before+1)
	}

	// Cached non-forced check skips network.
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":false}`, nil)
	if checks.Load() != before+1 {
		t.Fatalf("cached check hit network: checks = %d", checks.Load())
	}

	// Forced check refreshes.
	latestTag.Store("v0.2.1")
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":true}`, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Latest != "v0.2.1" || checks.Load() != before+2 {
		t.Fatalf("forced refresh = %+v, checks = %d", st, checks.Load())
	}
}

func TestUpdateApplyBusyAndRestart(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	restarted := make(chan struct{}, 1)

	srv, err := New(Config{
		Updater: &Updater{
			Info: func() UpdateInfo {
				return UpdateInfo{
					Current:    "v0.1.0",
					Version:    "v0.1.0",
					Method:     "homebrew",
					CanUpdate:  true,
					CanRestart: true,
				}
			},
			Latest: func(ctx context.Context) (string, error) { return "v0.2.0", nil },
			Apply: func(ctx context.Context) (UpdateResult, error) {
				close(started)
				<-release
				return UpdateResult{Version: "v0.2.0", Summary: "updated to v0.2.0"}, nil
			},
			Restart: func() { restarted <- struct{}{} },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h := srv.Handler()

	rec := doUpdateReq(t, h, http.MethodPost, "/api/update/apply", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/update/apply = %d: %s", rec.Code, rec.Body.String())
	}
	var st UpdateStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.State != "updating" {
		t.Fatalf("apply immediate state = %+v", st)
	}

	<-started
	if got := srv.busy(); got != "the update" {
		t.Errorf("busy() while updating = %q, want %q", got, "the update")
	}

	// Restart refused while updating.
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/restart", `{"force":true}`, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("restart while updating = %d, want 422", rec.Code)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st = srv.updateSnapshot()
		if st.State == "updated" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.State != "updated" || st.UpdatedTo != "v0.2.0" {
		t.Fatalf("final update status = %+v", st)
	}

	// With an unsaved file, restart without force reports it instead of restarting.
	doUpdateReq(t, h, http.MethodPost, "/api/unsaved", `{"tab":"t1","unsaved":{"/proj":["models/a.sql"]}}`, nil)
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/restart", `{"force":false}`, nil)
	var rresp struct {
		OK      bool     `json:"ok"`
		Unsaved []string `json:"unsaved"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rresp)
	if rresp.OK || len(rresp.Unsaved) != 1 || rresp.Unsaved[0] != "models/a.sql" {
		t.Fatalf("restart with unsaved = %+v", rresp)
	}

	// Force restart calls Restart.
	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/restart", `{"force":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("forced restart = %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("Restart callback was not called")
	}
}

func TestUpdateForbiddenWhenRemoteOrProxied(t *testing.T) {
	srv, err := New(Config{
		Hosts: []string{"xf.ts.net"},
		Token: "tok",
		Updater: &Updater{
			Info: func() UpdateInfo { return UpdateInfo{Version: "v0.1.0", Method: "release", CanUpdate: true} },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	req := httptest.NewRequest(http.MethodGet, "http://xf.ts.net/api/update", nil)
	req.Host = "xf.ts.net"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "tok"})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("remote GET /api/update = %d, want 403", rec.Code)
	}
}

func TestUpdateSourceBuild(t *testing.T) {
	srv, err := New(Config{
		Updater: &Updater{
			Info: func() UpdateInfo {
				return UpdateInfo{
					Current:     "",
					Version:     "devel abc123",
					Method:      "source",
					CanUpdate:   false,
					Note:        "built from source",
					ReleasesURL: "https://github.com/ashish10alex/xf/releases",
				}
			},
			Latest: func(ctx context.Context) (string, error) { return "v0.3.0", nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h := srv.Handler()

	rec := doUpdateReq(t, h, http.MethodPost, "/api/update/check", `{"force":true}`, nil)
	var st UpdateStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Available || st.State != "up-to-date" || st.Latest != "v0.3.0" {
		t.Fatalf("source check = %+v", st)
	}

	rec = doUpdateReq(t, h, http.MethodPost, "/api/update/apply", "", nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("source apply = %d, want 422", rec.Code)
	}
}
