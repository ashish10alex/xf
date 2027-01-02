//go:build darwin || linux

package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/gitclone"
)

// A host's sign-in runs in the projects page's own terminal, one at a time
// with every other setup step.
func TestGitSignInRunsInTheTerminal(t *testing.T) {
	g := newGCPTest(t, nil)
	useShell(t, "bash", "")
	host := g.s.gcp.host
	events, _ := host.hub.subscribe()
	g.s.gcp.mu.Lock()
	g.s.gcp.clone = &gcpClone{id: 1, cancel: func() {}, done: make(chan struct{}), v: cloneView{ID: 1, State: "failed", Steps: []gitclone.Step{{Text: "no command"}, {Command: "echo signed-$((1))n"}}}}
	close(g.s.gcp.clone.done)
	g.s.gcp.mu.Unlock()
	_, out, err := host.terminal().subscribe()
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := g.status("POST", "/api/gcp/signin", `{"id":1,"step":0}`); code != http.StatusConflict {
		t.Errorf("a step with no command: %d", code)
	}
	if code, text := g.status("POST", "/api/gcp/signin", `{"id":1,"step":1}`); code != http.StatusOK {
		t.Fatalf("sign in: %d %s", code, text)
	}
	if code, _ := g.status("POST", "/api/gcp/signin", `{"id":1,"step":1}`); code != http.StatusConflict {
		t.Errorf("pressed twice: %d", code)
	}
	var seen strings.Builder
	for b := range out {
		if seen.Write(b); strings.Contains(seen.String(), "signed-1n") {
			break
		}
	}
	for ev := range events { // told once it has ended, which enables Try again
		var v setupView
		if ev.name == "setup" && json.Unmarshal(ev.data, &v) == nil && v.Running == "" {
			break
		}
	}
}
