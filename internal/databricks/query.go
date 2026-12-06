package databricks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// The queries a user runs (scratch queries, the dependency inspector's)
// go through the Statement Execution API: StartQuery submits one and
// returns at once, QueryJob polls it, Rows pages its result and
// CancelQuery stops it. The result comes as EXTERNAL_LINKS, files the
// workspace keeps for a while, so a large one is read a chunk at a time
// rather than failing at INLINE's 25 MiB.

const (
	// maxJobs is how many queries' types and times a client remembers.
	maxJobs = 200
	// maxChunks is how many result chunks a client keeps read.
	maxChunks = 4
)

// job is what the API doesn't say of a query: what kind of statement it
// is, and when it started and ended as this client saw it.
type job struct {
	kind           string
	started, ended time.Time
	// manifest is its result's, once it succeeded.
	manifest *manifest
	// script is non-nil for a multi-statement scratch script executed
	// statement-by-statement on the Statement Execution API.
	script *scriptJob
}

type scriptJob struct {
	mu          sync.Mutex
	warehouseID string
	catalog     string
	opts        warehouse.QueryOptions
	stmts       []string
	children    []warehouse.ChildJob
	currentIdx  int
	currentID   string
	done        bool
	cancelled   bool
	err         string
}

type cachedChunk struct {
	statement string
	index     int
	rows      [][]any
}

// jobOf is the client's record of statement id, made when it has none (a
// query started before xf did).
func (c *Client) jobOf(id string) *job {
	if c.jobs == nil {
		c.jobs = map[string]*job{}
	}
	j := c.jobs[id]
	if j == nil {
		if len(c.jobs) >= maxJobs {
			c.jobs = map[string]*job{} // a session never follows this many at once
		}
		j = &job{}
		c.jobs[id] = j
	}
	return j
}

// StartQuery submits o.SQL to the chosen SQL warehouse, starting it when
// it is stopped, and returns at once. o.Project is the catalog the
// statement's unqualified names are in, the client's when "";
// o.Location and o.Labels are BigQuery's and go unused. o.Params are
// STRING parameters, :name in the SQL. When o.SQL contains multiple
// semicolon-separated top-level statements, StartQuery executes them
// sequentially and exposes them through ChildJobs.
func (c *Client) StartQuery(ctx context.Context, o warehouse.QueryOptions) (warehouse.JobRef, error) {
	id := c.Warehouse()
	if id == "" {
		return warehouse.JobRef{}, ErrNoWarehouse
	}
	catalog := cmp.Or(o.Project, c.catalog)
	stmts := warehouse.SplitSQLStatements(o.SQL)
	if len(stmts) <= 1 {
		stmtID, err := c.submitStatement(ctx, id, catalog, o.SQL, o)
		if err != nil {
			return warehouse.JobRef{}, err
		}
		c.mu.Lock()
		j := c.jobOf(stmtID)
		j.kind, j.started = warehouse.StatementType(o.SQL), time.Now()
		c.mu.Unlock()
		return warehouse.JobRef{Project: cmp.Or(catalog, "databricks"), ID: stmtID}, nil
	}

	firstID, err := c.submitStatement(ctx, id, catalog, stmts[0], o)
	if err != nil {
		return warehouse.JobRef{}, err
	}
	now := time.Now()
	scriptID := "script:" + firstID
	children := make([]warehouse.ChildJob, len(stmts))
	for i, s := range stmts {
		children[i] = warehouse.ChildJob{
			StatementType: warehouse.StatementType(s),
			State:         "PENDING",
			DMLRows:       -1,
			Query:         shortStatement(s),
		}
	}
	children[0].ID = firstID
	sc := &scriptJob{
		warehouseID: id,
		catalog:     catalog,
		opts:        o,
		stmts:       stmts,
		children:    children,
		currentIdx:  0,
		currentID:   firstID,
	}
	c.mu.Lock()
	j := c.jobOf(scriptID)
	j.kind, j.started, j.script = "SCRIPT", now, sc
	first := c.jobOf(firstID)
	first.kind, first.started = children[0].StatementType, now
	c.mu.Unlock()
	return warehouse.JobRef{Project: cmp.Or(catalog, "databricks"), ID: scriptID}, nil
}

func (c *Client) submitStatement(ctx context.Context, warehouseID, catalog, rawSQL string, o warehouse.QueryOptions) (string, error) {
	stmt := rawSQL
	if (o.Labels["xf-scratch"] == "true" || strings.HasPrefix(o.JobPrefix, "xf_")) && !strings.Contains(stmt, "/* xf:") {
		stmt = "/* xf:scratch */\n" + stmt
	}
	req := map[string]any{
		"warehouse_id": warehouseID, "statement": stmt,
		"wait_timeout": "0s", "on_wait_timeout": "CONTINUE",
		"disposition": "EXTERNAL_LINKS", "format": "JSON_ARRAY",
	}
	if catalog != "" {
		req["catalog"] = catalog
	}
	if c.schema != "" && catalog != "" && c.catalog != "" && catalog == c.catalog {
		req["schema"] = c.schema
	}
	if len(o.Params) > 0 {
		var params []map[string]string
		for _, name := range slices.Sorted(maps.Keys(o.Params)) {
			params = append(params, map[string]string{"name": name, "value": o.Params[name], "type": "STRING"})
		}
		req["parameters"] = params
	}
	body, err := c.do(ctx, http.MethodPost, "/api/2.0/sql/statements", req)
	if err != nil {
		return "", err
	}
	var st statement
	if err := json.Unmarshal(body, &st); err != nil {
		return "", fmt.Errorf("decode statement: %w", err)
	}
	if st.ID == "" {
		return "", errors.New("the SQL warehouse returned no statement")
	}
	return st.ID, nil
}

// statusOf reads a statement as it is now.
func (c *Client) statusOf(ctx context.Context, id string) (*statement, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/2.0/sql/statements/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	var st statement
	if err := json.Unmarshal(body, &st); err != nil {
		return nil, fmt.Errorf("decode statement: %w", err)
	}
	return &st, nil
}

// ErrResultGone is a result the workspace no longer keeps.
var ErrResultGone = errors.New("Databricks no longer has this result: run the query again")

// QueryJob is where the statement ref names stands. PENDING covers a SQL
// warehouse that is still starting.
func (c *Client) QueryJob(ctx context.Context, ref warehouse.JobRef) (*warehouse.QueryStatus, error) {
	c.mu.Lock()
	j := c.jobs[ref.ID]
	var sc *scriptJob
	var started time.Time
	if j != nil {
		sc, started = j.script, j.started
	}
	c.mu.Unlock()
	if sc != nil {
		return c.pollScript(ctx, j, sc, started)
	}
	if strings.HasPrefix(ref.ID, "script:") {
		return nil, ErrResultGone
	}

	st, err := c.statusOf(ctx, ref.ID)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	j = c.jobOf(ref.ID)
	qs := &warehouse.QueryStatus{State: st.Status.State, StatementType: j.kind, DMLRows: -1, Started: j.started}
	if st.done() {
		if j.ended.IsZero() {
			j.ended = time.Now()
		}
		qs.State, qs.Ended = "DONE", j.ended
	}
	switch st.Status.State {
	case "SUCCEEDED":
		j.manifest = st.Manifest
	case "FAILED":
		qs.Error = "the statement failed"
		if st.Status.Error != nil && st.Status.Error.Message != "" {
			qs.Error = st.Status.Error.Message
		}
	case "CANCELED":
		qs.Error, qs.Cancelled = "the query was cancelled", true
	case "CLOSED":
		qs.Error = ErrResultGone.Error()
	}
	return qs, nil
}

func (c *Client) pollScript(ctx context.Context, j *job, sc *scriptJob, started time.Time) (*warehouse.QueryStatus, error) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	numChild := int64(len(sc.stmts))
	status := func(state string) *warehouse.QueryStatus {
		qs := &warehouse.QueryStatus{
			State:         state,
			StatementType: "SCRIPT",
			DMLRows:       -1,
			Started:       started,
			NumChild:      numChild,
			Error:         sc.err,
			Cancelled:     sc.cancelled,
		}
		if sc.done {
			qs.State = "DONE"
			c.mu.Lock()
			if j.ended.IsZero() {
				j.ended = time.Now()
			}
			qs.Ended = j.ended
			c.mu.Unlock()
		}
		return qs
	}
	if sc.done {
		return status("DONE"), nil
	}
	if sc.cancelled {
		sc.done = true
		if sc.err == "" {
			sc.err = "the query was cancelled"
		}
		if sc.currentIdx >= 0 && sc.currentIdx < len(sc.children) {
			sc.children[sc.currentIdx].State = "DONE"
			if sc.children[sc.currentIdx].Error == "" {
				sc.children[sc.currentIdx].Error = sc.err
			}
		}
		return status("DONE"), nil
	}
	st, err := c.statusOf(ctx, sc.currentID)
	if err != nil {
		return nil, err
	}
	if !st.done() {
		sc.children[sc.currentIdx].State = st.Status.State
		return status(st.Status.State), nil
	}
	switch st.Status.State {
	case "SUCCEEDED":
		sc.children[sc.currentIdx].State = "DONE"
		sc.children[sc.currentIdx].HasRows = st.Manifest != nil && len(st.Manifest.Schema.Columns) > 0
		c.mu.Lock()
		c.jobOf(sc.currentID).manifest = st.Manifest
		c.mu.Unlock()
		next := sc.currentIdx + 1
		if next >= len(sc.stmts) {
			sc.done = true
			return status("DONE"), nil
		}
		nextID, err := c.submitStatement(ctx, sc.warehouseID, sc.catalog, sc.stmts[next], sc.opts)
		if err != nil {
			sc.children[next].State = "DONE"
			sc.children[next].Error = err.Error()
			sc.done = true
			sc.err = err.Error()
			return status("DONE"), nil
		}
		sc.currentIdx = next
		sc.currentID = nextID
		sc.children[next].ID = nextID
		sc.children[next].State = "PENDING"
		c.mu.Lock()
		cj := c.jobOf(nextID)
		cj.kind, cj.started = sc.children[next].StatementType, time.Now()
		c.mu.Unlock()
		return status("RUNNING"), nil
	case "FAILED":
		msg := "the statement failed"
		if st.Status.Error != nil && st.Status.Error.Message != "" {
			msg = st.Status.Error.Message
		}
		sc.children[sc.currentIdx].State = "DONE"
		sc.children[sc.currentIdx].Error = msg
		sc.done = true
		sc.err = msg
		return status("DONE"), nil
	case "CANCELED":
		sc.children[sc.currentIdx].State = "DONE"
		sc.children[sc.currentIdx].Error = "the query was cancelled"
		sc.done = true
		sc.cancelled = true
		sc.err = "the query was cancelled"
		return status("DONE"), nil
	case "CLOSED":
		sc.children[sc.currentIdx].State = "DONE"
		sc.children[sc.currentIdx].Error = ErrResultGone.Error()
		sc.done = true
		sc.err = ErrResultGone.Error()
		return status("DONE"), nil
	}
	return status(st.Status.State), nil
}

// ChildJobs lists the statements a multi-statement Databricks script ran,
// implementing warehouse.JobLister so xf web displays per-statement result tabs.
func (c *Client) ChildJobs(_ context.Context, ref warehouse.JobRef) ([]warehouse.ChildJob, error) {
	c.mu.Lock()
	j := c.jobs[ref.ID]
	var sc *scriptJob
	if j != nil {
		sc = j.script
	}
	c.mu.Unlock()
	if sc == nil {
		if strings.HasPrefix(ref.ID, "script:") {
			return nil, ErrResultGone
		}
		return nil, nil
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var out []warehouse.ChildJob
	for _, ch := range sc.children {
		if ch.ID != "" || ch.Error != "" {
			out = append(out, ch)
		}
	}
	return out, nil
}

// manifestOf is a succeeded statement's manifest.
func (c *Client) manifestOf(ctx context.Context, id string) (*manifest, error) {
	c.mu.Lock()
	m := c.jobOf(id).manifest
	c.mu.Unlock()
	if m != nil {
		return m, nil
	}
	st, err := c.statusOf(ctx, id)
	if err != nil {
		return nil, err
	}
	switch st.Status.State {
	case "SUCCEEDED":
	case "CLOSED":
		return nil, ErrResultGone
	default:
		return nil, fmt.Errorf("the query has no rows to read: it is %s", strings.ToLower(st.Status.State))
	}
	if st.Manifest == nil {
		return nil, errors.New("the SQL warehouse described no result")
	}
	c.mu.Lock()
	c.jobOf(id).manifest = st.Manifest
	c.mu.Unlock()
	return st.Manifest, nil
}

// Rows reads a page of the result of ref. A token is "chunk:offset", where
// the page starts; a page ends at its chunk's end, so it may hold fewer
// than size rows with more to come. Cells are strings or nil, as
// JSON_ARRAY gives them.
func (c *Client) Rows(ctx context.Context, ref warehouse.JobRef, token string, size int) (*warehouse.Page, error) {
	if size <= 0 {
		size = warehouse.DefaultPageSize
	}
	stmtID := ref.ID
	c.mu.Lock()
	if j := c.jobs[ref.ID]; j != nil && j.script != nil {
		sc := j.script
		c.mu.Unlock()
		sc.mu.Lock()
		target := ""
		for i := len(sc.children) - 1; i >= 0; i-- {
			if sc.children[i].ID != "" && sc.children[i].HasRows {
				target = sc.children[i].ID
				break
			}
		}
		if target == "" {
			target = sc.currentID
		}
		sc.mu.Unlock()
		stmtID = target
	} else {
		c.mu.Unlock()
		if strings.HasPrefix(ref.ID, "script:") {
			return nil, ErrResultGone
		}
	}
	m, err := c.manifestOf(ctx, stmtID)
	if err != nil {
		return nil, err
	}
	page := &warehouse.Page{Rows: [][]any{}, Total: m.TotalRows, Complete: true}
	for _, col := range m.Schema.Columns {
		page.Schema = append(page.Schema, enrichColumn(warehouse.Column{Name: col.Name, Type: col.TypeText}, ""))
	}
	index, offset, err := parseToken(token)
	if err != nil {
		return nil, err
	}
	if m.TotalChunks == 0 || index >= m.TotalChunks {
		return page, nil
	}
	rows, err := c.chunkRows(ctx, stmtID, index)
	if err != nil {
		return nil, err
	}
	offset = min(offset, len(rows))
	end := min(offset+size, len(rows))
	page.Rows = append(page.Rows, rows[offset:end]...)
	switch {
	case end < len(rows):
		page.NextToken = strconv.Itoa(index) + ":" + strconv.Itoa(end)
	case index+1 < m.TotalChunks:
		page.NextToken = strconv.Itoa(index+1) + ":0"
	}
	return page, nil
}

func parseToken(token string) (index, offset int, err error) {
	if token == "" {
		return 0, 0, nil
	}
	a, b, ok := strings.Cut(token, ":")
	index, err1 := strconv.Atoi(a)
	offset, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || index < 0 || offset < 0 {
		return 0, 0, fmt.Errorf("not a page token: %q", token)
	}
	return index, offset, nil
}

// chunkRows are the rows of one chunk of a statement's result, read from
// its files once and kept while it is among the last read. If a presigned
// link expired (403/404), it fetches a fresh chunk descriptor once before
// failing with ErrResultGone.
func (c *Client) chunkRows(ctx context.Context, id string, index int) ([][]any, error) {
	c.mu.Lock()
	for _, k := range c.chunks {
		if k.statement == id && k.index == index {
			c.mu.Unlock()
			return k.rows, nil
		}
	}
	c.mu.Unlock()
	rows, linkExpired, err := c.fetchChunkRows(ctx, id, index)
	if linkExpired {
		rows, _, err = c.fetchChunkRows(ctx, id, index)
	}
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.chunks = append(c.chunks, cachedChunk{statement: id, index: index, rows: rows})
	if len(c.chunks) > maxChunks {
		c.chunks = slices.Delete(c.chunks, 0, len(c.chunks)-maxChunks)
	}
	c.mu.Unlock()
	return rows, nil
}

func (c *Client) fetchChunkRows(ctx context.Context, id string, index int) ([][]any, bool, error) {
	body, err := c.do(ctx, http.MethodGet, "/api/2.0/sql/statements/"+url.PathEscape(id)+"/result/chunks/"+strconv.Itoa(index), nil)
	if err != nil {
		var apiErr *warehouse.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return nil, false, ErrResultGone
		}
		return nil, false, err
	}
	var ch chunk
	if err := json.Unmarshal(body, &ch); err != nil {
		return nil, false, fmt.Errorf("decode result chunk: %w", err)
	}
	rows := cells(ch.Rows)
	for _, l := range ch.Links {
		more, err := c.fetchLink(ctx, l)
		if err != nil {
			return nil, errors.Is(err, ErrResultGone), err
		}
		rows = append(rows, more...)
	}
	return rows, false, nil
}

// fetchLink reads the rows in one result file. The URL is presigned, so
// the request carries the headers the API gave and never the token.
func (c *Client) fetchLink(ctx context.Context, l resultLink) ([][]any, error) {
	resp, err := warehouse.DoWithRetry(ctx, c.http, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range l.Headers {
			req.Header.Set(k, v)
		}
		return req, nil
	}, warehouse.RetryPolicy{RetryServerErrors: true})
	if err != nil {
		return nil, fmt.Errorf("read the result: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		text := strings.TrimSpace(string(msg))
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound ||
			(resp.StatusCode == http.StatusBadRequest && (strings.Contains(text, "ExpiredToken") || strings.Contains(strings.ToLower(text), "request has expired"))) {
			return nil, ErrResultGone // a link expires; the statement may still answer with a fresh one
		}
		return nil, fmt.Errorf("read the result: %s: %s", resp.Status, text)
	}
	var raw [][]*string
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode the result: %w", err)
	}
	return cells(raw), nil
}

// cells are JSON_ARRAY's rows as a Page holds them.
func cells(raw [][]*string) [][]any {
	out := make([][]any, 0, len(raw))
	for _, r := range raw {
		row := make([]any, len(r))
		for i, v := range r {
			if v != nil {
				row[i] = *v
			}
		}
		out = append(out, row)
	}
	return out
}

// CancelQuery asks the SQL warehouse to stop the statement ref names.
func (c *Client) CancelQuery(ctx context.Context, ref warehouse.JobRef) error {
	stmtID := ref.ID
	c.mu.Lock()
	if j := c.jobs[ref.ID]; j != nil && j.script != nil {
		sc := j.script
		c.mu.Unlock()
		sc.mu.Lock()
		sc.cancelled = true
		stmtID = sc.currentID
		sc.mu.Unlock()
	} else {
		c.mu.Unlock()
		if strings.HasPrefix(ref.ID, "script:") {
			return ErrResultGone
		}
	}
	if stmtID == "" {
		return nil
	}
	_, err := c.do(ctx, http.MethodPost, "/api/2.0/sql/statements/"+url.PathEscape(stmtID)+"/cancel", nil)
	return err
}

func shortStatement(sql string) string {
	s := strings.Join(strings.Fields(sql), " ")
	if len(s) > 120 {
		return s[:117] + "..."
	}
	return s
}
