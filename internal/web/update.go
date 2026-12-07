package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Updater checks for a newer xf release, installs it, and optionally
// restarts the app onto the new binary. nil disables in-app updates.
type Updater struct {
	Info    func() UpdateInfo
	Latest  func(ctx context.Context) (string, error)
	Apply   func(ctx context.Context) (UpdateResult, error)
	Restart func()
}

// UpdateInfo describes the running xf binary and how it updates.
type UpdateInfo struct {
	// Current is the release tag (e.g. "v0.1.2"), or "" for a source build.
	Current string
	// Version is the human-readable running version (e.g. "v0.1.2" or "devel abc123").
	Version string
	// Method is how xf was installed: "release", "homebrew", "go", "scoop",
	// "winget", or "source".
	Method string
	// CanUpdate reports whether Apply can update xf in place from the app.
	CanUpdate bool
	// Command is the CLI command to update manually when CanUpdate is false.
	Command string
	// Note explains the install method or manual update requirement.
	Note string
	// CanRestart reports whether Restart can relaunch xf onto the new build.
	CanRestart bool
	// ReleaseNewer reports whether latest is newer than current.
	ReleaseNewer func(latest, current string) bool
	// ReleasesURL is the base URL for release notes links.
	ReleasesURL string
}

// UpdateResult is what Apply reports on success.
type UpdateResult struct {
	Version string
	Summary string
}

// UpdateStatus is what /api/update and the "update" event send to the page.
type UpdateStatus struct {
	Current    string `json:"current,omitempty"`
	Version    string `json:"version"`
	Method     string `json:"method"`
	CanUpdate  bool   `json:"canUpdate"`
	Command    string `json:"command,omitempty"`
	Note       string `json:"note,omitempty"`
	CanRestart bool   `json:"canRestart"`
	// State is "idle", "checking", "up-to-date", "available", "updating",
	// "updated", or "error".
	State      string `json:"state"`
	Latest     string `json:"latest,omitempty"`
	Available  bool   `json:"available"`
	UpdatedTo  string `json:"updatedTo,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
	ReleaseURL string `json:"releaseUrl,omitempty"`
	CheckedAt  string `json:"checkedAt,omitempty"`
}

// updateCheckTTL is how long an automatic check (opening Settings) reuses a
// previous result before hitting GitHub again.
const updateCheckTTL = 30 * time.Minute

type updateTracker struct {
	mu          sync.Mutex
	initialized bool
	info        UpdateInfo
	status      UpdateStatus
	checkedAt   time.Time
}

func (s *Server) updateSnapshot() UpdateStatus {
	s.update.mu.Lock()
	defer s.update.mu.Unlock()
	s.initUpdateLocked()
	return s.update.status
}

func (s *Server) initUpdateLocked() {
	if s.update.initialized || s.cfg.Updater == nil {
		return
	}
	info := s.cfg.Updater.Info()
	s.update.info = info
	s.update.status = UpdateStatus{
		Current:    info.Current,
		Version:    info.Version,
		Method:     info.Method,
		CanUpdate:  info.CanUpdate,
		Command:    info.Command,
		Note:       info.Note,
		CanRestart: info.CanRestart && s.cfg.Updater.Restart != nil,
		State:      "idle",
	}
	s.update.initialized = true
}

func (s *Server) isUpdating() bool {
	s.update.mu.Lock()
	defer s.update.mu.Unlock()
	return s.update.status.State == "updating"
}

func (s *Server) allowUpdate(w http.ResponseWriter, r *http.Request) bool {
	if s.cfg.Updater == nil {
		http.Error(w, "updates are not available here", http.StatusNotFound)
		return false
	}
	if s.remote() || proxied(r) {
		http.Error(w, "updates are available on this machine only", http.StatusForbidden)
		return false
	}
	return true
}

// updateStatus answers GET /api/update with the current update state without
// hitting the network.
func (s *Server) updateStatus(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdate(w, r) {
		return
	}
	writeJSON(w, s.updateSnapshot())
}

// updateCheck answers POST /api/update/check by querying GitHub for the
// latest release. An automatic check (force: false) reuses a fresh cached
// result and fails silently when offline.
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdate(w, r) {
		return
	}
	req := struct {
		Force *bool `json:"force"`
	}{}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		if err := readOptionalJSON(r, &req); err != nil {
			http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	force := req.Force == nil || *req.Force

	s.update.mu.Lock()
	s.initUpdateLocked()
	st := s.update.status
	info := s.update.info
	if st.State == "updating" || st.State == "updated" || st.State == "checking" {
		s.update.mu.Unlock()
		writeJSON(w, st)
		return
	}
	if !force && !s.update.checkedAt.IsZero() && time.Since(s.update.checkedAt) < updateCheckTTL && st.State != "error" {
		s.update.mu.Unlock()
		writeJSON(w, st)
		return
	}
	s.update.status.State = "checking"
	s.update.status.Error = ""
	s.update.status.Message = ""
	checking := s.update.status
	s.update.mu.Unlock()
	if force {
		s.hub.send("update", checking)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	latest, err := s.cfg.Updater.Latest(ctx)

	s.update.mu.Lock()
	// Another request may have started updating while we checked.
	if s.update.status.State == "updating" || s.update.status.State == "updated" {
		cur := s.update.status
		s.update.mu.Unlock()
		writeJSON(w, cur)
		return
	}
	if err != nil {
		if force {
			s.update.status.State = "error"
			s.update.status.Error = err.Error()
		} else {
			s.update.status.State = "idle"
		}
		cur := s.update.status
		s.update.mu.Unlock()
		if force {
			s.hub.send("update", cur)
		}
		writeJSON(w, cur)
		return
	}
	now := time.Now().UTC()
	s.update.checkedAt = now
	s.update.status.CheckedAt = now.Format(time.RFC3339)
	s.update.status.Latest = latest
	s.update.status.Error = ""
	if info.ReleasesURL != "" && latest != "" {
		s.update.status.ReleaseURL = strings.TrimRight(info.ReleasesURL, "/") + "/tag/" + latest
	}
	newer := false
	if info.Current != "" {
		if info.ReleaseNewer != nil {
			newer = info.ReleaseNewer(latest, info.Current)
		} else {
			newer = latest != info.Current
		}
	}
	s.update.status.Available = newer
	if newer {
		s.update.status.State = "available"
		s.update.status.Message = ""
	} else {
		s.update.status.State = "up-to-date"
		if info.Current == "" && latest != "" {
			s.update.status.Message = "latest release is " + latest
		} else {
			s.update.status.Message = ""
		}
	}
	cur := s.update.status
	s.update.mu.Unlock()
	s.hub.send("update", cur)
	writeJSON(w, cur)
}

// updateApply answers POST /api/update/apply by starting the update in the
// background and broadcasting progress via the "update" event.
func (s *Server) updateApply(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdate(w, r) {
		return
	}
	s.update.mu.Lock()
	s.initUpdateLocked()
	if !s.update.info.CanUpdate {
		note := s.update.info.Note
		s.update.mu.Unlock()
		if note == "" {
			note = "this xf installation can't update itself from the app"
		}
		writeError(w, errors.New(note))
		return
	}
	if s.update.status.State == "updating" || s.update.status.State == "updated" {
		cur := s.update.status
		s.update.mu.Unlock()
		writeJSON(w, cur)
		return
	}
	info := s.update.info
	latest := s.update.status.Latest
	s.update.status.State = "updating"
	s.update.status.Error = ""
	switch info.Method {
	case "homebrew":
		s.update.status.Message = "Updating with Homebrew…"
	case "go":
		s.update.status.Message = "Updating with go install…"
	default:
		if latest != "" {
			s.update.status.Message = "Downloading xf " + latest + "…"
		} else {
			s.update.status.Message = "Downloading latest release…"
		}
	}
	cur := s.update.status
	s.update.mu.Unlock()

	s.hub.send("update", cur)
	writeJSON(w, cur)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		res, err := s.cfg.Updater.Apply(ctx)

		s.update.mu.Lock()
		if err != nil {
			s.update.status.State = "error"
			s.update.status.Error = err.Error()
			s.update.status.Message = ""
		} else if res.Version != "" && info.Current != "" && res.Version == info.Current {
			s.update.status.State = "up-to-date"
			s.update.status.Available = false
			s.update.status.Message = cmp.Or(res.Summary, "xf "+info.Current+" is the latest release")
			s.update.status.Error = ""
		} else {
			s.update.status.State = "updated"
			s.update.status.Available = false
			s.update.status.UpdatedTo = cmp.Or(res.Version, latest)
			s.update.status.Message = res.Summary
			s.update.status.Error = ""
		}
		done := s.update.status
		s.update.mu.Unlock()
		s.hub.send("update", done)
	}()
}

// updateRestart answers POST /api/update/restart by stopping xf web and
// relaunching the app onto the updated binary. Without force, it reports any
// active run or unsaved files first so the page can confirm.
func (s *Server) updateRestart(w http.ResponseWriter, r *http.Request) {
	if !s.allowUpdate(w, r) {
		return
	}
	if s.cfg.Updater.Restart == nil {
		http.Error(w, "restart is only available in xf app", http.StatusNotFound)
		return
	}
	if s.isUpdating() {
		writeError(w, errors.New("an update is still running"))
		return
	}
	var req struct {
		Force bool `json:"force"`
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		if err := readOptionalJSON(r, &req); err != nil {
			http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if !req.Force {
		busy := s.busy()
		unsaved := s.allUnsaved()
		if busy != "" || len(unsaved) > 0 {
			writeJSON(w, struct {
				OK      bool     `json:"ok"`
				Busy    string   `json:"busy,omitempty"`
				Unsaved []string `json:"unsaved,omitempty"`
			}{OK: false, Busy: busy, Unsaved: unsaved})
			return
		}
	}
	writeJSON(w, okView{OK: true})
	s.exit.stop()
	s.hub.send("restarting", nil)
	go func() {
		time.Sleep(150 * time.Millisecond)
		s.cfg.Updater.Restart()
	}()
}

func readOptionalJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
