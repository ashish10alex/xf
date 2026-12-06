package databricks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

// Unity Catalog records lineage from the queries that build its tables, at
// table and column level, and answers without a SQL warehouse: column
// impact asks it who reads what a branch drops (ADR 0042), as it asks
// Dataplex on BigQuery.

const (
	// maxLineageCalls is how many lineage calls run at once.
	maxLineageCalls = 8
	// probeColumns is how many of a reader's columns are probed to decide
	// whether Unity Catalog tracks its column lineage.
	probeColumns = 3
)

type lineageTable struct {
	Name    string `json:"name"`
	Catalog string `json:"catalog_name"`
	Schema  string `json:"schema_name"`
}

func (t lineageTable) full() string {
	if t.Name == "" || t.Catalog == "" || t.Schema == "" {
		return ""
	}
	return FullName(t.Catalog, t.Schema, t.Name)
}

// lineageGet calls a lineage endpoint with query parameters on GET (no request
// body, which some HTTP proxies reject on GET).
func (c *Client) lineageGet(ctx context.Context, path string, fields map[string]string) ([]byte, error) {
	q := url.Values{}
	for k, v := range fields {
		q.Set(k, v)
	}
	return c.do(ctx, http.MethodGet, path+"?"+q.Encode(), nil)
}

// entityPrefixes identify non-table Databricks entity readers returned by
// Unity Catalog entity lineage (notebooks, jobs, dashboards, pipelines, queries).
var entityPrefixes = []string{"notebook:", "job:", "dashboard:", "pipeline:", "query:"}

func isEntityReader(name string) bool {
	for _, p := range entityPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Downstream is the tables and entities (notebooks, jobs, dashboards,
// pipelines, queries) that read table (catalog.schema.table), from Unity
// Catalog's table lineage.
func (c *Client) Downstream(ctx context.Context, table string) ([]string, error) {
	entries, err := c.downstreamEntries(ctx, table)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.name
	}
	return out, nil
}

type downstreamEntry struct {
	name string // canonical table name or "<prefix>:<id>"
	kind string // "", "notebook", "job", "dashboard", "lakeview", "pipeline", "query"
	id   string // entity ID when kind != ""
}

func (c *Client) downstreamEntries(ctx context.Context, table string) ([]downstreamEntry, error) {
	data, err := c.lineageGet(ctx, "/api/2.0/lineage-tracking/table-lineage", map[string]string{"table_name": table, "include_entity_lineage": "true"})
	if err != nil {
		return nil, err
	}
	var raw struct {
		Downstreams []struct {
			Table     *lineageTable `json:"tableInfo"`
			Notebooks []struct {
				ID int64 `json:"notebook_id"`
			} `json:"notebookInfos"`
			Jobs []struct {
				ID int64 `json:"job_id"`
			} `json:"jobInfos"`
			Dashboards []struct {
				ID string `json:"dashboard_id"`
			} `json:"dashboardInfos"`
			LakeviewDashboards []struct {
				ID string `json:"dashboard_id"`
			} `json:"lakeviewDashboardInfos"`
			DBSQLDashboards []struct {
				ID string `json:"dashboard_id"`
			} `json:"dbsqlDashboardInfos"`
			Pipelines []struct {
				ID string `json:"pipeline_id"`
			} `json:"pipelineInfos"`
			Queries []struct {
				ID string `json:"query_id"`
			} `json:"queryInfos"`
		} `json:"downstreams"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode table lineage: %w", err)
	}
	var out []downstreamEntry
	seen := map[string]int{}
	add := func(name, kind, id string) {
		if name == "" || name == table {
			return
		}
		if idx, ok := seen[name]; ok {
			// Prefer the more specific "lakeview" kind if both dashboardInfos and lakeviewDashboardInfos list the same ID.
			if kind == "lakeview" && out[idx].kind == "dashboard" {
				out[idx].kind = "lakeview"
			}
			return
		}
		seen[name] = len(out)
		out = append(out, downstreamEntry{name: name, kind: kind, id: id})
	}
	for _, d := range raw.Downstreams {
		if d.Table != nil {
			add(d.Table.full(), "", "")
		}
		for _, n := range d.Notebooks {
			if n.ID != 0 {
				id := strconv.FormatInt(n.ID, 10)
				add("notebook:"+id, "notebook", id)
			}
		}
		for _, j := range d.Jobs {
			if j.ID != 0 {
				id := strconv.FormatInt(j.ID, 10)
				add("job:"+id, "job", id)
			}
		}
		for _, db := range d.Dashboards {
			if db.ID != "" {
				add("dashboard:"+db.ID, "dashboard", db.ID)
			}
		}
		for _, db := range d.LakeviewDashboards {
			if db.ID != "" {
				add("dashboard:"+db.ID, "lakeview", db.ID)
			}
		}
		for _, db := range d.DBSQLDashboards {
			if db.ID != "" {
				add("dashboard:"+db.ID, "dashboard", db.ID)
			}
		}
		for _, p := range d.Pipelines {
			if p.ID != "" {
				add("pipeline:"+p.ID, "pipeline", p.ID)
			}
		}
		for _, q := range d.Queries {
			if q.ID != "" {
				add("query:"+q.ID, "query", q.ID)
			}
		}
	}
	return out, nil
}

// ColumnRef is a column of a table.
type ColumnRef struct{ Table, Column string }

// columnLineage is the columns a column feeds (down) or is fed by (up).
func (c *Client) columnLineage(ctx context.Context, table, column string) (down, up []ColumnRef, err error) {
	data, err := c.lineageGet(ctx, "/api/2.0/lineage-tracking/column-lineage", map[string]string{"table_name": table, "column_name": column})
	if err != nil {
		return nil, nil, err
	}
	type col struct {
		lineageTable
		Column string `json:"name"`
		Table  string `json:"table_name"`
	}
	var raw struct {
		Down []col `json:"downstream_cols"`
		Up   []col `json:"upstream_cols"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("decode column lineage: %w", err)
	}
	refs := func(cols []col) []ColumnRef {
		var out []ColumnRef
		for _, c := range cols {
			if c.Table == "" || c.Catalog == "" || c.Schema == "" || c.Column == "" {
				continue
			}
			out = append(out, ColumnRef{Table: FullName(c.Catalog, c.Schema, c.Table), Column: c.Column})
		}
		return out
	}
	return refs(raw.Down), refs(raw.Up), nil
}

// DownstreamColumns is the columns that read table.column.
func (c *Client) DownstreamColumns(ctx context.Context, table, column string) ([]ColumnRef, error) {
	down, _, err := c.columnLineage(ctx, table, column)
	return down, err
}

// Readers finds who reads a table's columns from Unity Catalog lineage; it
// is column impact's impact.Readers on Databricks. Lookups are kept for the
// life of the Readers, one impact check.
type Readers struct {
	c            *Client
	ucTables     *lineage.Tables
	graph        *project.Graph
	toProd       func(string) string
	extDays      int
	systemTables bool
	now          func() time.Time
	sem          chan struct{}

	mu       sync.Mutex
	tables   map[string]*tableCall
	tracked  map[string]*trackedCall
	entities map[string]*entityCall
	gone     map[string]*goneCall
	ext      *extCall
	warnings []string
	warnSeen map[string]bool
	usedWH   bool
}

// NewReaders reads lineage with c, and spots the project's assertions in
// graph. toProd, when not nil, is the table of the action a reader is a
// run of.
func NewReaders(c *Client, graph *project.Graph, toProd func(string) string) *Readers {
	if toProd == nil {
		toProd = func(t string) string { return t }
	}
	return &Readers{
		c:        c,
		ucTables: lineage.NewTables(c.Table),
		graph:    graph,
		toProd:   toProd,
		sem:      make(chan struct{}, maxLineageCalls),
		tables:   map[string]*tableCall{},
		tracked:  map[string]*trackedCall{},
		entities: map[string]*entityCall{},
		gone:     map[string]*goneCall{},
	}
}

// WithTables reuses an existing lineage.Tables cache (avoiding duplicate
// Unity Catalog GET /tables calls across schema and lineage lookups).
func (r *Readers) WithTables(tables *lineage.Tables) *Readers {
	if tables != nil {
		r.ucTables = tables
	}
	return r
}

// WithSystemTables enables querying system.query.history on the SQL warehouse
// for external SELECT readers instead of the page-capped REST Query History API.
func (r *Readers) WithSystemTables(on bool) *Readers {
	r.systemTables = on
	return r
}

// Used reports whether Readers ran a SQL query on the SQL warehouse (e.g.
// system.query.history when systemTables is enabled).
func (r *Readers) Used() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.usedWH
}

func (r *Readers) call(ctx context.Context, f func() error) error {
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-r.sem }()
	return f()
}

func (r *Readers) isAssertion(table string) bool {
	if r.graph == nil {
		return false
	}
	a := r.graph.Actions[project.ActionID(r.toProd(table))]
	return a != nil && (a.Kind == project.KindAssertion || a.Kind == project.KindTest)
}

type goneCall struct {
	done chan struct{}
	gone bool
}

// isGone reports whether an external reader table is confirmed deleted in
// Unity Catalog (HTTP 404 with TABLE_DOES_NOT_EXIST, never catalog/schema-level
// 404s like CATALOG_DOES_NOT_EXIST or SCHEMA_DOES_NOT_EXIST which happen for
// live tables in catalogs not bound to this workspace). Project actions, folded
// dev runs, entity readers, and tables returning 403/5xx are never marked gone.
func (r *Readers) isGone(ctx context.Context, table string) bool {
	if r.ucTables == nil || table == "" || isEntityReader(table) || strings.Count(table, ".") != 2 {
		return false
	}
	prod := r.toProd(table)
	if prod != table {
		return false
	}
	if r.graph != nil && r.graph.Actions[project.ActionID(prod)] != nil {
		return false
	}
	if !r.ucTables.IsGone(ctx, table) {
		return false
	}
	// Confirmed 404: verify the error code is TABLE_DOES_NOT_EXIST rather than
	// a catalog/schema binding 404 (single-flight cached per 404 table).
	r.mu.Lock()
	c := r.gone[table]
	if c != nil {
		r.mu.Unlock()
		select {
		case <-c.done:
			return c.gone
		case <-ctx.Done():
			return false
		}
	}
	c = &goneCall{done: make(chan struct{})}
	r.gone[table] = c
	r.mu.Unlock()

	cat, sch, name := splitFull(table)
	var transient bool
	_ = r.call(ctx, func() error {
		_, err := r.c.Table(ctx, cat, sch, name)
		if err == nil {
			c.gone = false
			return nil
		}
		var apiErr *warehouse.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			c.gone = isTableDoesNotExist(apiErr)
			return nil
		}
		transient = true
		return nil
	})
	if transient || ctx.Err() != nil {
		r.mu.Lock()
		delete(r.gone, table)
		r.mu.Unlock()
	}
	close(c.done)
	return c.gone
}

func isTableDoesNotExist(err *warehouse.APIError) bool {
	if err == nil || err.Status != http.StatusNotFound {
		return false
	}
	code := strings.ToUpper(strings.TrimSpace(err.Code))
	switch code {
	case "CATALOG_DOES_NOT_EXIST", "SCHEMA_DOES_NOT_EXIST", "METASTORE_DOES_NOT_EXIST":
		return false
	case "TABLE_DOES_NOT_EXIST", "RESOURCE_DOES_NOT_EXIST", "NOT_FOUND":
		return true
	}
	low := strings.ToLower(err.Message)
	if strings.Contains(low, "catalog ") && strings.Contains(low, "does not exist") {
		return false
	}
	if strings.Contains(low, "schema ") && strings.Contains(low, "does not exist") {
		return false
	}
	return code == ""
}

// tableCall is one table's lineage lookup, shared by everyone who asks
// while it runs; a failed one is asked again next time.
type tableCall struct {
	done    chan struct{}
	entries []downstreamEntry
	err     error
}

// downstream is table's table-level readers, asked once.
func (r *Readers) downstream(ctx context.Context, table string) ([]downstreamEntry, error) {
	r.mu.Lock()
	c := r.tables[table]
	if c != nil {
		r.mu.Unlock()
		select {
		case <-c.done:
			return c.entries, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c = &tableCall{done: make(chan struct{})}
	r.tables[table] = c
	r.mu.Unlock()
	c.err = r.call(ctx, func() error {
		var err error
		c.entries, err = r.c.downstreamEntries(ctx, table)
		return err
	})
	if c.err != nil {
		r.mu.Lock()
		delete(r.tables, table)
		r.mu.Unlock()
	}
	close(c.done)
	return c.entries, c.err
}

type entitySQL struct {
	sql     string
	catalog string
	schema  string
}

// entityMeta holds free REST metadata (display name and SQL definitions) for a
// Databricks workspace entity (Lakeview dashboard, DBSQL query, job, pipeline).
type entityMeta struct {
	name string
	sqls []entitySQL
}

type entityCall struct {
	done chan struct{}
	meta entityMeta
}

func (r *Readers) resolveEntity(ctx context.Context, kind, id string) entityMeta {
	if kind == "" || id == "" || kind == "notebook" {
		return entityMeta{}
	}
	key := kind + ":" + id
	r.mu.Lock()
	c := r.entities[key]
	if c != nil {
		r.mu.Unlock()
		select {
		case <-c.done:
			return c.meta
		case <-ctx.Done():
			return entityMeta{}
		}
	}
	c = &entityCall{done: make(chan struct{})}
	r.entities[key] = c
	r.mu.Unlock()

	var transient bool
	_ = r.call(ctx, func() error {
		c.meta, transient = r.c.fetchEntityMeta(ctx, kind, id)
		return nil
	})
	if transient || ctx.Err() != nil {
		r.mu.Lock()
		delete(r.entities, key)
		r.mu.Unlock()
	}
	close(c.done)
	return c.meta
}

func isTransientEntityErr(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *warehouse.APIError
	if errors.As(err, &apiErr) {
		// 403/404/400 are definitive; 429/5xx are transient.
		return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500
	}
	return true
}

func (c *Client) fetchEntityMeta(ctx context.Context, kind, id string) (entityMeta, bool) {
	switch kind {
	case "lakeview":
		body, err := c.do(ctx, http.MethodGet, "/api/2.0/lakeview/dashboards/"+url.PathEscape(id), nil)
		if err != nil {
			return entityMeta{}, isTransientEntityErr(err)
		}
		var raw struct {
			DisplayName string `json:"display_name"`
			Serialized  string `json:"serialized_dashboard"`
		}
		if json.Unmarshal(body, &raw) != nil {
			return entityMeta{}, false
		}
		return entityMeta{
			name: lineage.SanitizeMeta(raw.DisplayName, 96),
			sqls: parseLakeviewQueries(raw.Serialized),
		}, false
	case "query":
		body, err := c.do(ctx, http.MethodGet, "/api/2.0/sql/queries/"+url.PathEscape(id), nil)
		if err != nil {
			return entityMeta{}, isTransientEntityErr(err)
		}
		var raw struct {
			DisplayName string `json:"display_name"`
			Name        string `json:"name"`
			QueryText   string `json:"query_text"`
			Query       string `json:"query"`
			Catalog     string `json:"catalog"`
			Schema      string `json:"schema"`
		}
		if json.Unmarshal(body, &raw) != nil {
			return entityMeta{}, false
		}
		var sqls []entitySQL
		if q := strings.TrimSpace(cmp.Or(raw.QueryText, raw.Query)); q != "" {
			sqls = append(sqls, entitySQL{sql: q, catalog: strings.TrimSpace(raw.Catalog), schema: strings.TrimSpace(raw.Schema)})
		}
		return entityMeta{
			name: lineage.SanitizeMeta(cmp.Or(raw.DisplayName, raw.Name), 96),
			sqls: sqls,
		}, false
	case "dashboard":
		body, err := c.do(ctx, http.MethodGet, "/api/2.0/preview/sql/dashboards/"+url.PathEscape(id), nil)
		if err != nil {
			return entityMeta{}, isTransientEntityErr(err)
		}
		var raw struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(body, &raw) != nil {
			return entityMeta{}, false
		}
		return entityMeta{name: lineage.SanitizeMeta(raw.Name, 96)}, false
	case "job":
		body, err := c.do(ctx, http.MethodGet, "/api/2.1/jobs/get?job_id="+url.QueryEscape(id), nil)
		if err != nil {
			return entityMeta{}, isTransientEntityErr(err)
		}
		var raw struct {
			Settings struct {
				Name string `json:"name"`
			} `json:"settings"`
		}
		if json.Unmarshal(body, &raw) != nil {
			return entityMeta{}, false
		}
		return entityMeta{name: lineage.SanitizeMeta(raw.Settings.Name, 96)}, false
	case "pipeline":
		body, err := c.do(ctx, http.MethodGet, "/api/2.0/pipelines/"+url.PathEscape(id), nil)
		if err != nil {
			return entityMeta{}, isTransientEntityErr(err)
		}
		var raw struct {
			Name string `json:"name"`
			Spec struct {
				Name string `json:"name"`
			} `json:"spec"`
		}
		if json.Unmarshal(body, &raw) != nil {
			return entityMeta{}, false
		}
		return entityMeta{name: lineage.SanitizeMeta(cmp.Or(raw.Name, raw.Spec.Name), 96)}, false
	}
	return entityMeta{}, false
}

// parseLakeviewQueries extracts SQL dataset queries (and their default
// catalog/schema) from a Lakeview dashboard's serialized_dashboard JSON.
func parseLakeviewQueries(serialized string) []entitySQL {
	if strings.TrimSpace(serialized) == "" {
		return nil
	}
	var doc struct {
		Datasets []struct {
			Query      string   `json:"query"`
			QueryLines []string `json:"queryLines"`
			Catalog    string   `json:"catalog"`
			Schema     string   `json:"schema"`
		} `json:"datasets"`
	}
	if json.Unmarshal([]byte(serialized), &doc) != nil {
		return nil
	}
	var out []entitySQL
	for _, ds := range doc.Datasets {
		q := strings.TrimSpace(ds.Query)
		if q == "" && len(ds.QueryLines) > 0 {
			q = strings.TrimSpace(strings.Join(ds.QueryLines, "\n"))
		}
		if q != "" {
			out = append(out, entitySQL{sql: q, catalog: strings.TrimSpace(ds.Catalog), schema: strings.TrimSpace(ds.Schema)})
		}
	}
	return out
}

func entityToolLabel(kind string) string {
	switch kind {
	case "lakeview", "dashboard":
		return "Databricks Dashboard"
	case "query":
		return "Databricks SQL Query"
	case "job":
		return "Databricks Job"
	case "pipeline":
		return "Databricks Pipeline"
	case "notebook":
		return "Databricks Notebook"
	}
	return ""
}

// entityColumnLinks inspects downstream Lakeview dashboards and DBSQL queries
// (via free REST APIs, waking no warehouse) for SQL references to column on
// table, emitting matching BI assets as Consumer warnings.
func (r *Readers) entityColumnLinks(ctx context.Context, table, column string) []lineage.ColumnLink {
	entries, err := r.downstream(ctx, table)
	if err != nil || len(entries) == 0 {
		return nil
	}
	colMatcher := lineage.NewColumnMatcher(column)
	fullMatcher := lineage.NewExactIdentMatcher(table)
	cat, sch, tbl := splitFull(table)
	var shortMatcher, bareMatcher lineage.ColumnMatcher
	if sch != "" && tbl != "" {
		shortMatcher = lineage.NewExactIdentMatcher(sch + "." + tbl)
	}
	if tbl != "" {
		bareMatcher = lineage.NewExactIdentMatcher(tbl)
	}
	var out []lineage.ColumnLink
	for _, e := range entries {
		if e.kind != "lakeview" && e.kind != "query" {
			continue
		}
		meta := r.resolveEntity(ctx, e.kind, e.id)
		if len(meta.sqls) == 0 {
			continue
		}
		matchedDirect := false
		matchedStar := false
		for _, es := range meta.sqls {
			stripped := lineage.StripQueryForMatch(es.sql, false)
			// Only inspect dataset queries that actually reference this table
			// (a Lakeview dashboard can contain multiple unrelated datasets).
			hitFull, _ := fullMatcher.Match(stripped)
			hitShort := false
			if !hitFull && sch != "" && tbl != "" && (es.catalog == "" || strings.EqualFold(es.catalog, cat)) {
				hitShort, _ = shortMatcher.Match(stripped)
			}
			hitBare := false
			if !hitFull && !hitShort && tbl != "" &&
				es.schema != "" && strings.EqualFold(es.schema, sch) &&
				(es.catalog == "" || strings.EqualFold(es.catalog, cat)) {
				hitBare, _ = bareMatcher.Match(stripped)
			}
			if !hitFull && !hitShort && !hitBare {
				continue
			}
			reads, star := colMatcher.Match(stripped)
			if reads && !stripped.HasJoin() {
				matchedDirect = true
			} else if reads || star {
				matchedStar = true
			}
		}
		if !matchedDirect && !matchedStar {
			continue
		}
		dep := lineage.Other
		if !matchedDirect {
			dep = lineage.TableOnly
		}
		asset := meta.name
		if asset == "" {
			asset = e.id
		}
		cons := &lineage.Consumer{
			Tool:         entityToolLabel(e.kind),
			Asset:        asset,
			SampleJobURL: lineage.DatabricksEntityURL(r.c.Host(), e.kind, e.id),
		}
		out = append(out, lineage.ColumnLink{
			Table:          cons.ID(),
			DependencyType: dep,
			Consumer:       cons,
		})
	}
	return out
}

// ColumnLinks is the columns that read table.column directly. Unity
// Catalog doesn't say whether a column is copied or computed, so every
// link is lineage.Other.
func (r *Readers) ColumnLinks(ctx context.Context, table, column string) ([]lineage.ColumnLink, error) {
	var refs []ColumnRef
	var err error
	if e := r.call(ctx, func() error { refs, err = r.c.DownstreamColumns(ctx, table, column); return err }); e != nil {
		return nil, e
	}
	var out []lineage.ColumnLink
	seen := map[ColumnRef]bool{}
	for _, ref := range refs {
		if seen[ref] || ref.Table == table {
			continue
		}
		seen[ref] = true
		out = append(out, lineage.ColumnLink{
			Table:          ref.Table,
			Column:         ref.Column,
			DependencyType: lineage.Other,
			Assertion:      r.isAssertion(ref.Table),
			Gone:           r.isGone(ctx, ref.Table),
		})
	}
	out = append(out, r.entityColumnLinks(ctx, table, column)...)
	out = append(out, r.extColumnLinks(ctx, table, column)...)
	return out, nil
}

// TableOnlyReaders is the table/view readers of table, other than those in
// linked, whose columns Unity Catalog doesn't track, so they may read a column
// without a column link saying so. Non-table entities (notebooks, jobs,
// dashboards, pipelines, queries) are omitted here because Unity Catalog only
// tracks them at table level, so treating them as column readers would mark
// every dropped column critical; TableReaders still includes them for deleted
// tables.
func (r *Readers) TableOnlyReaders(ctx context.Context, table string, linked map[string]bool) ([]lineage.ColumnLink, error) {
	entries, err := r.downstream(ctx, table)
	if err != nil {
		return nil, err
	}
	tableReaders := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.kind == "" && !isEntityReader(e.name) {
			tableReaders = append(tableReaders, e.name)
		}
	}
	untracked := lineage.UntrackedReaders(ctx, tableReaders, linked, func(ctx context.Context, reader string) bool {
		return r.hasColumnLineage(ctx, reader, table)
	}, r.toProd)
	out := make([]lineage.ColumnLink, len(untracked))
	for i, t := range untracked {
		out[i] = lineage.ColumnLink{
			Table:          t,
			DependencyType: lineage.TableOnly,
			Assertion:      r.isAssertion(t),
			Gone:           r.isGone(ctx, t),
		}
	}
	return out, nil
}

// trackedCall is one reader's column-lineage probe, shared by everyone who
// asks while it runs; a failed probe is not cached, so transient errors
// don't turn a tracked reader into a permanent TableOnly false positive.
type trackedCall struct {
	done    chan struct{}
	tracked bool
}

// hasColumnLineage is whether any of reader's first few columns has
// upstream column lineage. A reader that can't be read counts as
// untracked for this call, so it is listed as one that may read the column,
// without caching the failure for later calls.
func (r *Readers) hasColumnLineage(ctx context.Context, reader, from string) bool {
	// Non-table entities (notebooks, jobs, dashboards, pipelines, queries)
	// never have Unity Catalog column lineage, so skip probing tables/{name}.
	if isEntityReader(reader) {
		return false
	}
	r.mu.Lock()
	c := r.tracked[reader]
	if c != nil {
		r.mu.Unlock()
		select {
		case <-c.done:
			return c.tracked
		case <-ctx.Done():
			return false
		}
	}
	c = &trackedCall{done: make(chan struct{})}
	r.tracked[reader] = c
	r.mu.Unlock()

	var cols []string
	var probeErr error
	var t *warehouse.Table
	if r.ucTables != nil {
		t, probeErr = r.ucTables.Table(ctx, reader)
	} else {
		catalog, schema, name := splitFull(reader)
		t, probeErr = r.c.Table(ctx, catalog, schema, name)
	}
	if probeErr == nil && t != nil {
		for _, f := range t.Schema[:min(len(t.Schema), probeColumns)] {
			cols = append(cols, f.Name)
		}
	}
	for _, col := range cols {
		var up []ColumnRef
		err := r.call(ctx, func() error {
			var err error
			_, up, err = r.c.columnLineage(ctx, reader, col)
			return err
		})
		if err != nil {
			probeErr = err
			continue
		}
		if len(up) > 0 {
			c.tracked = true
			break
		}
	}
	if !c.tracked && probeErr != nil {
		r.mu.Lock()
		delete(r.tracked, reader)
		r.mu.Unlock()
	}
	close(c.done)
	return c.tracked
}

// splitFull is catalog.schema.table's three parts.
func splitFull(table string) (catalog, schema, name string) {
	parts := strings.SplitN(table, ".", 3)
	for len(parts) < 3 {
		parts = append([]string{""}, parts...)
	}
	return parts[0], parts[1], parts[2]
}

// TableReaders is every reader of table, as table-level links: who loses a
// table the branch deletes.
func (r *Readers) TableReaders(ctx context.Context, table string) ([]lineage.ColumnLink, error) {
	entries, err := r.downstream(ctx, table)
	if err != nil {
		return nil, err
	}
	out := make([]lineage.ColumnLink, 0, len(entries))
	for _, e := range entries {
		link := lineage.ColumnLink{
			Table:          e.name,
			DependencyType: lineage.TableOnly,
			Assertion:      r.isAssertion(e.name),
			Gone:           r.isGone(ctx, e.name),
		}
		if e.kind != "" {
			link.EntityURL = lineage.DatabricksEntityURL(r.c.Host(), e.kind, e.id)
			if meta := r.resolveEntity(ctx, e.kind, e.id); meta.name != "" {
				link.DisplayName = entityToolLabel(e.kind) + " (" + meta.name + ")"
			}
		}
		out = append(out, link)
	}
	out = append(out, r.extTableLinks(ctx, table)...)
	return out, nil
}
