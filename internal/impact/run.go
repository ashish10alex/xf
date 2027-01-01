package impact

import (
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/deferral"
	"github.com/ashish10alex/xf/internal/gcpauth"
	"github.com/ashish10alex/xf/internal/lineage"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

const (
	// dryRunBatch is how many dry runs start at once on BigQuery, where they
	// are free. Each takes about 0.4s, so this stays under its limit of 100
	// API requests a second for each user and method.
	dryRunBatch = 24
	// onDemandBatch is dryRunBatch on a warehouse that bills while it runs
	// (Deps.OnDemand).
	onDemandBatch = 6
	// readerConcurrency is how many reader lookups run at once; the
	// source throttles its own calls further.
	readerConcurrency = 4
)

// Readers finds who reads a table's columns; *lineage.Source is one.
type Readers interface {
	// ColumnLinks is the columns that read table.column directly.
	ColumnLinks(ctx context.Context, table, column string) ([]lineage.ColumnLink, error)
	// TableOnlyReaders is the readers of table, other than those in
	// linked, that may read a column without a column link saying so.
	TableOnlyReaders(ctx context.Context, table string, linked map[string]bool) ([]lineage.ColumnLink, error)
	// TableReaders is every reader of table, at table level.
	TableReaders(ctx context.Context, table string) ([]lineage.ColumnLink, error)
}

// Candidate is a changed or deleted table, once its prod schema was read
// and it was dry run.
type Candidate struct {
	Table string
	// Target is the prod table Table is compared with and whose readers
	// are looked up; "" means Table itself.
	Target   string
	FileName string
	Type     string
	Deleted  bool
	// New: the base doesn't have the action.
	New bool
	// NoTable is set on a new action with no table to compare with: there
	// is nothing to lose, so it wasn't dry run.
	NoTable bool
	// RenamedFrom is the deleted action a new one was renamed from (see
	// changes.Changed.RenamedFrom); RenamedTo, the new action a deleted one
	// was renamed to.
	RenamedFrom string
	RenamedTo   string
	// FromOld is set on a renamed action whose own table isn't in BigQuery
	// yet: Prod, and Target, are those of the table it was renamed from.
	FromOld bool
	Prod    []warehouse.Column
	// Dev is the dry run's schema; unused for a deleted table.
	Dev []warehouse.Column
	// Base is the schema of a dry run of the action as it is at the
	// merge-base, when Dev drops or retypes a column of Prod and it could
	// be dry run: a change it makes too is the base branch's.
	Base []warehouse.Column
	// BaseOwnRun, BaseStrictSchema and BaseUniqueKey are OwnRun, StrictSchema
	// and UniqueKey of the action at the merge-base, read with Base.
	BaseOwnRun       bool
	BaseStrictSchema bool
	BaseUniqueKey    []string
	// UncheckedReason says why the table couldn't be compared, e.g. its
	// dry run failed.
	UncheckedReason string
	// OwnRun: the table is an incremental table whose run fails when any
	// existing column is dropped (Dataform default/IGNORE/FAIL/EXTEND, or
	// dbt default/ignore/fail); StrictSchema is set when onSchemaChange=FAIL
	// or on_schema_change=fail (retypes also break the run); UniqueKey is
	// its uniqueKey / unique_key when its incremental strategy uses one.
	OwnRun       bool
	StrictSchema bool
	UniqueKey    []string
	// Dbt is set when the candidate is a dbt model.
	Dbt bool
	// Warehouse is the warehouse whose type system Prod and Dev use
	// (project.BigQuery, project.Databricks, project.Snowflake; empty
	// defaults to BigQuery).
	Warehouse string
	// SchemaFrom is SchemaFromSQL when Dev holds top-level column names read
	// statically from the outermost SELECT list after BigQuery denied the dry
	// run (types were not checked).
	SchemaFrom string
	// AccessDenied holds BigQuery's access-denied dry-run message when the
	// candidate hit a permission refusal, whether it fell back to static SQL
	// or remained unchecked.
	AccessDenied string
}

// target is the table c is compared with.
func (c Candidate) target() string { return cmp.Or(c.Target, c.Table) }

// Result is the tables of a report, sorted.
type Result struct {
	AtRisk    []Table
	Safe      []Table
	New       []Table
	Unchecked []Unchecked
	Warnings  []string

	lineageOK      int
	lineagePartial int
	lineageFailed  int
	lineageDenied  []string // projects, sorted
}

// inBatches runs run on every item with up to size workers running at once,
// starting the next item as soon as a worker finishes instead of waiting for a
// lockstep batch. Stops starting new items once ctx is done.
func inBatches[T any](ctx context.Context, items []T, size int, run func(T)) {
	if len(items) == 0 {
		return
	}
	workers := min(max(size, 1), len(items))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				if ctx.Err() != nil {
					return
				}
				i := int(next.Add(1) - 1)
				if i >= len(items) {
					return
				}
				run(items[i])
			}
		})
	}
	wg.Wait()
}

// preloader is an optional interface implemented by warehouse lineage readers
// (e.g. Snowflake ACCOUNT_USAGE) that can fetch lineage for many tables in a
// small fixed number of batched queries instead of per-table lookups.
type preloader interface {
	Preload(ctx context.Context, tables []string)
}

// warner is an optional interface implemented by lineage readers that surface
// report-level warnings (e.g. BigQuery query-history permission or scan cap)
// without turning individual columns into SeverityUnknown.
type warner interface {
	Warnings() []string
}

type extraProjectLister interface {
	ExtraProjects() []string
}

type queryHistoryCoverageReporter interface {
	QueryHistoryCoverage() *lineage.JobHistoryCoverageInfo
}

type viewsCoverageReporter interface {
	ViewsCoverage() *lineage.ViewsCoverageInfo
}

func hasNonConsumerLinks(links []lineage.ColumnLink) bool {
	for _, l := range links {
		if l.Consumer == nil {
			return true
		}
	}
	return false
}

// columnReaders is the direct readers of a column: its column links, then
// readers Dataplex knows only at table level. For a nested STRUCT field
// ("user.address.zip"), if table lineage has no nested-field links it falls
// back to the top-level STRUCT column ("user") tagged lineage.Other (keeping
// external SELECT* consumers at their original DependencyType).
func columnReaders(ctx context.Context, src Readers, table, column string) ([]lineage.ColumnLink, error) {
	var errs []error
	addErr := func(err error) {
		if err == nil {
			return
		}
		for _, prev := range errs {
			if prev.Error() == err.Error() {
				return
			}
		}
		errs = append(errs, err)
	}
	links, err := src.ColumnLinks(ctx, table, column)
	addErr(err)
	if !hasNonConsumerLinks(links) {
		if top, _, nested := strings.Cut(column, "."); nested {
			parentLinks, pErr := src.ColumnLinks(ctx, table, top)
			addErr(pErr)
			for _, l := range parentLinks {
				if l.Consumer == nil {
					l.DependencyType = lineage.Other
				}
				links = append(links, l)
			}
		}
	}
	linked := map[string]bool{}
	for _, l := range links {
		if l.Consumer == nil {
			linked[l.Table] = true
		}
	}
	only, onlyErr := src.TableOnlyReaders(ctx, table, linked)
	addErr(onlyErr)
	return append(links, only...), errors.Join(errs...)
}

// Build compares each candidate with prod and looks up who reads what it
// drops, retypes or deletes. progress is told after each lookup. Once ctx
// is done no more lookups start, and Build returns ctx's error.
func Build(ctx context.Context, candidates []Candidate, src Readers, rctx ReaderContext, progress func(done, total int)) (*Result, error) {
	var unchecked []Unchecked
	var safe, atRisk, added []*Table
	var lookups []func()
	var lineageOK, lineagePartial, lineageFailed atomic.Int64
	// countLineage counts a lookup for the lineage channel's coverage; the
	// view-definition scan has a status of its own.
	var deniedMu sync.Mutex
	denied := map[string]bool{}
	countLineage := func(links []lineage.ColumnLink, err error) {
		for _, p := range lineage.DeniedProjects(err) {
			deniedMu.Lock()
			denied[p] = true
			deniedMu.Unlock()
		}
		switch {
		case err == nil || lineage.OnlyViewScanFailed(err):
			lineageOK.Add(1)
		case hasNonConsumerLinks(links):
			lineagePartial.Add(1)
		default:
			lineageFailed.Add(1)
		}
	}
	var preloadTables []string
	preloadSeen := map[string]bool{}
	addPreload := func(t string) {
		if t != "" && !preloadSeen[t] {
			preloadSeen[t] = true
			preloadTables = append(preloadTables, t)
		}
	}
	for _, c := range candidates {
		if c.UncheckedReason != "" {
			unchecked = append(unchecked, Unchecked{Table: c.Table, FileName: c.FileName, Reason: c.UncheckedReason, RenamedFrom: c.RenamedFrom, RenamedTo: c.RenamedTo})
			continue
		}
		if c.NoTable {
			added = append(added, &Table{Table: c.Table, FileName: c.FileName, Type: c.Type, Columns: []Column{}, New: true, RenamedFrom: c.RenamedFrom})
			continue
		}
		if c.Deleted {
			addPreload(c.target())
			entry := &Table{Table: c.Table, FileName: c.FileName, Type: c.Type, Deleted: true, Columns: []Column{}, RenamedTo: c.RenamedTo}
			atRisk = append(atRisk, entry)
			// As the compile names it, and as a reader that names its prod
			// table outright does
			name, prod := TablePath(c.Table), TablePath(c.target())
			rctx := rctx
			rctx.PassesOn = nil // a table isn't read without naming it
			lookups = append(lookups, func() {
				links, err := src.TableReaders(ctx, c.target())
				if err != nil {
					entry.ReadersError = err.Error()
				}
				countLineage(links, err)
				links = append(links, rctx.projectReaders(entry.Table, "")...)
				if len(links) > 0 || err == nil {
					entry.Readers = ImpactReaders(links, entry.Table, name, rctx, prod)
				}
			})
			continue
		}
		prodNames := map[string]bool{}
		for _, f := range c.Prod {
			prodNames[strings.ToLower(f.Name)] = true
		}
		var only []string
		for _, f := range c.Dev {
			if !prodNames[strings.ToLower(f.Name)] {
				only = append(only, f.Name)
			}
		}
		entry := &Table{Table: c.Table, FileName: c.FileName, Type: c.Type, Columns: []Column{}, Added: only, New: c.New, Exists: c.New && !c.FromOld,
			RenamedFrom: c.RenamedFrom, FromOld: c.FromOld, Dbt: c.Dbt, SchemaFrom: c.SchemaFrom}
		var diffs, onBase []ColumnImpact
		if c.SchemaFrom == SchemaFromSQL {
			diffs = diffStaticDrops(c.Dev, c.Prod)
			if len(c.Base) > 0 {
				onBase = diffStaticDrops(c.Base, c.Prod)
			}
		} else {
			diffs = DiffSchemasFor(c.Warehouse, c.Dev, c.Prod)
			if len(c.Base) > 0 {
				onBase = DiffSchemasFor(c.Warehouse, c.Base, c.Prod)
			}
		}
		var key, baseKey []string
		if !c.FromOld {
			key, baseKey = c.UniqueKey, c.BaseUniqueKey
		}
		ownRun := c.OwnRun && !c.FromOld
		strict := c.StrictSchema && !c.FromOld
		for _, d := range diffs {
			d.Change.OnBase = slices.Contains(onBase, d)
			// Inserting a widened type (e.g. INT -> BIGINT) into an existing
			// incremental table can fail or overflow, so don't downgrade it to low.
			if ownRun && d.Change.Widening {
				d.Change.Widening = false
			}
			// A renamed table compared with its old one is built anew.
			d.Change.BreaksRun = breaksRun(d.Change, d.Column, ownRun, strict, key)
			if d.Change.OnBase {
				d.Change.BaseBreaksRun = breaksRun(d.Change, d.Column, c.BaseOwnRun && !c.FromOld, c.BaseStrictSchema && !c.FromOld, baseKey)
			}
			entry.Columns = append(entry.Columns, Column{Column: d.Column, Change: d.Change, Readers: []Reader{}})
		}
		switch {
		case len(entry.Columns) > 0:
		case c.New:
			added = append(added, entry)
			continue
		default:
			safe = append(safe, entry)
			continue
		}
		atRisk = append(atRisk, entry)
		addPreload(c.target())
		for i := range entry.Columns {
			col := &entry.Columns[i]
			lookups = append(lookups, func() {
				links, err := columnReaders(ctx, src, c.target(), col.Column)
				if err != nil {
					col.ReadersError = err.Error()
				}
				countLineage(links, err)
				warehouseIdx := map[string][]int{}
				for idx, l := range links {
					t := l.Table
					if rctx.ToProd != nil {
						t = rctx.ToProd(t)
					}
					warehouseIdx[t] = append(warehouseIdx[t], idx)
				}
				for _, pl := range rctx.projectReaders(entry.Table, col.Column) {
					t := pl.Table
					if rctx.ToProd != nil {
						t = rctx.ToProd(t)
					}
					if idxs, ok := warehouseIdx[t]; ok {
						// Enrich existing warehouse links with static SELECT *
						// pass-through and hop-chain metadata without adding duplicates.
						for _, idx := range idxs {
							if pl.Compiled && pl.DependencyType != lineage.TableOnly && links[idx].DependencyType == lineage.TableOnly && links[idx].Consumer == nil {
								// The warehouse knows it reads the table, the
								// compiled SQL that it reads the column.
								links[idx].Column, links[idx].DependencyType, links[idx].Compiled = pl.Column, pl.DependencyType, true
							}
							if pl.PassThrough && links[idx].DependencyType == lineage.ExactCopy {
								links[idx].PassThrough = true
							}
							if len(links[idx].Via) == 0 && len(pl.Via) > 0 {
								links[idx].Via = slices.Clone(pl.Via)
							}
						}
						continue
					}
					links = append(links, pl)
				}
				if len(links) > 0 || err == nil {
					var also []string
					if dot := strings.LastIndexByte(col.Column, '.'); dot >= 0 {
						also = append(also, col.Column[dot+1:])
					}
					col.Readers = ImpactReaders(links, entry.Table, col.Column, rctx, also...)
				}
			})
		}
	}

	var mu sync.Mutex
	done := 0
	progress(0, len(lookups))
	if p, ok := src.(preloader); ok && len(preloadTables) > 0 {
		p.Preload(ctx, preloadTables)
	}
	inBatches(ctx, lookups, readerConcurrency, func(lookup func()) {
		lookup()
		mu.Lock()
		done++
		progress(done, len(lookups))
		mu.Unlock()
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	res := &Result{
		AtRisk:         []Table{},
		Safe:           []Table{},
		New:            []Table{},
		Unchecked:      []Unchecked{},
		lineageOK:      int(lineageOK.Load()),
		lineagePartial: int(lineagePartial.Load()),
		lineageFailed:  int(lineageFailed.Load()),
		lineageDenied:  slices.Sorted(maps.Keys(denied)),
	}
	for _, t := range atRisk {
		t.Columns = SortColumns(t.Columns)
		res.AtRisk = append(res.AtRisk, *t)
	}
	res.AtRisk = SortTables(res.AtRisk)
	for _, t := range safe {
		res.Safe = append(res.Safe, *t)
	}
	slices.SortFunc(res.Safe, func(a, b Table) int { return localeCompare(a.Table, b.Table) })
	for _, t := range added {
		res.New = append(res.New, *t)
	}
	slices.SortFunc(res.New, func(a, b Table) int { return localeCompare(a.Table, b.Table) })
	res.Unchecked = append(res.Unchecked, unchecked...)
	slices.SortFunc(res.Unchecked, func(a, b Unchecked) int { return localeCompare(a.Table, b.Table) })
	if w, ok := src.(warner); ok {
		res.Warnings = w.Warnings()
	}
	return res, nil
}

// Deps are what Run needs from the outside world.
type Deps struct {
	// Schema is a table's columns in BigQuery, or nil (and no error) when
	// there is no such table.
	Schema func(ctx context.Context, table string) ([]warehouse.Column, error)
	// DryRun plans sql without running it, returning its schema.
	DryRun func(ctx context.Context, project, location, sql string) (*warehouse.Check, error)
	// Readers finds who reads what the branch changes.
	Readers Readers
	// ToProd is the table of the action a reader is a run of, when it is
	// a dev or prod run of an action of this project, or of one the branch
	// deletes (see DevToProd); nil when there are no runs to fold.
	ToProd func(table string) string
	// ProdTarget is the prod table of an action, or of one the branch
	// deletes: what it is compared with and whose readers are looked up.
	// It is "" when the action has none; nil compares each action with
	// its own table, as xf compiles it.
	ProdTarget func(table string) string
	// Base is the project compiled at the merge-base; nil, or an error,
	// leaves every change the branch's own. It is asked for only when a
	// changed table drops or retypes a column.
	Base func(ctx context.Context) (*project.Graph, error)
	// BaseReady says Base is already compiled, so asking for it costs
	// nothing: a small branch's models are then dry run as they are at the
	// merge-base alongside the branch's, before anything is known to change.
	BaseReady bool
	// Compiled is the project's column lineage as dbt works it out from the
	// SQL at the merge-base, where every reader of a column the branch drops
	// still compiles. It adds readers to the ones lineage has, and is asked
	// for only when a changed table drops or retypes a column. nil leaves it
	// out; an error is a warning in the report.
	Compiled func(ctx context.Context) (*lineage.Compiled, error)
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// OnDemand is set for a warehouse that bills while it runs, a
	// Databricks SQL warehouse or Snowflake virtual warehouse (ADR 0042,
	// ADR 0044): DryRun plans one query, not a script, so each changed
	// model is checked by its query alone, without its hooks, and the
	// readers of a dropped column aren't dry run by default, so only the
	// changed models wake the warehouse.
	OnDemand bool
	// VerifyOnDemand enables bounded in-repo reader dry-run verification even
	// on an OnDemand warehouse (e.g. after changed models already woke it).
	VerifyOnDemand bool
	// Warehouse names the warehouse type system to diff schemas under
	// (project.BigQuery, project.Databricks, project.Snowflake); empty
	// falls back to g.Warehouse, then BigQuery.
	Warehouse string
	// AuthAccount returns the active warehouse/GCP account email for report
	// hints when a dry run or a lineage search is denied. Optional; called
	// only then.
	AuthAccount func(ctx context.Context) string
	// DisablePreOps leaves Dataform pre_operations out of dry-run scripts.
	DisablePreOps bool
	// AuthStops makes Run fail with warehouse.ErrAuth when Schema or DryRun
	// does: Google refuses the credentials, an expired login say, for every
	// call alike, so there is no report to make of the rest. Without it each
	// table is left unchecked.
	AuthStops bool
}

// stopOnAuth wraps deps' calls to BigQuery so the first refused for the
// credentials cancels the check, with an error that says how to sign in.
func (deps *Deps) stopOnAuth(cancel context.CancelCauseFunc) {
	stop := func(err error) {
		if errors.Is(err, warehouse.ErrAuth) {
			cancel(fmt.Errorf("%w (%s)", err, gcpauth.AuthHint()))
		}
	}
	if schema := deps.Schema; schema != nil {
		deps.Schema = func(ctx context.Context, table string) ([]warehouse.Column, error) {
			cols, err := schema(ctx, table)
			stop(err)
			return cols, err
		}
	}
	if dryRun := deps.DryRun; dryRun != nil {
		deps.DryRun = func(ctx context.Context, project, location, sql string) (*warehouse.Check, error) {
			c, err := dryRun(ctx, project, location, sql)
			stop(err)
			return c, err
		}
	}
}

// batch is how many dry runs, or schema reads, start at once.
func (deps Deps) batch() int {
	if deps.OnDemand {
		return onDemandBatch
	}
	return dryRunBatch
}

// checkSQL is what a's dry run plans: its first dry run query, or with
// deps.OnDemand its query alone.
func checkSQL(a *project.Action, queries []project.DryRunQuery, deps Deps) string {
	if deps.OnDemand && a.Kind != project.KindOperation && strings.TrimSpace(a.Query) != "" {
		return a.Query
	}
	return queries[0].SQL
}

// producesTable says whether an action builds a table whose columns can be
// compared: tables, views, incremental tables, dbt's materialized views and
// operations with hasOutput. Assertions generated from a table's config don't change its
// columns.
func producesTable(a *project.Action) bool {
	switch a.Kind {
	case project.KindTable, project.KindView, project.KindIncremental, project.KindMaterializedView:
		return true
	case project.KindOperation:
		return a.HasOutput
	}
	return false
}

// tableTypes are the types of deleted actions that had a table to lose:
// the compile output's, and dbt's action kinds.
var tableTypes = map[string]bool{"table": true, "view": true, "incremental": true, project.KindMaterializedView.String(): true}

// ChangedModels counts the tables, views and incremental tables of g that
// res changes, and those it deletes: what column impact compares. A renamed
// action and the one it was renamed from are one change.
func ChangedModels(res *changes.Result, g *project.Graph) int {
	n := 0
	changed := map[project.ActionID]bool{}
	for _, c := range res.Changed {
		if a := g.Actions[c.ID]; a != nil && producesTable(a) {
			changed[c.ID] = true
			n++
		}
	}
	for _, d := range res.Deleted {
		if tableTypes[d.Type] && !changed[d.RenamedTo] {
			n++
		}
	}
	return n
}

// actionSQL is everything the action runs, incremental runs included, for
// checking whether it still names a column.
func actionSQL(a *project.Action) string {
	parts := slices.Concat(a.PreOps, []string{a.Query}, a.PostOps,
		a.IncrementalPreOps, []string{a.IncrementalQuery}, a.IncrementalPostOps, a.Queries)
	if a.GraphBody != "" {
		parts = append(parts, a.GraphBody) // left out when empty, so Signature stays as it was
	}
	return strings.Join(parts, "\n")
}

// Signature changes when the branch's Changed Actions, or their compiled
// SQL, do, so a report can tell it is out of date.
func Signature(res *changes.Result, g *project.Graph) string {
	h := sha1.New()
	_, _ = fmt.Fprintf(h, "%s\n%s\n%s\n", res.Head, res.MergeBase, res.HeadSHA)
	for _, c := range res.Changed {
		sql := ""
		if a := g.Actions[c.ID]; a != nil {
			sql = actionSQL(a)
		}
		_, _ = fmt.Fprintf(h, "%s\n%s\n%v\n", c.ID, sql, c.Reasons)
	}
	for _, d := range res.Deleted {
		_, _ = fmt.Fprintf(h, "-%s\n", d.ID)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ComparisonOf is what res compared.
func ComparisonOf(res *changes.Result) *Comparison {
	label := "working tree"
	if res.Head == changes.HeadPushed {
		label = "pushed commit " + res.HeadSHA[:min(len(res.HeadSHA), 7)]
	}
	return &Comparison{HeadRef: res.HeadRef, BaseRef: res.BaseRef, MergeBase: res.MergeBase, HeadLabel: label}
}

func errorText(err error) string {
	var api *warehouse.APIError
	if errors.As(err, &api) {
		return api.Message
	}
	return err.Error()
}

// Run works out the column impact of res, a diff of g against the
// merge-base. progress is told how far it got. Once ctx is done nothing
// more starts and ctx's error is returned. See Deps.AuthStops for refused
// credentials.
func Run(ctx context.Context, res *changes.Result, g *project.Graph, deps Deps, progress func(Progress)) (*Report, error) {
	// Stops what check started ahead and didn't need.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if deps.AuthStops {
		deps.stopOnAuth(cancel)
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	var baseAsked atomic.Bool
	if base := deps.Base; base != nil {
		// Asked for by every table at risk, at once: compiled once.
		once := sync.OnceValues(func() (*project.Graph, error) { return base(ctx) })
		deps.Base = func(context.Context) (*project.Graph, error) {
			baseAsked.Store(true)
			return once()
		}
	}
	var compiledAsked atomic.Bool
	compiled := func() (*lineage.Compiled, error) { return nil, nil }
	if load := deps.Compiled; load != nil {
		compiled = sync.OnceValues(func() (*lineage.Compiled, error) {
			compiledAsked.Store(true)
			return load(ctx)
		})
	}
	var changed []changes.Changed
	branchChanged := map[project.ActionID]bool{}
	for _, c := range res.Changed {
		if a := g.Actions[c.ID]; a != nil && producesTable(a) {
			changed = append(changed, c)
			branchChanged[c.ID] = true
		}
	}
	var deleted []changes.Deleted
	for _, d := range res.Deleted {
		if tableTypes[d.Type] {
			deleted = append(deleted, d)
		}
	}

	candidates := make([]Candidate, len(changed))
	var mu sync.Mutex
	done := 0
	phase := "Dry running"
	if deps.OnDemand {
		phase = "Checking on the SQL warehouse (it starts if stopped)"
	}
	progress(Progress{Phase: phase, Total: len(changed)})
	indexes := make([]int, len(changed))
	for i := range indexes {
		indexes[i] = i
	}
	inBatches(ctx, indexes, deps.batch(), func(i int) {
		candidates[i] = check(ctx, changed[i], g.Actions[changed[i].ID], g, branchChanged, deps)
		mu.Lock()
		done++
		progress(Progress{Phase: phase, Done: done, Total: len(changed)})
		mu.Unlock()
	})
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}

	if len(deleted) > 0 {
		deletedCands := make([]Candidate, len(deleted))
		delIdx := make([]int, len(deleted))
		for i := range delIdx {
			delIdx[i] = i
		}
		inBatches(ctx, delIdx, deps.batch(), func(i int) {
			d := deleted[i]
			cand := Candidate{Table: string(d.ID), FileName: d.FileName, Type: d.Type, RenamedTo: string(d.RenamedTo)}
			gone := "deleted"
			if d.RenamedTo != "" {
				gone = "renamed to " + ShortTable(string(d.RenamedTo))
			}
			if !deps.prodTarget(&cand) {
				cand.UncheckedReason = gone + ", and " + cand.UncheckedReason
				deletedCands[i] = cand
				return
			}
			prod, err := deps.Schema(ctx, cand.target())
			switch {
			case err != nil:
				cand.UncheckedReason = gone + ", and " + cand.target() + " could not be read: " + errorText(err)
			case len(prod) == 0:
				cand.UncheckedReason = gone + ", and no table in " + tableProject(cand.target())
			default:
				cand.Deleted = true
			}
			deletedCands[i] = cand
		})
		if err := context.Cause(ctx); err != nil {
			return nil, err
		}
		candidates = append(candidates, deletedCands...)
	}

	changedTables := map[string]bool{}
	newTables := map[string]bool{} // not renamed ones, which had readers' columns before
	for _, c := range changed {
		changedTables[string(c.ID)] = true
		newTables[string(c.ID)] = c.IsNew() && c.RenamedFrom == ""
	}
	// Every deleted action, assertions and operations too: readers may be
	// any of them.
	deletedTables := map[string]bool{}
	for _, d := range res.Deleted {
		deletedTables[string(d.ID)] = true
	}
	renamed := map[string]string{}
	for _, d := range res.Deleted {
		if d.RenamedTo != "" && changedTables[string(d.RenamedTo)] {
			renamed[string(d.ID)] = string(d.RenamedTo)
		}
	}
	renamedFrom := map[string]string{}
	for old, to := range renamed {
		renamedFrom[to] = old
	}
	rctx := ReaderContext{
		Renamed: renamed,
		Reads: func(reader, table string) bool {
			a := g.Actions[project.ActionID(reader)]
			if a == nil || dependsOn(g, a.ID, project.ActionID(table)) {
				return true
			}
			// A table it names outright rather than with ref()
			var names []string
			for _, t := range []string{table, renamedFrom[table]} {
				if t == "" {
					continue
				}
				names = append(names, TablePath(t))
				if deps.ProdTarget != nil {
					if prod := deps.ProdTarget(t); prod != "" {
						names = append(names, TablePath(prod))
					}
				}
			}
			sql := actionSQL(a)
			return slices.ContainsFunc(names, func(n string) bool { return mentionsDynamic(sql, n) })
		},
		PassesOn: func(r Reader, table, column string) bool {
			a := g.Actions[project.ActionID(r.Table)]
			return a != nil && !newTables[r.Table] && passesOn(g, a, actionSQL(a), project.ActionID(table), column, r.Via)
		},
		ProjectReaders: func(table, column string) []lineage.ColumnLink {
			links := GraphReaders(g, table, column)
			links = append(links, StaticDAGReaders(g, table, column)...)
			if column == "" {
				return links
			}
			lin, _ := compiled() // its error is in the report's warnings
			return withCompiled(links, lin, table, column, renamed)
		},
		ResolveFile: func(table string) string {
			if a := g.Actions[project.ActionID(table)]; a != nil {
				return a.FileName
			}
			return ""
		},
		Changed: changedTables,
		Deleted: deletedTables,
		ToProd:  deps.ToProd,
		IsAssertion: func(table string) bool {
			a := g.Actions[project.ActionID(table)]
			return a != nil && a.Kind == project.KindAssertion
		},
		SQLOf: func(table string) (string, bool) {
			a := g.Actions[project.ActionID(table)]
			if !changedTables[table] || a == nil {
				return "", false
			}
			return actionSQL(a), true
		},
	}
	result, err := Build(ctx, candidates, deps.Readers, rctx, func(done, total int) {
		progress(Progress{Phase: "Looking up readers", Done: done, Total: total})
	})
	if err != nil {
		return nil, cmp.Or(context.Cause(ctx), err)
	}
	for i := range result.New {
		result.New[i].ReadBy = readBy(g, result.New[i].Table)
	}
	markGraphs(result.AtRisk, g)
	wh := cmp.Or(deps.Warehouse, g.Warehouse, project.BigQuery)
	inRepo := verifyReaders(ctx, result.AtRisk, g, branchChanged, rctx, wh, deps, func(done, total int) {
		progress(Progress{Phase: "Dry running readers", Done: done, Total: total})
	})
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	result.AtRisk = SortTables(result.AtRisk)
	// Not worth compiling the merge-base for by itself.
	built := len(result.Safe)+len(result.New) > 0 || slices.ContainsFunc(result.AtRisk, func(t Table) bool { return !t.Deleted })
	if built && wh == project.BigQuery && deps.Base != nil && (deps.BaseReady || baseAsked.Load()) {
		if base, err := deps.Base(ctx); err == nil && base != nil {
			for _, tables := range [][]Table{result.AtRisk, result.Safe, result.New} {
				markRedefined(tables, g, base)
			}
		}
	}
	against := projectsOf(candidates, deps.ProdTarget != nil)
	var deniedTables []string
	var anyAccessDenied bool
	for _, c := range candidates {
		if c.AccessDenied == "" {
			continue
		}
		anyAccessDenied = true
		for _, dt := range deniedTableNames(c.AccessDenied) {
			if !slices.Contains(deniedTables, dt) {
				deniedTables = append(deniedTables, dt)
			}
		}
	}
	slices.Sort(deniedTables)
	var authAccount string
	if (anyAccessDenied || len(result.lineageDenied) > 0) && deps.AuthAccount != nil {
		actx, cancel := context.WithTimeout(ctx, 3*time.Second)
		authAccount = strings.TrimSpace(deps.AuthAccount(actx))
		cancel()
	}
	report := &Report{
		Comparison:   ComparisonOf(res),
		NoChanges:    res.OnDefaultMessage(),
		ChangedCount: ChangedModels(res, g),
		AtRisk:       result.AtRisk,
		Safe:         result.Safe,
		New:          result.New,
		Unchecked:    result.Unchecked,
		Warnings:     result.Warnings,
		Coverage:     buildCoverage(wh, against, result, deps, inRepo),
		Against:      against,
		DryRunIn:     dryRunIn(g, changed),
		AuthAccount:  authAccount,
		DeniedTables: deniedTables,
		CheckedAt:    deps.Now(),
		Signature:    Signature(res, g),
	}
	if deps.Compiled != nil {
		cov := &CompiledLineageCoverage{Source: "dbt", Status: "skipped"}
		if compiledAsked.Load() {
			lin, err := compiled()
			switch {
			case err != nil:
				cov.Status = "failed"
				report.Coverage.NotChecked = append(report.Coverage.NotChecked, "dbt column lineage (failed; see warnings)")
				report.Warnings = append(slices.Clone(report.Warnings), "dbt's column lineage couldn't be read, so readers come from the other sources alone: "+errorText(err))
			case lin != nil && lin.Warning != "":
				cov.Status = "partial"
				report.Coverage.NotChecked = append(report.Coverage.NotChecked, "dbt column lineage of some models (partial; see warnings)")
				report.Warnings = append(slices.Clone(report.Warnings), lin.Warning)
			default:
				cov.Status = "ok"
			}
		}
		report.Coverage.CompiledLineage = cov
	}
	if deps.ProdTarget != nil {
		toProdTables(report, deps.ProdTarget)
	}
	return report, nil
}

func buildCoverage(wh string, against []string, res *Result, deps Deps, inRepo readerChecks) *Coverage {
	lineageSource := "dataplex"
	switch wh {
	case project.Databricks:
		lineageSource = "unity_catalog"
	case project.Snowflake:
		lineageSource = "account_usage"
	}
	lineageProjects := slices.Clone(against)
	if ep, ok := deps.Readers.(extraProjectLister); ok {
		for _, p := range ep.ExtraProjects() {
			if p != "" && !slices.Contains(lineageProjects, p) {
				lineageProjects = append(lineageProjects, p)
			}
		}
	}
	slices.Sort(lineageProjects)

	var lineageStatus string
	total := res.lineageOK + res.lineagePartial + res.lineageFailed
	switch {
	case total == 0:
		lineageStatus = "skipped"
		lineageProjects = nil
	case res.lineagePartial == 0 && res.lineageFailed == 0:
		lineageStatus = "ok"
	case res.lineageOK == 0 && res.lineagePartial == 0:
		lineageStatus = "failed"
	default:
		lineageStatus = "partial"
	}

	cov := &Coverage{
		Lineage: &LineageCoverage{
			Source:   lineageSource,
			Projects: lineageProjects,
			Status:   lineageStatus,
			Denied:   res.lineageDenied,
		},
	}
	if !deps.OnDemand || deps.VerifyOnDemand {
		var staticModels []string
		for _, t := range res.AtRisk {
			if t.SchemaFrom == SchemaFromSQL {
				name := t.Table
				if deps.ProdTarget != nil {
					name = cmp.Or(deps.ProdTarget(name), name)
				}
				staticModels = append(staticModels, ShortTable(name))
			}
		}
		if len(staticModels) > 0 {
			cov.NotChecked = append(cov.NotChecked,
				fmt.Sprintf("column types for %s (dry run denied; dropped columns checked from SQL SELECT list only)", strings.Join(staticModels, ", ")))
		}
		cov.ProjectReaders = &ProjectReadersCoverage{
			FromLineage: inRepo.fromLineage,
			Candidates:  inRepo.candidates,
			Verified:    inRepo.verified,
		}
		if len(inRepo.capped) > 0 {
			shown := inRepo.capped
			suffix := ""
			if len(shown) > 5 {
				suffix = fmt.Sprintf(", +%d more", len(shown)-5)
				shown = shown[:5]
			}
			cov.NotChecked = append(cov.NotChecked,
				fmt.Sprintf("%d in-repo reader check(s) skipped due to %d-run cap (%s%s)", len(inRepo.capped), maxVerifyReaders, strings.Join(shown, ", "), suffix))
		}
		if inconclusive := inRepo.candidates - len(inRepo.capped) - inRepo.verified; inconclusive > 0 {
			cov.NotChecked = append(cov.NotChecked,
				fmt.Sprintf("%d in-repo reader dry-run check(s) were inconclusive (see readers without checked)", inconclusive))
		}
	}
	if qh, ok := deps.Readers.(queryHistoryCoverageReporter); ok {
		if info := qh.QueryHistoryCoverage(); info != nil {
			cov.QueryHistory = &QueryHistoryCoverage{
				Projects: info.Projects,
				Days:     info.Days,
				BilledIn: info.BilledIn,
				Status:   info.Status,
			}
		} else {
			cov.QueryHistory = &QueryHistoryCoverage{Status: "off"}
		}
	}
	if vr, ok := deps.Readers.(viewsCoverageReporter); ok {
		if info := vr.ViewsCoverage(); info != nil {
			cov.Views = &ViewsCoverage{
				Projects: info.Projects,
				BilledIn: info.BilledIn,
				Status:   info.Status,
			}
		} else {
			cov.Views = &ViewsCoverage{Status: "off"}
		}
	}

	switch wh {
	case project.Databricks:
		cov.Limits = append(cov.Limits, "non-Databricks consumers")
		if deps.OnDemand && !deps.VerifyOnDemand && len(res.AtRisk) > 0 {
			cov.NotChecked = append(cov.NotChecked, "in-repo reader dry-run verification (skipped on on-demand warehouse)")
		}
	case project.Snowflake:
		cov.Limits = append(cov.Limits, "non-Snowflake consumers")
		if deps.OnDemand && !deps.VerifyOnDemand && len(res.AtRisk) > 0 {
			cov.NotChecked = append(cov.NotChecked, "in-repo reader dry-run verification (skipped on on-demand warehouse)")
		}
	default:
		viewsCovered := cov.Views != nil && (cov.Views.Status == "ok" || cov.Views.Status == "skipped")
		if !viewsCovered {
			if cov.Views != nil && cov.Views.Status == "failed" {
				cov.NotChecked = append(cov.NotChecked, "BigQuery view definitions without Dataplex lineage (failed; see warnings)")
			} else if cov.Views != nil && cov.Views.Status == "partial" {
				cov.NotChecked = append(cov.NotChecked, "some BigQuery view definitions (partial; see warnings)")
				cov.Limits = append(cov.Limits, "BigQuery views in projects outside views.projects")
			} else {
				cov.Limits = append(cov.Limits, "views without Dataplex lineage (e.g. created outside DDL jobs)")
			}
		} else if cov.Views.Status == "ok" {
			cov.Limits = append(cov.Limits, "BigQuery views in projects outside views.projects")
		}
		cov.Limits = append(cov.Limits,
			"non-BigQuery consumers",
			"readers two or more hops downstream of a propagated type change",
		)
		if cov.QueryHistory != nil {
			switch cov.QueryHistory.Status {
			case "off":
				cov.NotChecked = append(cov.NotChecked, "BigQuery query history (queryHistoryProjects is not set)")
			case "failed":
				cov.NotChecked = append(cov.NotChecked, "BigQuery query history (failed; see warnings)")
			case "partial":
				cov.NotChecked = append(cov.NotChecked, "some BigQuery query-history projects (partial; see warnings)")
			}
			if cov.QueryHistory.Status != "off" {
				cov.Limits = append(cov.Limits, "BigQuery query history in other regions or projects outside queryHistory.projects")
			}
		}
	}
	return cov
}

// markGraphs sets Graph on the readers that are property graphs of g.
func markGraphs(tables []Table, g *project.Graph) {
	mark := func(rs []Reader) {
		for i := range rs {
			if a := g.Actions[project.ActionID(rs[i].Table)]; a != nil && a.Kind == project.KindPropertyGraph {
				rs[i].Graph = true
			}
		}
	}
	for i := range tables {
		mark(tables[i].Readers)
		for j := range tables[i].Columns {
			mark(tables[i].Columns[j].Readers)
		}
	}
}

// readBy is the actions of g that read table, assertions aside.
func readBy(g *project.Graph, table string) []string {
	var out []string
	for _, a := range g.Dependents(project.ActionID(table)) {
		if a != nil && a.Kind != project.KindAssertion {
			out = append(out, string(a.ID))
		}
	}
	return out
}

// prodTarget sets c's Target, or says why it has none.
func (deps Deps) prodTarget(c *Candidate) bool {
	if deps.ProdTarget == nil {
		return true
	}
	c.Target = deps.ProdTarget(c.Table)
	if c.Target == "" {
		c.UncheckedReason = "its prod table is unknown: nothing in the compile with prodCompilerOptions matches it"
		return false
	}
	return true
}

// dryRunIn is the one project the changed actions dry run in, "" for none
// or more than one.
func dryRunIn(g *project.Graph, changed []changes.Changed) string {
	in := ""
	for _, c := range changed {
		proj, _ := g.DryRunTarget(g.Actions[c.ID])
		if proj == "" || (in != "" && in != proj) {
			return ""
		}
		in = proj
	}
	return in
}

// projectsOf is the projects of the tables the candidates were compared
// with, sorted. With prod targets, a candidate without one wasn't.
func projectsOf(candidates []Candidate, prodTargets bool) []string {
	var projects []string
	for _, c := range candidates {
		if prodTargets && c.Target == "" {
			continue
		}
		if p := tableProject(c.target()); p != "" && !slices.Contains(projects, p) {
			projects = append(projects, p)
		}
	}
	slices.Sort(projects)
	return projects
}

// tableProject is the project of a project.dataset.table.
func tableProject(table string) string {
	p, _, _ := strings.Cut(table, ".")
	return p
}

// toProdTables names the report's tables, and the readers that are
// actions of the project, by their prod tables, which is what was
// compared and what the readers read.
func toProdTables(r *Report, prodTarget func(string) string) {
	rename := func(table *string) {
		if p := prodTarget(*table); p != "" {
			*table = p
		}
	}
	readers := func(rs []Reader) {
		for i := range rs {
			rename(&rs[i].Table)
			if rs[i].RenamedFrom != "" {
				rename(&rs[i].RenamedFrom)
			}
			for k := range rs[i].Via {
				rename(&rs[i].Via[k])
			}
		}
	}
	for _, ts := range [][]Table{r.AtRisk, r.Safe, r.New} {
		for i := range ts {
			rename(&ts[i].Table)
			if ts[i].RenamedFrom != "" {
				rename(&ts[i].RenamedFrom)
			}
			if ts[i].RenamedTo != "" {
				rename(&ts[i].RenamedTo)
			}
			readers(ts[i].Readers)
			for j := range ts[i].ReadBy {
				rename(&ts[i].ReadBy[j])
			}
			for j := range ts[i].Columns {
				readers(ts[i].Columns[j].Readers)
			}
		}
	}
	for i := range r.Unchecked {
		rename(&r.Unchecked[i].Table)
		if r.Unchecked[i].RenamedFrom != "" {
			rename(&r.Unchecked[i].RenamedFrom)
		}
		if r.Unchecked[i].RenamedTo != "" {
			rename(&r.Unchecked[i].RenamedTo)
		}
	}
}

// ahead starts f and returns a func that waits for what it returns.
func ahead[T any](f func() T) func() T {
	var v T
	done := make(chan struct{})
	go func() {
		defer close(done)
		v = f()
	}()
	return func() T {
		<-done
		return v
	}
}

type dryRunResult struct {
	check *warehouse.Check
	err   error
}

// baseResult is the result of baseSchema.
type baseResult struct {
	cols        []warehouse.Column
	own, strict bool
	key         []string
}

// check reads a changed table's prod schema and dry runs it, both at once
// where a dry run is free and the table likely exists. A new action
// with no table has nothing to compare, and isn't dry run.
func check(ctx context.Context, c changes.Changed, a *project.Action, g *project.Graph, branchChanged map[project.ActionID]bool, deps Deps) Candidate {
	wh := cmp.Or(deps.Warehouse, g.Warehouse, project.BigQuery)
	cand := Candidate{Table: string(c.ID), FileName: c.FileName, Type: c.Type, New: c.IsNew(), RenamedFrom: string(c.RenamedFrom), Dbt: a != nil && a.DbtName != nil, Warehouse: wh}
	cand.OwnRun, cand.StrictSchema, cand.UniqueKey = incrementalRun(a)
	if !deps.prodTarget(&cand) {
		return cand
	}
	queries := a.DryRunQueriesWith(project.DryRunOptions{DisablePreOps: deps.DisablePreOps}) // an incremental table's first is its full rebuild, whose schema the table gets
	proj, location := g.DryRunTarget(a)
	dryRun := func() dryRunResult {
		dr, err := dryRunCheck(ctx, proj, location, a, queries, g, branchChanged, deps)
		return dryRunResult{dr, err}
	}
	base := func() (b baseResult) {
		b.cols, b.own, b.strict, b.key = baseSchema(ctx, c.ID, deps)
		return b
	}
	if !cand.New && !deps.OnDemand && a.Kind != project.KindOperation && !strings.EqualFold(a.Language, "python") && len(queries) > 0 && proj != "" {
		dryRun = ahead(dryRun)
		if deps.BaseReady && len(branchChanged) <= dryRunBatch/2 { // two dry runs a model
			base = ahead(base)
		}
	}
	prod, err := deps.Schema(ctx, cand.target())
	if err != nil {
		cand.UncheckedReason = cand.target() + " could not be read: " + errorText(err)
		return cand
	}
	if len(prod) == 0 && cand.New && cand.RenamedFrom != "" {
		// Its table is yet to be built: what it replaces is the table of
		// the action it was renamed from.
		old := Candidate{Table: cand.RenamedFrom}
		if deps.prodTarget(&old) {
			if prod, err = deps.Schema(ctx, old.target()); err != nil {
				cand.UncheckedReason = "renamed from " + ShortTable(cand.RenamedFrom) + ", and " + old.target() + " could not be read: " + errorText(err)
				return cand
			}
			if len(prod) > 0 {
				cand.Target, cand.FromOld = old.target(), true
			}
		}
	}
	if len(prod) == 0 {
		if cand.New {
			cand.NoTable = true
			return cand
		}
		cand.UncheckedReason = "no table in " + tableProject(cand.target()) + " yet"
		return cand
	}
	if a.Kind == project.KindOperation {
		cand.UncheckedReason = "operation: a dry run of a script has no schema"
		return cand
	}
	if strings.EqualFold(a.Language, "python") {
		cand.UncheckedReason = "python model: a dry run of Python code has no SQL schema"
		return cand
	}
	switch {
	case len(queries) == 0:
		cand.UncheckedReason = "nothing to dry run"
		return cand
	case proj == "":
		cand.UncheckedReason = "no project to dry run in: set defaultProject"
		return cand
	}
	res := dryRun()
	dr, err := res.check, res.err
	if err != nil {
		if (wh == "" || wh == project.BigQuery) && isAccessDenied(err) {
			cand.AccessDenied = errorText(err)
			if cols, ok := staticColumns(a, queries, prod); ok {
				cand.Prod, cand.Dev, cand.SchemaFrom = prod, cols, SchemaFromSQL
				if len(diffStaticDrops(cols, prod)) == 0 {
					// Escalate-only rule: static SQL may raise a model to
					// at-risk, but must never mark it safe.
					cand.UncheckedReason = staticKeepsColumnsReason(cand.AccessDenied)
					return cand
				}
				switch {
				case cand.FromOld:
					cand.Base, cand.BaseOwnRun, cand.BaseStrictSchema, cand.BaseUniqueKey = baseStaticSchema(ctx, c.RenamedFrom, prod, deps)
				case !cand.New:
					cand.Base, cand.BaseOwnRun, cand.BaseStrictSchema, cand.BaseUniqueKey = baseStaticSchema(ctx, c.ID, prod, deps)
				}
				return cand
			}
		}
		cand.UncheckedReason = "dry run failed: " + errorText(err)
		return cand
	}
	var dev []warehouse.Column
	for _, f := range dr.Schema {
		if f.Name != "" {
			dev = append(dev, f)
		}
	}
	if len(dev) == 0 {
		cand.UncheckedReason = "the dry run returned no schema"
		return cand
	}
	cand.Prod, cand.Dev = prod, dev
	switch {
	case len(DiffSchemasFor(wh, dev, prod)) == 0:
	case cand.FromOld:
		cand.Base, cand.BaseOwnRun, cand.BaseStrictSchema, cand.BaseUniqueKey = baseSchema(ctx, c.RenamedFrom, deps)
	case !cand.New:
		b := base()
		cand.Base, cand.BaseOwnRun, cand.BaseStrictSchema, cand.BaseUniqueKey = b.cols, b.own, b.strict, b.key
	}
	return cand
}

// incrementalRun says whether a's incremental run fails on a dropped column
// (ownRun), fails on any schema change including retypes (strict), and
// returns its merge uniqueKey / unique_key.
//
//   - Dataform: default / IGNORE / EXTEND / FAIL all query the existing
//     table's columns on incremental runs, so dropping a column breaks the
//     run; only SYNCHRONIZE alters the target table to drop removed columns.
//     FAIL also fails on retypes.
//   - dbt: default / ignore / fail use existing_relation's columns or abort,
//     so dropping a column breaks the run; append_new_columns and
//     sync_all_columns do not. fail also fails on retypes. unique_key is
//     ignored for append and insert_overwrite strategies.
func incrementalRun(a *project.Action) (ownRun, strict bool, uniqueKey []string) {
	if a == nil || a.Kind != project.KindIncremental {
		return false, false, nil
	}
	if a.DbtName != nil {
		osc := strings.ToLower(strings.TrimSpace(a.OnSchemaChange))
		ownRun = osc != "append_new_columns" && osc != "sync_all_columns"
		strict = osc == "fail"
		strat := strings.ToLower(strings.TrimSpace(a.IncrementalStrategy))
		if strat != "append" && strat != "insert_overwrite" {
			uniqueKey = a.UniqueKey
		}
		return ownRun, strict, uniqueKey
	}
	osc := strings.ToUpper(strings.TrimSpace(a.OnSchemaChange))
	ownRun = osc != "SYNCHRONIZE"
	strict = osc == "FAIL"
	return ownRun, strict, a.UniqueKey
}

// baseSchema is the schema of a dry run of action id as it is at the
// merge-base, with its incrementalRun; nil when there is no telling: no base, an
// action it doesn't have or can't dry run, or a dry run that fails.
func baseSchema(ctx context.Context, id project.ActionID, deps Deps) ([]warehouse.Column, bool, bool, []string) {
	if deps.Base == nil {
		return nil, false, false, nil
	}
	g, err := deps.Base(ctx)
	if err != nil || g == nil {
		return nil, false, false, nil
	}
	a := g.Actions[id]
	if a == nil || a.Kind == project.KindOperation {
		return nil, false, false, nil
	}
	queries := a.DryRunQueriesWith(project.DryRunOptions{DisablePreOps: deps.DisablePreOps})
	proj, location := g.DryRunTarget(a)
	if len(queries) == 0 || proj == "" {
		return nil, false, false, nil
	}
	dr, err := dryRunCheck(ctx, proj, location, a, queries, nil, nil, deps)
	if err != nil {
		return nil, false, false, nil
	}
	var base []warehouse.Column
	for _, f := range dr.Schema {
		if f.Name != "" {
			base = append(base, f)
		}
	}
	own, strict, key := incrementalRun(a)
	return base, own, strict, key
}

// dryRunCheck plans a's schema query; on BigQuery, when BigQuery refuses a
// DML statement in pre_operations because the caller has read-only access,
// it retries without those DML statements (as cost.Run does). When a dry run
// fails because an upstream table or column added/changed on this branch does
// not exist in prod yet, it retries with changed in-branch upstream tables
// substituted as subqueries.
func dryRunCheck(ctx context.Context, proj, location string, a *project.Action, queries []project.DryRunQuery, g *project.Graph, branchChanged map[project.ActionID]bool, deps Deps) (*warehouse.Check, error) {
	baseSQL := checkSQL(a, queries, deps)
	dr, err := deps.DryRun(ctx, proj, location, baseSQL)
	if err != nil {
		if !deps.OnDemand {
			if _, _, denied := project.WriteDenied(errorText(err)); denied {
				if lean, ok := queries[0].WithoutDML(); ok {
					if leanDR, leanErr := deps.DryRun(ctx, proj, location, lean.SQL); leanErr == nil {
						return leanDR, nil
					}
				}
			}
		}
		if len(branchChanged) > 1 && isMissingTableOrColumn(errorText(err)) {
			if swapped, ok := swapBranchTables(baseSQL, a.ID, g, branchChanged, 3); ok {
				if subDR, subErr := deps.DryRun(ctx, proj, location, swapped); subErr == nil {
					return subDR, nil
				}
			}
		}
	}
	return dr, err
}

func isMissingTableOrColumn(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "not found: table") ||
		strings.Contains(low, "not found: view") ||
		strings.Contains(low, "unrecognized name:") ||
		strings.Contains(low, "not found inside") ||
		strings.Contains(low, "does not exist in") ||
		strings.Contains(low, "in using clause not found") ||
		// Databricks / Spark SQL
		strings.Contains(low, "table_or_view_not_found") ||
		strings.Contains(low, "unresolved_column") ||
		strings.Contains(low, "field_not_found") ||
		strings.Contains(low, "no such struct field") ||
		strings.Contains(low, "cannot be resolved") ||
		strings.Contains(low, "cannot resolve '") ||
		(strings.Contains(low, "table or view") && strings.Contains(low, "cannot be found")) ||
		// Snowflake
		strings.Contains(low, "invalid identifier") ||
		strings.Contains(low, "does not exist or not authorized")
}

// isAccessDenied reports whether err is a BigQuery permission refusal (HTTP
// 403 or a non-APIError access-denied message). Non-403 APIErrors (e.g. 400
// SQL syntax/column errors) and 403 quota/rate errors return false.
func isAccessDenied(err error) bool {
	if err == nil {
		return false
	}
	var api *warehouse.APIError
	if errors.As(err, &api) && api.Status != http.StatusForbidden {
		return false
	}
	msg := errorText(err)
	if len(deferral.AccessDenied(msg)) > 0 {
		return true
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "access denied") ||
		strings.Contains(low, "accessdenied") ||
		strings.Contains(low, "does not have permission to query table") ||
		(strings.Contains(low, "permission ") && strings.Contains(low, " denied"))
}

// deniedTableNames extracts unique project.dataset.table names from BigQuery
// "Access Denied: Table project:dataset.table" errors in msg.
func deniedTableNames(msg string) []string {
	targets := deferral.AccessDenied(msg)
	if len(targets) == 0 {
		return nil
	}
	var out []string
	for _, t := range targets {
		name := t.Database + "." + t.Schema + "." + t.Name
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// staticColumns parses a's outermost SELECT list into name-only columns when
// the query has an unambiguous projection list with at least one column in
// common with prod (sanity guard against misparses).
func staticColumns(a *project.Action, queries []project.DryRunQuery, prod []warehouse.Column) ([]warehouse.Column, bool) {
	if a == nil || len(prod) == 0 {
		return nil, false
	}
	sql := strings.TrimSpace(a.Query)
	if sql == "" && len(queries) > 0 {
		sql = queries[0].SQL
	}
	names, ok := selectNames(sql)
	if !ok || len(names) == 0 {
		return nil, false
	}
	prodNames := make(map[string]bool, len(prod))
	for _, p := range prod {
		prodNames[strings.ToLower(p.Name)] = true
	}
	overlap := false
	cols := make([]warehouse.Column, len(names))
	for i, name := range names {
		if prodNames[strings.ToLower(name)] {
			overlap = true
		}
		cols[i] = warehouse.Column{Name: name}
	}
	if !overlap {
		return nil, false
	}
	return cols, true
}

// diffStaticDrops returns top-level Dropped columns that prod has and dev's
// statically parsed column names do not. Types and nested STRUCT fields are
// never compared statically.
func diffStaticDrops(dev, prod []warehouse.Column) []ColumnImpact {
	byName := make(map[string]bool, len(dev))
	for _, f := range dev {
		byName[strings.ToLower(f.Name)] = true
	}
	var out []ColumnImpact
	for _, p := range prod {
		if !byName[strings.ToLower(p.Name)] {
			out = append(out, ColumnImpact{Column: p.Name, Change: ColumnChange{Kind: Dropped}})
		}
	}
	return out
}

func staticKeepsColumnsReason(accessErr string) string {
	if tables := deniedTableNames(accessErr); len(tables) > 0 {
		return "dry run denied on `" + strings.Join(tables, "`, `") + "`; by name its SQL keeps every prod column; types not checked"
	}
	return "dry run denied; by name its SQL keeps every prod column; types not checked"
}

// baseStaticSchema parses action id at the merge-base statically for OnBase
// comparison when the head action fell back to static SELECT-list parsing.
func baseStaticSchema(ctx context.Context, id project.ActionID, prod []warehouse.Column, deps Deps) ([]warehouse.Column, bool, bool, []string) {
	if deps.Base == nil {
		return nil, false, false, nil
	}
	g, err := deps.Base(ctx)
	if err != nil || g == nil {
		return nil, false, false, nil
	}
	a := g.Actions[id]
	if a == nil || a.Kind == project.KindOperation {
		return nil, false, false, nil
	}
	cols, ok := staticColumns(a, a.DryRunQueriesWith(project.DryRunOptions{DisablePreOps: deps.DisablePreOps}), prod)
	if !ok {
		return nil, false, false, nil
	}
	own, strict, key := incrementalRun(a)
	return cols, own, strict, key
}
