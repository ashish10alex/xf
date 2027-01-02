package gcpauth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
)

// xf follows the Application Default Credentials: a new login (gcloud auth
// application-default login, set-quota-project, revoke) takes effect at
// the next Google call, with no restart. Each call looks at the credential
// file (a stat, about a microsecond), and credentials are found again once
// it has changed.

// ErrNoCredentials is what a Credentials request fails with while there is no
// ADC to sign it with: the file is gone or unreadable, or no token can be made
// from it (a broken service account key, a missing token file it names, or an
// identity Google refuses). A token endpoint that can't be reached isn't one.
var ErrNoCredentials = errors.New("no Application Default Credentials")

// fileState is what Generation compares of the credential file.
type fileState struct {
	path   string
	exists bool
	mod    time.Time
	size   int64
}

var adcFile struct {
	mu   sync.Mutex
	seen bool
	last fileState
	gen  uint64
}

// statADC is what Generation compares: the file sourceFile names, as it
// is now.
func statADC() fileState {
	path, _ := sourceFile()
	st := fileState{path: path}
	if fi, err := os.Stat(path); err == nil {
		st.exists, st.mod, st.size = true, fi.ModTime(), fi.Size()
	}
	return st
}

// Generation looks at the ADC file and returns its generation: a number
// that goes up each time the file is written, made or removed (or
// $GOOGLE_APPLICATION_CREDENTIALS names another). Caches of answers that
// failed for want of credentials compare it with the one they last saw.
func Generation() uint64 {
	st := statADC()
	adcFile.mu.Lock()
	defer adcFile.mu.Unlock()
	if adcFile.seen && st != adcFile.last {
		adcFile.gen++
	}
	adcFile.seen, adcFile.last = true, st
	return adcFile.gen
}

// Credentials are the ADC for one scope, found again when Generation
// changes, and on every request while none could be found.
type Credentials struct {
	scope string

	mu      sync.Mutex
	gen     uint64
	ts      oauth2.TokenSource
	quota   string
	project string
	err     error
}

// NewCredentials finds the ADC for scope. It fails when there are none
// now; once made, the credentials follow the file.
func NewCredentials(scope string) (*Credentials, error) {
	c := &Credentials{scope: scope}
	if _, _, _, err := c.current(); err != nil {
		return nil, err
	}
	return c, nil
}

// current is the token source, quota project, and credential project of the
// ADC as they are now.
func (c *Credentials) current() (oauth2.TokenSource, string, string, error) {
	gen := Generation()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ts != nil && gen == c.gen {
		return c.ts, c.quota, c.project, nil
	}
	c.gen = gen
	// The token source refreshes with this context, so it must outlive
	// any one request.
	asked := &tokenRequests{}
	creds, err := google.FindDefaultCredentials(context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Transport: asked}), c.scope)
	if err != nil {
		e := ErrNoCredentials
		if os.Getenv(EnvFile) != "" || !strings.Contains(err.Error(), "could not find default credentials") {
			e = unusable(cmdrun.FirstLine(err.Error()))
		}
		c.ts, c.quota, c.project, c.err = nil, "", "", e
		return nil, "", "", c.err
	}
	var file struct {
		QuotaProject string `json:"quota_project_id"`
		ProjectID    string `json:"project_id"`
	}
	_ = json.Unmarshal(creds.JSON, &file) // metadata-server credentials have no JSON
	// Keep quota strictly quota_project_id so X-Goog-User-Project is never sent
	// with a service account's home project_id; Project() exposes the fallback
	// for job billing alone.
	src := creds.TokenSource
	if len(creds.JSON) > 0 {
		src = fileTokens{src: src, asked: asked}
	}
	c.ts = oauth2.ReuseTokenSource(nil, src)
	c.quota = file.QuotaProject
	c.project = cmp.Or(file.QuotaProject, file.ProjectID, creds.ProjectID)
	c.err = nil
	return c.ts, c.quota, c.project, nil
}

// unusable is ErrNoCredentials with why, and where they come from when
// $GOOGLE_APPLICATION_CREDENTIALS says.
func unusable(why string) error {
	if os.Getenv(EnvFile) != "" {
		return fmt.Errorf("%w ($%s: %s)", ErrNoCredentials, EnvFile, why)
	}
	return fmt.Errorf("%w: %s", ErrNoCredentials, why)
}

// fileTokens are the tokens of a credential file. Google's library says in
// words alone that the file is no good, and a failed network call the same
// way, so the requests it sent tell them apart.
type fileTokens struct {
	src   oauth2.TokenSource
	asked *tokenRequests
}

func (f fileTokens) Token() (*oauth2.Token, error) {
	f.asked.last.Store(0)
	tok, err := f.src.Token()
	if err == nil {
		return tok, nil
	}
	// A RetrieveError has Google's own reason, which callers show.
	var re *oauth2.RetrieveError
	var ne net.Error
	if errors.As(err, &re) || errors.As(err, &ne) || !refused(int(f.asked.last.Load())) {
		return nil, err
	}
	return nil, unusable(strings.Join(strings.Fields(err.Error()), " "))
}

// refused says a token failed for good when its last request was answered
// with status, 0 when none was sent.
func refused(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	}
	return status == 0 || status >= 400 && status < 500
}

// tokenRequests sends a token source's requests, and keeps the status the
// last was answered with: 0 before any, -1 for no answer.
type tokenRequests struct{ last atomic.Int64 }

func (t *tokenRequests) RoundTrip(req *http.Request) (*http.Response, error) {
	t.last.Store(-1)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		t.last.Store(int64(resp.StatusCode))
	}
	return resp, err
}

// QuotaProject is the ADC's quota_project_id, "" when they name none or
// there are none.
func (c *Credentials) QuotaProject() string {
	_, quota, _, _ := c.current()
	return quota
}

// Project is the ADC's billing project: quota_project_id, else the credential's
// project_id (e.g. a service account key or metadata-server project), or "".
func (c *Credentials) Project() string {
	_, _, project, _ := c.current()
	return project
}

// Client is an HTTP client that signs each request with the ADC as they
// are when it is sent, bounding response-header waits so stalled sockets do
// not hang without cutting off slow large response downloads.
func (c *Credentials) Client() *http.Client {
	base := http.DefaultTransport
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		clone := tr.Clone()
		clone.ResponseHeaderTimeout = 90 * time.Second
		if clone.IdleConnTimeout == 0 {
			clone.IdleConnTimeout = 90 * time.Second
		}
		base = clone
	}
	return &http.Client{Transport: transport{c: c, base: base}}
}

type transport struct {
	c    *Credentials
	base http.RoundTripper
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	ts, _, _, err := t.c.current()
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return (&oauth2.Transport{Source: ts, Base: base}).RoundTrip(req)
}
