package main

import (
	"context"
	"os"
	"strings"
	"sync"

	"github.com/ashish10alex/xf/internal/warehouse"
)

// billingProject returns the GCP project to bill fallback read-only BigQuery
// check jobs (cost/impact dry runs and INFORMATION_SCHEMA.JOBS scans) to:
// GOOGLE_CLOUD_PROJECT, then the warehouse's BillingProject() (ADC quota
// project or service account project_id), then DefaultProject(), then fallback
// (typically the dev compile's defaultProject).
func billingProject(ctx context.Context, bq func(context.Context) (warehouse.Warehouse, error), fallback string) string {
	if p := strings.TrimSpace(os.Getenv("GOOGLE_CLOUD_PROJECT")); p != "" {
		return p
	}
	if bq != nil {
		if w, err := bq(ctx); err == nil && w != nil {
			if bp, ok := w.(warehouse.BillingProjecter); ok {
				if p := strings.TrimSpace(bp.BillingProject()); p != "" {
					return p
				}
			}
			if p := strings.TrimSpace(w.DefaultProject()); p != "" {
				return p
			}
		}
	}
	return strings.TrimSpace(fallback)
}

// billingDryRunner wraps a BigQuery dryRunFunc so dry runs try the requested
// project first (preserving default-project SQL name resolution and engine
// dry-run cache hits), and stickily switch to a lazily-resolved billing
// project when the requested project refuses bigquery.jobs.create (403).
// Note: once switched, any unqualified dataset.table reference resolves against
// the fallback project (compiled Dataform/dbt SQL is fully qualified).
type billingDryRunner struct {
	base    dryRunFunc
	resolve func(context.Context) string

	mu       sync.Mutex
	resolved bool
	fallback string
	denied   map[string]bool
	switched map[string]bool
}

func newBillingDryRunner(base dryRunFunc, resolve func(context.Context) string) *billingDryRunner {
	return &billingDryRunner{
		base:     base,
		resolve:  resolve,
		denied:   map[string]bool{},
		switched: map[string]bool{},
	}
}

func (b *billingDryRunner) resolveBilling(ctx context.Context) string {
	b.mu.Lock()
	if b.resolved {
		fb := b.fallback
		b.mu.Unlock()
		return fb
	}
	b.mu.Unlock()

	var fb string
	if b.resolve != nil {
		fb = strings.TrimSpace(b.resolve(ctx))
	}

	b.mu.Lock()
	if !b.resolved {
		b.fallback = fb
		b.resolved = true
	}
	fb = b.fallback
	b.mu.Unlock()
	return fb
}

func (b *billingDryRunner) isDenied(project string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.denied[project]
}

func (b *billingDryRunner) markDenied(project string) {
	if project == "" {
		return
	}
	b.mu.Lock()
	b.denied[project] = true
	b.mu.Unlock()
}

func (b *billingDryRunner) recordSwitch(project string) {
	if project == "" {
		return
	}
	b.mu.Lock()
	b.switched[project] = true
	b.mu.Unlock()
}

// run executes a dry run in project first; on a bigquery.jobs.create (403)
// denial, it stickily switches to the lazily-resolved billing project and
// returns the fallback's result or error verbatim (preserving tables.updateData
// for leftOutDML and real SQL 400 errors).
func (b *billingDryRunner) run(ctx context.Context, project, location, sql string) (*warehouse.Check, error) {
	if b.isDenied(project) {
		if fb := b.resolveBilling(ctx); fb != "" && fb != project {
			chk, err := b.base(ctx, fb, location, sql)
			if err == nil || !warehouse.IsJobsCreateDenied(err) {
				b.recordSwitch(fb)
			}
			return chk, err
		}
	}

	chk, err := b.base(ctx, project, location, sql)
	if err == nil || !warehouse.IsJobsCreateDenied(err) {
		return chk, err
	}

	fb := b.resolveBilling(ctx)
	if fb == "" || fb == project {
		return chk, err
	}
	b.markDenied(project)
	retryChk, retryErr := b.base(ctx, fb, location, sql)
	if retryErr == nil || !warehouse.IsJobsCreateDenied(retryErr) {
		b.recordSwitch(fb)
	}
	return retryChk, retryErr
}

// billedIn returns the single fallback billing project dry runs switched to,
// or "" when no fallback occurred (or multiple fallback projects were used).
func (b *billingDryRunner) billedIn() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.switched) != 1 {
		return ""
	}
	for p := range b.switched {
		return p
	}
	return ""
}
