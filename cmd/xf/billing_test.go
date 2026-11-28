package main

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ashish10alex/xf/internal/warehouse"
)

type stubBillingWH struct {
	warehouse.Warehouse
	quota   string
	billing string
}

func (s stubBillingWH) DefaultProject() string { return s.quota }
func (s stubBillingWH) BillingProject() string { return s.billing }

func TestBillingProjectPrecedence(t *testing.T) {
	ctx := context.Background()
	bq := func(quota, billing string) func(context.Context) (warehouse.Warehouse, error) {
		return func(context.Context) (warehouse.Warehouse, error) {
			return stubBillingWH{quota: quota, billing: billing}, nil
		}
	}

	// 1. GOOGLE_CLOUD_PROJECT wins over ADC billing project and compile fallback.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "env-dev")
	if got := billingProject(ctx, bq("adc-quota", "adc-billing"), "compile-prod"); got != "env-dev" {
		t.Fatalf("got %q, want env-dev", got)
	}

	// 2. BillingProject() (e.g. SA key project_id) wins over compile fallback even when QuotaProject is empty.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	if got := billingProject(ctx, bq("", "sa-home-dev"), "compile-prod"); got != "sa-home-dev" {
		t.Fatalf("got %q, want sa-home-dev", got)
	}

	// 3. Compile fallback is used when neither env var nor ADC exposes a project.
	if got := billingProject(ctx, bq("", ""), "compile-dev"); got != "compile-dev" {
		t.Fatalf("got %q, want compile-dev", got)
	}
}

func TestBillingDryRunnerTriesRequestedFirstAndSwitchesStickilyOnJobsCreate403(t *testing.T) {
	ctx := context.Background()

	// 1. Normal user with access: runs in requested project, never calls resolve, billedIn stays empty.
	var resolveCalls atomic.Int32
	var seen []string
	drOK := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		seen = append(seen, project)
		return &warehouse.Check{Bytes: 1024}, nil
	}, func(context.Context) string {
		resolveCalls.Add(1)
		return "acme-dev"
	})
	chk, err := drOK.run(ctx, "acme-prod", "", "SELECT 1")
	if err != nil || chk.Bytes != 1024 {
		t.Fatalf("got %+v, %v", chk, err)
	}
	if len(seen) != 1 || seen[0] != "acme-prod" {
		t.Fatalf("seen = %v, want [acme-prod]", seen)
	}
	if resolveCalls.Load() != 0 {
		t.Fatalf("resolve called %d times on clean run, want 0 (lazy)", resolveCalls.Load())
	}
	if got := drOK.billedIn(); got != "" {
		t.Fatalf("billedIn = %q, want empty when no fallback occurred", got)
	}

	// 2. Read-only prod (bigquery.jobs.create 403): first call switches to acme-dev, second call skips acme-prod stickily.
	seen = nil
	resolveCalls.Store(0)
	drSticky := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		seen = append(seen, project)
		if project == "acme-prod" {
			return nil, &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: User does not have bigquery.jobs.create permission in project acme-prod."}
		}
		return &warehouse.Check{Bytes: 2048}, nil
	}, func(context.Context) string {
		resolveCalls.Add(1)
		return "acme-dev"
	})
	if chk, err = drSticky.run(ctx, "acme-prod", "", "SELECT 1"); err != nil || chk.Bytes != 2048 {
		t.Fatalf("first fallback failed: %+v, %v", chk, err)
	}
	if chk, err = drSticky.run(ctx, "acme-prod", "", "SELECT 2"); err != nil || chk.Bytes != 2048 {
		t.Fatalf("second sticky call failed: %+v, %v", chk, err)
	}
	if len(seen) != 3 || seen[0] != "acme-prod" || seen[1] != "acme-dev" || seen[2] != "acme-dev" {
		t.Fatalf("seen = %v, want [acme-prod acme-dev acme-dev] (sticky)", seen)
	}
	if resolveCalls.Load() != 1 {
		t.Fatalf("resolve called %d times, want 1 cached call", resolveCalls.Load())
	}
	if got := drSticky.billedIn(); got != "acme-dev" {
		t.Fatalf("billedIn = %q, want acme-dev", got)
	}

	// 3. tables.updateData 403 on prod must NOT trigger billing fallback (preserves leftOutDML retry).
	seen = nil
	drDML := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		seen = append(seen, project)
		return nil, &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: Table acme-prod:mart.orders: User does not have bigquery.tables.updateData permission"}
	}, func(context.Context) string { return "acme-dev" })
	_, err = drDML.run(ctx, "acme-prod", "", "MERGE ...")
	if err == nil || !strings.Contains(err.Error(), "tables.updateData") {
		t.Fatalf("expected tables.updateData error, got %v", err)
	}
	if len(seen) != 1 || seen[0] != "acme-prod" {
		t.Fatalf("tables.updateData triggered unexpected fallback: seen = %v", seen)
	}

	// 4. After jobs.create 403 on prod, if fallback in dev hits tables.updateData on prod table, surface tables.updateData (not jobs.create!).
	drCombo := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		if project == "acme-prod" {
			return nil, &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: User does not have bigquery.jobs.create permission in project acme-prod."}
		}
		return nil, &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: Table acme-prod:mart.orders: User does not have bigquery.tables.updateData permission"}
	}, func(context.Context) string { return "acme-dev" })
	_, err = drCombo.run(ctx, "acme-prod", "", "MERGE ...")
	if err == nil || !strings.Contains(err.Error(), "tables.updateData") {
		t.Fatalf("expected tables.updateData from fallback (for leftOutDML), got %v", err)
	}
	if got := drCombo.billedIn(); got != "acme-dev" {
		t.Fatalf("billedIn = %q, want acme-dev", got)
	}

	// 5. 401 Unauthorized must NOT trigger fallback.
	seen = nil
	dr401 := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		seen = append(seen, project)
		return nil, &warehouse.APIError{Status: http.StatusUnauthorized, Message: "Invalid Credentials"}
	}, func(context.Context) string { return "acme-dev" })
	_, err = dr401.run(ctx, "acme-prod", "", "SELECT 1")
	if err == nil || len(seen) != 1 {
		t.Fatalf("401 should not retry: seen=%v err=%v", seen, err)
	}

	// 6. Real SQL 400 error from fallback surfaces the 400 message and records billedIn.
	drSQL := newBillingDryRunner(func(_ context.Context, project, _, _ string) (*warehouse.Check, error) {
		if project == "acme-prod" {
			return nil, &warehouse.APIError{Status: http.StatusForbidden, Message: "bigquery.jobs.create denied"}
		}
		return nil, &warehouse.APIError{Status: http.StatusBadRequest, Message: "Unrecognized name: foo"}
	}, func(context.Context) string { return "acme-dev" })
	_, err = drSQL.run(ctx, "acme-prod", "", "SELECT foo")
	if err == nil || !strings.Contains(err.Error(), "Unrecognized name: foo") {
		t.Fatalf("expected SQL 400 error message from fallback, got %v", err)
	}
	if got := drSQL.billedIn(); got != "acme-dev" {
		t.Fatalf("billedIn = %q, want acme-dev", got)
	}
}
