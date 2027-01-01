package lineage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const (
	// DefaultViewReadersCacheTTL caches view-definition scan results per table
	// inside a long-lived xf engine so repeated checks don't re-query VIEWS.
	DefaultViewReadersCacheTTL = 15 * time.Minute

	maxViewReadersQueries   = 4
	maxViewReadersBatchRows = 2000
	maxViewReadersCacheSize = 512
	viewReadersTimeout      = 60 * time.Second
	defaultViewReadersMaxGB = 10 << 30 // 10 GiB safety cap; VIEWS metadata is typically <10 MiB
)

// ViewReadersConfig configures scanning BigQuery INFORMATION_SCHEMA.VIEWS for
// views (e.g. Terraform/API-created views) that lack Dataplex lineage.
type ViewReadersConfig struct {
	MaxBytesBilled int64
	CacheTTL       time.Duration
	Now            func() time.Time
}

type viewDefRow struct {
	fqn     string
	project string
	sql     string // stripped of comments and string literals
	masked  string // from maskSQL, for excerptSQL
}

type tableViewRefs struct {
	views        []viewDefRow
	warnings     []string
	truncated    bool
	scanned      bool
	viewsScanned []string
	billedIn     []string
	err          error
}

type viewCacheEntry struct {
	at   time.Time
	data tableViewRefs
}

// ViewReadersCache caches per-table BigQuery INFORMATION_SCHEMA.VIEWS matches
// across impact checks in the same engine process.
type ViewReadersCache struct {
	mu      sync.Mutex
	entries map[string]viewCacheEntry
}

// NewViewReadersCache creates an empty view-definition cache.
func NewViewReadersCache() *ViewReadersCache {
	return &ViewReadersCache{entries: map[string]viewCacheEntry{}}
}

func (c *ViewReadersCache) get(key string, now time.Time, ttl time.Duration) (tableViewRefs, bool) {
	if c == nil || ttl <= 0 {
		return tableViewRefs{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || now.Sub(e.at) > ttl {
		return tableViewRefs{}, false
	}
	return e.data, true
}

func (c *ViewReadersCache) set(key string, now time.Time, ttl time.Duration, data tableViewRefs) {
	if c == nil || data.err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]viewCacheEntry{}
	}
	if len(c.entries) >= maxViewReadersCacheSize {
		for k, e := range c.entries {
			if now.Sub(e.at) > ttl {
				delete(c.entries, k)
			}
		}
		for len(c.entries) >= maxViewReadersCacheSize {
			var oldestKey string
			var oldestAt time.Time
			for k, e := range c.entries {
				if oldestKey == "" || e.at.Before(oldestAt) {
					oldestKey, oldestAt = k, e.at
				}
			}
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = viewCacheEntry{at: now, data: data}
}

type viewReadersCall struct {
	done chan struct{}
	res  tableViewRefs
}

// ViewsCoverageInfo describes the runtime outcome of BigQuery
// INFORMATION_SCHEMA.VIEWS scanning.
type ViewsCoverageInfo struct {
	Projects []string
	BilledIn []string
	Status   string // "ok", "partial", "failed", "skipped"
}

type viewBatchKey struct {
	billingProject string
	viewProject    string
	region         string
	location       string
}

type viewReadersSource struct {
	exec     QueryExecutor
	tables   *Tables
	extra    []string
	maxBytes int64
	ttl      time.Duration
	now      func() time.Time
	cache    *ViewReadersCache
	sem      chan struct{}

	mu       sync.Mutex
	calls    map[string]*viewReadersCall
	warnings []string
	warnSeen map[string]bool

	billingMu        sync.Mutex
	deniedBilling    map[string]bool
	billedUsed       map[string]bool
	viewsScanned     map[string]bool
	batchesOK        int
	batchesFailed    int
	batchesTruncated int
}

func newViewReadersSource(exec QueryExecutor, tables *Tables, extraProjects []string, cfg ViewReadersConfig, cache *ViewReadersCache) *viewReadersSource {
	if exec == nil {
		return nil
	}
	ttl := cfg.CacheTTL
	if ttl <= 0 {
		ttl = DefaultViewReadersCacheTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxBytes := cfg.MaxBytesBilled
	if maxBytes <= 0 {
		maxBytes = defaultViewReadersMaxGB
	}
	return &viewReadersSource{
		exec:          exec,
		tables:        tables,
		extra:         slices.Clone(extraProjects),
		maxBytes:      maxBytes,
		ttl:           ttl,
		now:           nowFn,
		cache:         cache,
		sem:           make(chan struct{}, maxViewReadersQueries),
		calls:         map[string]*viewReadersCall{},
		warnSeen:      map[string]bool{},
		deniedBilling: map[string]bool{},
		billedUsed:    map[string]bool{},
		viewsScanned:  map[string]bool{},
	}
}

func (v *viewReadersSource) addWarning(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.warnSeen[msg] {
		v.warnSeen[msg] = true
		v.warnings = append(v.warnings, msg)
	}
}

func (v *viewReadersSource) Warnings() []string {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.warnings)
}

func (v *viewReadersSource) isBillingDenied(proj string) bool {
	v.billingMu.Lock()
	defer v.billingMu.Unlock()
	return v.deniedBilling[proj]
}

func (v *viewReadersSource) markBillingDenied(proj string) {
	if proj == "" {
		return
	}
	v.billingMu.Lock()
	v.deniedBilling[proj] = true
	v.billingMu.Unlock()
}

func (v *viewReadersSource) recordBatchOutcome(billingProject, viewProject string, ok, truncated bool) {
	v.billingMu.Lock()
	if ok {
		v.batchesOK++
		if truncated {
			v.batchesTruncated++
		}
		if billingProject != "" {
			v.billedUsed[billingProject] = true
		}
		if viewProject != "" {
			v.viewsScanned[viewProject] = true
		}
	} else {
		v.batchesFailed++
	}
	v.billingMu.Unlock()
}

// recordCachedOutcome records a cached table hit as a successful scan. Like
// jobHistorySource, batchesOK/batchesFailed/batchesTruncated are non-zero
// indicators used only to derive Status.
func (v *viewReadersSource) recordCachedOutcome(cached tableViewRefs) {
	if !cached.scanned {
		return
	}
	v.billingMu.Lock()
	v.batchesOK++
	if cached.truncated {
		v.batchesTruncated++
	}
	for _, p := range cached.billedIn {
		if p != "" {
			v.billedUsed[p] = true
		}
	}
	for _, vp := range cached.viewsScanned {
		if vp != "" {
			v.viewsScanned[vp] = true
		}
	}
	v.billingMu.Unlock()
}

func (v *viewReadersSource) coverageInfo() ViewsCoverageInfo {
	v.billingMu.Lock()
	okCount, failCount, truncCount := v.batchesOK, v.batchesFailed, v.batchesTruncated
	billed := make([]string, 0, len(v.billedUsed))
	for p := range v.billedUsed {
		billed = append(billed, p)
	}
	views := make([]string, 0, len(v.viewsScanned))
	for vp := range v.viewsScanned {
		views = append(views, vp)
	}
	v.billingMu.Unlock()
	slices.Sort(billed)
	slices.Sort(views)

	status := "skipped"
	switch {
	case okCount > 0 && failCount == 0 && truncCount == 0:
		status = "ok"
	case okCount > 0:
		status = "partial"
	case failCount > 0:
		status = "failed"
	}
	return ViewsCoverageInfo{
		Projects: views,
		BilledIn: billed,
		Status:   status,
	}
}

func (v *viewReadersSource) projectsFor(ownProject string) []string {
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add(ownProject)
	for _, ep := range v.extra {
		add(ep)
	}
	slices.Sort(out)
	return out
}

func (v *viewReadersSource) cacheKey(table string) string {
	own, _, _ := strings.Cut(table, ".")
	projs := v.projectsFor(own)
	return strings.ToLower(table) + "|" + strings.Join(projs, ",")
}

func (v *viewReadersSource) preload(ctx context.Context, tables []string) {
	if v == nil || len(tables) == 0 {
		return
	}
	now := v.now()
	var pending []string
	var pendingCalls []*viewReadersCall

	v.mu.Lock()
	for _, t := range tables {
		key := strings.ToLower(strings.TrimSpace(t))
		if key == "" || v.calls[key] != nil {
			continue
		}
		if cached, ok := v.cache.get(v.cacheKey(t), now, v.ttl); ok {
			c := &viewReadersCall{done: make(chan struct{}), res: cached}
			close(c.done)
			v.calls[key] = c
			v.recordCachedOutcome(cached)
			for _, w := range cached.warnings {
				if !v.warnSeen[w] {
					v.warnSeen[w] = true
					v.warnings = append(v.warnings, w)
				}
			}
			continue
		}
		c := &viewReadersCall{done: make(chan struct{})}
		v.calls[key] = c
		pending = append(pending, t)
		pendingCalls = append(pendingCalls, c)
	}
	v.mu.Unlock()

	if len(pending) == 0 {
		return
	}
	go v.fetchTables(ctx, pending, pendingCalls)
}

func (v *viewReadersSource) forTable(ctx context.Context, table string) tableViewRefs {
	if v == nil {
		return tableViewRefs{}
	}
	key := strings.ToLower(strings.TrimSpace(table))
	if key == "" {
		return tableViewRefs{}
	}
	v.mu.Lock()
	c := v.calls[key]
	if c == nil {
		if cached, ok := v.cache.get(v.cacheKey(table), v.now(), v.ttl); ok {
			c = &viewReadersCall{done: make(chan struct{}), res: cached}
			close(c.done)
			v.calls[key] = c
			v.recordCachedOutcome(cached)
			for _, w := range cached.warnings {
				if !v.warnSeen[w] {
					v.warnSeen[w] = true
					v.warnings = append(v.warnings, w)
				}
			}
			v.mu.Unlock()
			return cached
		}
		c = &viewReadersCall{done: make(chan struct{})}
		v.calls[key] = c
		v.mu.Unlock()
		go v.fetchTables(ctx, []string{table}, []*viewReadersCall{c})
	} else {
		v.mu.Unlock()
	}

	select {
	case <-c.done:
		return c.res
	case <-ctx.Done():
		return tableViewRefs{err: ctx.Err()}
	}
}

func (v *viewReadersSource) batchKeysFor(ownProject, region, location string) []viewBatchKey {
	if region == "" {
		return nil
	}
	var out []viewBatchKey
	for _, vp := range v.projectsFor(ownProject) {
		billing := vp
		if v.isBillingDenied(vp) {
			if def := strings.TrimSpace(v.exec.DefaultProject()); def != "" {
				billing = def
			}
		}
		out = append(out, viewBatchKey{
			billingProject: billing,
			viewProject:    vp,
			region:         region,
			location:       location,
		})
	}
	return out
}

func (v *viewReadersSource) fetchTables(ctx context.Context, tables []string, calls []*viewReadersCall) {
	type tableMeta struct {
		raw     string
		lower   string
		proj    string
		dataset string
		name    string
		loc     string
		reg     string
		err     error
	}
	metas := make([]tableMeta, len(tables))
	var locWG sync.WaitGroup
	for i, t := range tables {
		locWG.Go(func() {
			parts := strings.Split(t, ".")
			if len(parts) != 3 {
				metas[i] = tableMeta{raw: t, lower: strings.ToLower(t), err: fmt.Errorf("couldn't parse %s for view-definition scan", t)}
				return
			}
			md, err := v.tables.Table(ctx, t)
			if err != nil {
				metas[i] = tableMeta{raw: t, lower: strings.ToLower(t), proj: parts[0], dataset: parts[1], name: parts[2], err: fmt.Errorf("couldn't read %s to find its region for view-definition scan: %w", t, err)}
				return
			}
			if md == nil || strings.TrimSpace(md.Location) == "" {
				metas[i] = tableMeta{raw: t, lower: strings.ToLower(t), proj: parts[0], dataset: parts[1], name: parts[2], err: fmt.Errorf("couldn't read %s to find its region for view-definition scan", t)}
				return
			}
			loc := strings.TrimSpace(md.Location)
			metas[i] = tableMeta{
				raw: t, lower: strings.ToLower(t),
				proj: parts[0], dataset: parts[1], name: parts[2],
				loc: loc, reg: strings.ToLower(loc),
			}
		})
	}
	locWG.Wait()

	// Group by (viewProject, region) and collect distinct dataset.table pairs
	// for a sharper server-side prefilter.
	type datasetTable struct {
		dataset string
		name    string
	}
	batches := map[viewBatchKey][]datasetTable{}
	tableBatches := make([][]viewBatchKey, len(tables))
	for i, m := range metas {
		if m.err != nil {
			continue
		}
		bks := v.batchKeysFor(m.proj, m.reg, m.loc)
		tableBatches[i] = bks
		dt := datasetTable{dataset: m.dataset, name: m.name}
		for _, bk := range bks {
			if !slices.Contains(batches[bk], dt) {
				batches[bk] = append(batches[bk], dt)
			}
		}
	}

	type batchResult struct {
		rows      []viewDefRow
		truncated bool
		billedIn  string
		err       error
	}
	results := map[viewBatchKey]batchResult{}
	var resMu sync.Mutex
	var batchWG sync.WaitGroup
	for bk, dts := range batches {
		slices.SortFunc(dts, func(a, b datasetTable) int {
			if a.dataset != b.dataset {
				return strings.Compare(a.dataset, b.dataset)
			}
			return strings.Compare(a.name, b.name)
		})
		pairs := make([][2]string, len(dts))
		for i, dt := range dts {
			pairs[i] = [2]string{dt.dataset, dt.name}
		}
		batchWG.Go(func() {
			rows, trunc, billedIn, err := v.runBatch(ctx, bk, pairs)
			resMu.Lock()
			results[bk] = batchResult{rows: rows, truncated: trunc, billedIn: billedIn, err: err}
			resMu.Unlock()
		})
	}
	batchWG.Wait()

	now := v.now()
	for i, m := range metas {
		var out tableViewRefs
		if m.err != nil {
			out.err = m.err
			v.recordBatchOutcome("", "", false, false)
			v.addWarning(m.err.Error())
		} else {
			seen := map[string]bool{}
			var errs []error
			for _, bk := range tableBatches[i] {
				br := results[bk]
				if br.err != nil {
					errs = append(errs, br.err)
					v.addWarning(br.err.Error())
					continue
				}
				out.scanned = true
				if bk.viewProject != "" && !slices.Contains(out.viewsScanned, bk.viewProject) {
					out.viewsScanned = append(out.viewsScanned, bk.viewProject)
				}
				if br.billedIn != "" && !slices.Contains(out.billedIn, br.billedIn) {
					out.billedIn = append(out.billedIn, br.billedIn)
				}
				if br.truncated {
					out.truncated = true
					w := fmt.Sprintf("BigQuery view-definition scan in %s (%s) hit the %d-view cap; some views may not be shown", bk.viewProject, bk.region, maxViewReadersBatchRows)
					out.warnings = append(out.warnings, w)
					v.addWarning(w)
				}
				for _, row := range br.rows {
					if strings.EqualFold(row.fqn, m.raw) || seen[strings.ToLower(row.fqn)] {
						continue
					}
					if viewSQLReferencesTable(row.sql, m.proj, m.dataset, m.name, row.project) {
						seen[strings.ToLower(row.fqn)] = true
						out.views = append(out.views, row)
					}
				}
			}
			out.err = errors.Join(errs...)
		}
		if out.err == nil {
			v.cache.set(v.cacheKey(m.raw), now, v.ttl, out)
		} else if ctx.Err() != nil {
			v.mu.Lock()
			if v.calls[m.lower] == calls[i] {
				delete(v.calls, m.lower)
			}
			v.mu.Unlock()
		}
		calls[i].res = out
		close(calls[i].done)
	}
}

func buildViewDefinitionsSQL(bk viewBatchKey, datasetTables [][2]string) (string, error) {
	if !validBQProjectRE.MatchString(bk.viewProject) {
		return "", fmt.Errorf("invalid BigQuery project %q", bk.viewProject)
	}
	if !validBQRegionRE.MatchString(bk.region) {
		return "", fmt.Errorf("invalid BigQuery region %q", bk.region)
	}
	var conds []string
	for _, dt := range datasetTables {
		ds, name := strings.TrimSpace(dt[0]), strings.TrimSpace(dt[1])
		if ds == "" || name == "" {
			continue
		}
		// Match dataset.table with optional backticks/quotes around each part.
		pat := `(?i)` + regexp.QuoteMeta(ds) + "[`\"]?\\.[`\"]?" + regexp.QuoteMeta(name)
		conds = append(conds, fmt.Sprintf("REGEXP_CONTAINS(view_definition, %s)", bqStringLiteral(pat)))
	}
	if len(conds) == 0 {
		return "", errors.New("no table names to search in INFORMATION_SCHEMA.VIEWS")
	}
	view := fmt.Sprintf("`%s.region-%s.INFORMATION_SCHEMA.VIEWS`", bk.viewProject, bk.region)
	return fmt.Sprintf(`/* xf:view-definitions */
SELECT
  table_catalog,
  table_schema,
  table_name,
  view_definition
FROM %s
WHERE view_definition IS NOT NULL
  AND (%s)
LIMIT %d`, view, strings.Join(conds, " OR "), maxViewReadersBatchRows+1), nil
}

func (v *viewReadersSource) runBatch(ctx context.Context, bk viewBatchKey, datasetTables [][2]string) ([]viewDefRow, bool, string, error) {
	sql, err := buildViewDefinitionsSQL(bk, datasetTables)
	if err != nil {
		v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
		return nil, false, "", err
	}
	select {
	case v.sem <- struct{}{}:
	case <-ctx.Done():
		v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
		return nil, false, "", v.formatQueryError(bk, ctx.Err())
	}
	defer func() { <-v.sem }()

	qctx, cancel := context.WithTimeout(ctx, viewReadersTimeout)
	defer cancel()

	startOpts := warehouse.QueryOptions{
		Project:            bk.billingProject,
		Location:           bk.location,
		SQL:                sql,
		Labels:             map[string]string{"app": "xf"},
		JobPrefix:          "xf_impact_",
		MaximumBytesBilled: v.maxBytes,
	}
	ref, err := v.exec.StartQuery(qctx, startOpts)
	if err != nil && warehouse.IsJobsCreateDenied(err) {
		fallbackProj := strings.TrimSpace(v.exec.DefaultProject())
		if fallbackProj != "" && fallbackProj != bk.billingProject {
			firstBilling := bk.billingProject
			v.markBillingDenied(firstBilling)
			fallback := bk
			fallback.billingProject = fallbackProj
			startOpts.Project = fallbackProj
			retryRef, retryErr := v.exec.StartQuery(qctx, startOpts)
			if retryErr == nil {
				bk, ref, err = fallback, retryRef, nil
			} else if warehouse.IsJobsCreateDenied(retryErr) {
				v.recordBatchOutcome(fallbackProj, bk.viewProject, false, false)
				return nil, false, "", fmt.Errorf("no access to run BigQuery view-definition scan in %s or %s (needs roles/bigquery.jobUser)", firstBilling, fallbackProj)
			} else {
				v.recordBatchOutcome(fallbackProj, bk.viewProject, false, false)
				return nil, false, "", v.formatQueryError(fallback, retryErr)
			}
		}
	}
	if err != nil {
		v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
		return nil, false, "", v.formatQueryError(bk, err)
	}

	finished := false
	defer func() {
		if !finished {
			cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = v.exec.CancelQuery(cctx, ref)
			ccancel()
		}
	}()

	delay := 150 * time.Millisecond
	for {
		st, err := v.exec.QueryJob(qctx, ref)
		if err != nil {
			v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
			return nil, false, "", v.formatQueryError(bk, err)
		}
		if st.State == "DONE" {
			finished = true
			if st.Error != "" {
				v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
				return nil, false, "", v.formatQueryError(bk, errors.New(st.Error))
			}
			break
		}
		select {
		case <-qctx.Done():
			v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
			return nil, false, "", v.formatQueryError(bk, qctx.Err())
		case <-time.After(delay):
			if delay < time.Second {
				delay = min(delay*2, time.Second)
			}
		}
	}

	var rows [][]any
	token := ""
	for len(rows) < maxViewReadersBatchRows+1 {
		page, err := v.exec.Rows(qctx, ref, token, (maxViewReadersBatchRows+1)-len(rows))
		if err != nil {
			v.recordBatchOutcome(bk.billingProject, bk.viewProject, false, false)
			return nil, false, "", v.formatQueryError(bk, err)
		}
		rows = append(rows, page.Rows...)
		if page.NextToken == "" || len(page.Rows) == 0 {
			break
		}
		token = page.NextToken
	}

	truncated := len(rows) > maxViewReadersBatchRows
	if truncated {
		rows = rows[:maxViewReadersBatchRows]
	}

	out := make([]viewDefRow, 0, len(rows))
	for _, r := range rows {
		if len(r) < 4 {
			continue
		}
		proj := strings.TrimSpace(cellString(r[0]))
		ds := strings.TrimSpace(cellString(r[1]))
		name := strings.TrimSpace(cellString(r[2]))
		def := cellString(r[3])
		if proj == "" || ds == "" || name == "" || strings.TrimSpace(def) == "" {
			continue
		}
		stripped := project.StripSQL(def, project.StripOptions{BlankSingleStrings: true, BlankDoubleStrings: true})
		out = append(out, viewDefRow{
			fqn:     proj + "." + ds + "." + name,
			project: proj,
			sql:     stripped,
			masked:  maskSQL(def),
		})
	}
	v.recordBatchOutcome(bk.billingProject, bk.viewProject, true, truncated)
	return out, truncated, bk.billingProject, nil
}

func (v *viewReadersSource) formatQueryError(bk viewBatchKey, err error) error {
	if err == nil {
		return nil
	}
	if warehouse.IsJobsCreateDenied(err) {
		return fmt.Errorf("no access to run BigQuery view-definition scan in %s (needs roles/bigquery.jobUser)", bk.billingProject)
	}
	var api *warehouse.APIError
	if errors.As(err, &api) && api.Status == http.StatusUnauthorized {
		return fmt.Errorf("authentication failed reading BigQuery INFORMATION_SCHEMA.VIEWS in %s (%s): %s", bk.viewProject, gcpauth.AuthHint(), api.Message)
	}
	if errors.As(err, &api) && api.Status == http.StatusForbidden {
		return fmt.Errorf("no access to BigQuery INFORMATION_SCHEMA.VIEWS in %s (needs roles/bigquery.metadataViewer): %s", bk.viewProject, api.Message)
	}
	return fmt.Errorf("BigQuery view-definition scan in %s (%s): %w", bk.viewProject, bk.region, err)
}

// viewScanError is a view-definition scan that failed, so views that read the
// table may be missing from its readers.
type viewScanError struct{ err error }

func (e *viewScanError) Error() string { return e.err.Error() }
func (e *viewScanError) Unwrap() error { return e.err }

// OnlyViewScanFailed says err, from a Source's readers, comes from the
// view-definition scan alone: Dataplex lineage itself was read.
func OnlyViewScanFailed(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			if !OnlyViewScanFailed(e) {
				return false
			}
		}
		return true
	}
	_, ok := err.(*viewScanError)
	return ok
}

// scanError is why the scan for a table failed, in any of its projects.
func (r tableViewRefs) scanError() error {
	if r.err == nil {
		return nil
	}
	return &viewScanError{r.err}
}

// columnLinks is the views that may read table.column. An error means some
// views couldn't be read, and comes with those that were.
func (v *viewReadersSource) columnLinks(ctx context.Context, table, column string) ([]ColumnLink, error) {
	if v == nil {
		return nil, nil
	}
	data := v.forTable(ctx, table)
	if len(data.views) == 0 {
		return nil, data.scanError()
	}
	leaf := column
	if dot := strings.LastIndexByte(column, '.'); dot >= 0 {
		leaf = column[dot+1:]
	}
	var out []ColumnLink
	for _, vw := range data.views {
		mentionsCol := viewSQLMentionsIdent(vw.sql, column) || (leaf != column && viewSQLMentionsIdent(vw.sql, leaf))
		switch {
		case mentionsCol:
			out = append(out, ColumnLink{
				Table:          vw.fqn,
				DependencyType: Other,
				Excerpt:        excerptSQL(vw.masked, column, tableLeaf(table)),
			})
		case viewSQLHasWildcard(vw.sql):
			out = append(out, ColumnLink{
				Table:          vw.fqn,
				DependencyType: TableOnly,
				Excerpt:        excerptSQL(vw.masked, column, tableLeaf(table)),
			})
		}
	}
	return out, data.scanError()
}

// tableLinks is the views that read table, with an error as for columnLinks.
func (v *viewReadersSource) tableLinks(ctx context.Context, table string) ([]ColumnLink, error) {
	if v == nil {
		return nil, nil
	}
	data := v.forTable(ctx, table)
	if len(data.views) == 0 {
		return nil, data.scanError()
	}
	out := make([]ColumnLink, 0, len(data.views))
	for _, vw := range data.views {
		out = append(out, ColumnLink{
			Table:          vw.fqn,
			DependencyType: TableOnly,
			Excerpt:        excerptSQL(vw.masked, tableLeaf(table)),
		})
	}
	return out, data.scanError()
}

// addExcerpts gives each of links that is a view outside the project the part
// of its definition that names column (or table, when column is ""), so
// readers Dataplex found say how they read it too.
func (v *viewReadersSource) addExcerpts(ctx context.Context, links []ColumnLink, table, column string, skip func(string) bool) {
	if v == nil || !slices.ContainsFunc(links, func(l ColumnLink) bool { return l.Excerpt == "" && !skip(l.Table) }) {
		return
	}
	views := v.forTable(ctx, table).views
	for i := range links {
		if links[i].Excerpt != "" || skip(links[i].Table) {
			continue
		}
		for _, vw := range views {
			if strings.EqualFold(vw.fqn, links[i].Table) {
				links[i].Excerpt = excerptSQL(vw.masked, column, tableLeaf(table))
				break
			}
		}
	}
}

func isViewIdentByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isViewProjByte(b byte) bool {
	return isViewIdentByte(b) || b == '-' || b == ':'
}

// viewSQLReferencesTable reports whether stripped SQL (comments & string
// literals already blanked) references targetProj.targetDataset.targetTable.
// An unqualified dataset.table reference matches only when the view lives in
// targetProj, preventing cross-project false positives.
func viewSQLReferencesTable(stripped, targetProj, targetDataset, targetTable, viewProj string) bool {
	if stripped == "" || targetDataset == "" || targetTable == "" {
		return false
	}
	pQ := regexp.QuoteMeta(targetProj)
	dQ := regexp.QuoteMeta(targetDataset)
	tQ := regexp.QuoteMeta(targetTable)

	// 1. Explicit 3-part reference: `proj.dataset.table`, `proj`.`dataset`.`table`, proj.dataset.table
	if targetProj != "" {
		re3 := regexp.MustCompile(`(?i)` + pQ + `["` + "`" + `]?\.["` + "`" + `]?` + dQ + `["` + "`" + `]?\.["` + "`" + `]?` + tQ)
		for from := 0; from < len(stripped); {
			loc := re3.FindStringIndex(stripped[from:])
			if loc == nil {
				break
			}
			s, e := from+loc[0], from+loc[1]
			beforeOK := s == 0 || !isViewProjByte(stripped[s-1])
			afterOK := e == len(stripped) || !isViewIdentByte(stripped[e])
			if beforeOK && afterOK {
				return true
			}
			from = s + 1
		}
	}

	// 2. Unqualified 2-part reference (dataset.table): valid ONLY in the same project,
	// and must not be preceded by another project prefix (e.g. other_proj.dataset.table).
	if !strings.EqualFold(viewProj, targetProj) {
		return false
	}
	re2 := regexp.MustCompile(`(?i)` + dQ + `["` + "`" + `]?\.["` + "`" + `]?` + tQ)
	for from := 0; from < len(stripped); {
		loc := re2.FindStringIndex(stripped[from:])
		if loc == nil {
			break
		}
		s, e := from+loc[0], from+loc[1]
		afterOK := e == len(stripped) || !isViewIdentByte(stripped[e])
		if afterOK && (s == 0 || !isViewIdentByte(stripped[s-1])) {
			// Check what precedes s (skipping an optional opening backtick/quote):
			// if it's '.', this is a 3-part reference to a different project!
			p := s - 1
			if p >= 0 && (stripped[p] == '`' || stripped[p] == '"') {
				p--
			}
			if p < 0 || stripped[p] != '.' {
				return true
			}
		}
		from = s + 1
	}
	return false
}

func viewSQLMentionsIdent(stripped, ident string) bool {
	if stripped == "" || ident == "" {
		return false
	}
	parts := strings.Split(ident, ".")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(parts, `["`+"`"+`]?\.["`+"`"+`]?`))
	for from := 0; from < len(stripped); {
		loc := re.FindStringIndex(stripped[from:])
		if loc == nil {
			return false
		}
		s, e := from+loc[0], from+loc[1]
		if (s == 0 || !isViewIdentByte(stripped[s-1])) && (e == len(stripped) || !isViewIdentByte(stripped[e])) {
			return true
		}
		from = s + 1
	}
	return false
}

var viewWildcardRE = regexp.MustCompile("(?i)(?:^|[\\s,(])(?:(?:[a-z0-9_]+|`[^`]+`)\\.)?\\*(?:[\\s,;)]|$)")

// viewSQLHasWildcard reports whether stripped SQL contains a SELECT wildcard
// (`*` or `alias.*`), ignoring COUNT(*).
func viewSQLHasWildcard(stripped string) bool {
	// Blank out COUNT(*) so aggregate count wildcards aren't mistaken for SELECT *.
	cleaned := regexp.MustCompile(`(?i)\bCOUNT\s*\(\s*\*\s*\)`).ReplaceAllString(stripped, "COUNT(1)")
	for _, loc := range viewWildcardRE.FindAllStringIndex(cleaned, -1) {
		// Find the '*' inside the match and ensure it isn't arithmetic (a * b)
		// by verifying the previous non-space token is SELECT, DISTINCT, ALL, ',', or '.'.
		starPos := strings.IndexByte(cleaned[loc[0]:loc[1]], '*')
		if starPos < 0 {
			continue
		}
		abs := loc[0] + starPos
		if abs > 0 && cleaned[abs-1] == '.' {
			return true
		}
		prev := strings.TrimRight(cleaned[:abs], " \t\n\r")
		if len(prev) == 0 {
			continue
		}
		if prev[len(prev)-1] == ',' {
			return true
		}
		// Extract last word before '*'
		j := len(prev)
		for j > 0 && isViewIdentByte(prev[j-1]) {
			j--
		}
		word := strings.ToLower(prev[j:])
		if word == "select" || word == "distinct" || word == "all" {
			return true
		}
	}
	return false
}

func cellString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
