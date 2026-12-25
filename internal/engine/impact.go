package engine

import (
	"context"
	"errors"
	"time"

	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/impact"
	"github.com/ashish10alex/xf/internal/project"
)

// impactTimeout bounds one column impact check: dry runs of every changed
// table and a few lineage searches per changed column.
const impactTimeout = 30 * time.Minute

// ErrNoImpact is returned by ColumnImpact when it is off.
var ErrNoImpact = errors.New("column impact is not available")

// ImpactFunc works out the column impact of res, a diff of g against the
// merge-base, as req asks, telling progress how far it got (see
// impact.Run). g is the graph the working tree's Changed Actions were worked
// out from; nil for the pushed commit's, whose compile is res.HeadJSON.
type ImpactFunc func(ctx context.Context, req ImpactRequest, res *changes.Result, g *project.Graph, progress func(impact.Progress)) (*impact.Report, error)

// ImpactRequest asks for the column impact of the Changed Actions.
type ImpactRequest struct {
	// DefaultBranch and Head are as for changes.Request.
	DefaultBranch string       `json:"defaultBranch"`
	Head          changes.Head `json:"head"`
	// Refresh checks again even when a report on the same changes is
	// cached.
	Refresh bool `json:"refresh,omitempty"`
	// DevCompilerOptions are the compiler options of the user's dev runs,
	// whose lineage is folded into the actions they run; "" folds none.
	DevCompilerOptions string `json:"devCompilerOptions,omitempty"`
	// ProdCompilerOptions are the compiler options of the project's prod
	// runs, whose tables the changes are compared with; "" compares with
	// the default targets.
	ProdCompilerOptions string `json:"prodCompilerOptions,omitempty"`
	// DbtProdTarget is the profile target of a dbt project's prod runs:
	// the changes are compiled with it and compared with the tables it
	// builds; "" compares with the tables of the target xf compiles with.
	DbtProdTarget string `json:"dbtProdTarget,omitempty"`
	// DbtColumnLineage also reads the column lineage dbt v2 works out at the
	// merge-base (see impact.Deps.Compiled).
	DbtColumnLineage bool `json:"dbtColumnLineage,omitempty"`
	// LineageProjects is a comma-separated list of extra GCP projects to
	// search in Dataplex Data Lineage alongside each table's project.
	LineageProjects string `json:"lineageProjects,omitempty"`
	// QueryHistoryProjects, QueryHistoryDays and QueryHistoryMaxGB configure
	// SELECT-only external/BI consumer discovery from warehouse query history.
	QueryHistoryProjects string `json:"queryHistoryProjects,omitempty"`
	QueryHistoryDays     string `json:"queryHistoryDays,omitempty"`
	QueryHistoryMaxGB    string `json:"queryHistoryMaxGB,omitempty"`
	// Unset is the setting that picks the tables compared with,
	// "prodCompilerOptions" or "dbtProdTarget", when the caller has it set
	// nowhere, not even to "": the report then says it compared with the
	// default targets (impact.Report.Unset).
	Unset string `json:"unset,omitempty"`
	// DisableDryRunPreOps omits Dataform pre_operations from dry-run scripts.
	DisableDryRunPreOps bool `json:"disableDryRunPreOps,omitempty"`
}

type impactKey struct {
	branch               string
	head                 changes.Head
	dev                  string
	prod                 string
	dbt                  string
	dbtLineage           bool
	lineageProjects      string
	queryHistoryProjects string
	queryHistoryDays     string
	queryHistoryMaxGB    string
	disableDryRunPreOps  bool
	// suggestProd: the check looks for a likely prod project too
	// (impact.Report.LikelyProd), as prodCompilerOptions is unset.
	suggestProd bool
}

// impactRun is one column impact check.
type impactRun = checkRun[impact.Report, impact.Progress]

// ColumnImpact works out the column impact of the Changed Actions req asks
// for: the columns they drop or retype against the tables in BigQuery, and
// who reads them (see package impact). The Changed Actions are worked out as
// ChangedActions does with Compile, so it refuses while the working tree
// has compile errors. A report is kept per branch and head: asked again, it
// is returned at once, marked stale when the changes have moved on since,
// until req.Refresh checks again. A check under way is joined rather than
// started twice, and carries on when the caller stops waiting, so the next
// caller finds it. progress, when not nil, hears how far it got.
func (e *Engine) ColumnImpact(ctx context.Context, req ImpactRequest, progress func(impact.Progress)) (*impact.Report, error) {
	if e.cfg.Impact == nil {
		return nil, ErrNoImpact
	}
	res, g, err := e.changedActions(ctx, changes.Request{DefaultBranch: req.DefaultBranch, Head: req.Head, Compile: true})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("the base was not compiled")
	}
	sig := checkSignature(res, g)
	key := impactKey{req.DefaultBranch, req.Head, req.DevCompilerOptions, req.ProdCompilerOptions, req.DbtProdTarget, req.DbtColumnLineage, req.LineageProjects, req.QueryHistoryProjects, req.QueryHistoryDays, req.QueryHistoryMaxGB, req.DisableDryRunPreOps, req.Unset == config.KeyProdCompilerOptions}

	e.mu.Lock()
	run := e.impacts[key]
	if !key.suggestProd { // one that looked for it serves too
		with := key
		with.suggestProd = true
		if w := e.impacts[with]; w != nil && (run == nil || run.sig != sig && w.sig == sig) {
			run = w
		}
	}
	if run == nil || req.Refresh && (run.sig != sig || !run.running()) {
		run = e.startImpact(key, sig, req, res, g)
	}
	e.mu.Unlock()

	report, err := run.wait(ctx, progress)
	if err != nil {
		return nil, err
	}
	// The report is kept for callers with other settings: say it of a copy.
	r := report.WithUnset(req.Unset)
	r.Stale = report.Signature != sig
	return r, nil
}

// startImpact starts checking the impact of res and makes it key's run.
// Call it with e.mu held.
func (e *Engine) startImpact(key impactKey, sig string, req ImpactRequest, res *changes.Result, g *project.Graph) *impactRun {
	run := newCheckRun[impact.Report, impact.Progress](sig)
	e.impacts[key] = run
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), impactTimeout)
		defer cancel()
		report, err := e.cfg.Impact(ctx, req, res, g, run.publish)
		if err == nil && report == nil {
			err = errors.New("column impact returned no report")
		}
		if err == nil {
			r := *report
			r.Signature = sig
			report = &r
		}
		run.mu.Lock()
		run.report, run.err = report, err
		run.mu.Unlock()
		if err != nil {
			// A failed check is never kept: the next request tries again.
			e.mu.Lock()
			if e.impacts[key] == run {
				delete(e.impacts, key)
			}
			e.mu.Unlock()
		}
		close(run.done)
	}()
	return run
}
