package lineage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/warehouse"
)

func TestViewSQLReferencesTable(t *testing.T) {
	cases := []struct {
		name     string
		sql      string
		viewProj string
		want     bool
	}{
		{"backticked 3-part", "SELECT a FROM `acme-prod.marts.orders`", "acme-bi", true},
		{"separately quoted 3-part", "SELECT a FROM `acme-prod`.`marts`.`orders`", "acme-bi", true},
		{"unqualified 2-part same project", "SELECT a FROM marts.orders", "acme-prod", true},
		{"unqualified 2-part DIFFERENT project must not match", "SELECT a FROM marts.orders", "acme-bi", false},
		{"different project 3-part must not match", "SELECT a FROM `other-prod.marts.orders`", "acme-prod", false},
		{"prefix table name must not match", "SELECT a FROM `acme-prod.marts.orders_v2`", "acme-prod", false},
		{"different project with same suffix must not match", "SELECT a FROM `dev-acme-prod.marts.orders`", "acme-prod", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := viewSQLReferencesTable(tc.sql, "acme-prod", "marts", "orders", tc.viewProj)
			if got != tc.want {
				t.Errorf("viewSQLReferencesTable(%q, viewProj=%q) = %v, want %v", tc.sql, tc.viewProj, got, tc.want)
			}
		})
	}
}

func TestViewSQLHasWildcard(t *testing.T) {
	for _, tc := range []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM t", true},
		{"SELECT DISTINCT * FROM t", true},
		{"SELECT o.*, c.id FROM t o", true},
		{"SELECT `o`.*, c.id FROM t `o`", true},
		{"SELECT COUNT(*) AS n FROM t", false},
		{"SELECT price * qty AS total FROM t", false},
		{"SELECT id, amount FROM t", false},
	} {
		if got := viewSQLHasWildcard(tc.sql); got != tc.want {
			t.Errorf("viewSQLHasWildcard(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}

func TestViewDefinitionsDiscoveryFallbackDedupeAndCache(t *testing.T) {
	tables := fakeTables(map[string]string{
		"acme-prod.marts.orders": "EU",
	})
	// Dataplex already knows ext.existing_v, so viewReaders must not duplicate it.
	search := stubSearcher{
		links: []Link{
			{
				Source: &EntityReference{FullyQualifiedName: FQN("acme-prod.marts.orders"), Field: []string{"promo_code"}},
				Target: &EntityReference{FullyQualifiedName: FQN("acme-prod.ext.existing_v"), Field: []string{"promo_code"}},
			},
		},
	}
	fb := &projectFilterExec{
		fakeExec: fakeExec{
			defaultProject: "acme-dev",
			pages: map[string][]*warehouse.Page{
				"acme-dev": {
					{
						Complete: true,
						Rows: [][]any{
							// 1. Terraform-created view reading promo_code (unqualified same-project ref)
							{"acme-prod", "ext", "tf_promo_v", "SELECT order_id, promo_code FROM marts.orders WHERE promo_code IS NOT NULL"},
							// 2. Terraform-created SELECT * view
							{"acme-prod", "ext", "tf_star_v", "SELECT * FROM `acme-prod.marts.orders`"},
							// 3. View reading orders but NOT promo_code (must NOT match promo_code, MUST match TableReaders)
							{"acme-prod", "ext", "tf_unrelated_col_v", "SELECT order_id, COUNT(*) AS n FROM `acme-prod.marts.orders` GROUP BY 1"},
							// 4. View already returned by Dataplex (must NOT duplicate)
							{"acme-prod", "ext", "existing_v", "SELECT promo_code FROM `acme-prod.marts.orders`"},
							// 5. View mentioning promo_code only in a comment (must NOT match)
							{"acme-prod", "ext", "tf_comment_v", "SELECT order_id FROM `acme-prod.marts.orders` -- promo_code removed"},
							// 6. Cross-project unqualified ref to different project's marts.orders (must NOT match!)
							{"other-proj", "ext", "wrong_proj_v", "SELECT promo_code FROM marts.orders"},
						},
					},
				},
			},
		},
		denyBilling: map[string]error{
			"acme-prod": &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: User does not have bigquery.jobs.create permission in project acme-prod."},
		},
	}
	cache := NewViewReadersCache()
	src := NewSource(search, tables, nil, nil).
		WithViewDefinitions(fb, ViewReadersConfig{}, cache)

	links, err := src.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code")
	if err != nil {
		t.Fatalf("ColumnLinks error: %v", err)
	}
	byTable := map[string]ColumnLink{}
	for _, l := range links {
		if _, dup := byTable[l.Table]; dup {
			t.Errorf("duplicate link for %s in %+v", l.Table, links)
		}
		byTable[l.Table] = l
	}
	if _, ok := byTable["acme-prod.ext.tf_promo_v"]; !ok || byTable["acme-prod.ext.tf_promo_v"].DependencyType != Other {
		t.Errorf("expected tf_promo_v (OTHER), got %+v", byTable)
	}
	if _, ok := byTable["acme-prod.ext.tf_star_v"]; !ok || byTable["acme-prod.ext.tf_star_v"].DependencyType != TableOnly {
		t.Errorf("expected tf_star_v (TABLE_ONLY), got %+v", byTable)
	}
	if _, ok := byTable["acme-prod.ext.tf_unrelated_col_v"]; ok {
		t.Errorf("tf_unrelated_col_v does not read promo_code: %+v", byTable)
	}
	if _, ok := byTable["acme-prod.ext.tf_comment_v"]; ok {
		t.Errorf("tf_comment_v mentions promo_code only in comment: %+v", byTable)
	}
	if _, ok := byTable["other-proj.ext.wrong_proj_v"]; ok {
		t.Errorf("wrong_proj_v references other-proj.marts.orders, not acme-prod: %+v", byTable)
	}

	// Coverage reports ok, concrete project acme-prod, fallback billing acme-dev.
	cov := src.ViewsCoverage()
	if cov == nil || cov.Status != "ok" || strings.Join(cov.Projects, ",") != "acme-prod" || strings.Join(cov.BilledIn, ",") != "acme-dev" {
		t.Fatalf("ViewsCoverage = %+v", cov)
	}

	// TableReaders (deleted table) includes tf_unrelated_col_v too, still skips wrong_proj_v.
	tLinks, err := src.TableReaders(context.Background(), "acme-prod.marts.orders")
	if err != nil {
		t.Fatalf("TableReaders error: %v", err)
	}
	tSet := map[string]bool{}
	for _, l := range tLinks {
		tSet[l.Table] = true
	}
	if !tSet["acme-prod.ext.tf_unrelated_col_v"] || tSet["other-proj.ext.wrong_proj_v"] {
		t.Errorf("TableReaders = %+v", tLinks)
	}

	// Fresh source sharing cache preserves status=ok, projects, billedIn without running a new query.
	execFresh := &fakeExec{}
	srcCached := NewSource(search, tables, nil, nil).
		WithViewDefinitions(execFresh, ViewReadersConfig{}, cache)
	_, err = srcCached.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code")
	if err != nil {
		t.Fatal(err)
	}
	if execFresh.calls.Load() != 0 {
		t.Errorf("expected cache hit with 0 queries, got %d", execFresh.calls.Load())
	}
	covCached := srcCached.ViewsCoverage()
	if covCached == nil || covCached.Status != "ok" || strings.Join(covCached.Projects, ",") != "acme-prod" || strings.Join(covCached.BilledIn, ",") != "acme-dev" {
		t.Fatalf("cached ViewsCoverage = %+v", covCached)
	}

	// Failure is an error of the readers, a warning and status="failed".
	srcFail := NewSource(stubSearcher{}, tables, nil, nil).
		WithViewDefinitions(&fakeExec{startErr: &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: INFORMATION_SCHEMA.VIEWS"}}, ViewReadersConfig{}, nil)
	if _, err := srcFail.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code"); !OnlyViewScanFailed(err) {
		t.Fatalf("ColumnLinks error = %v, want the view scan's", err)
	}
	if _, err := srcFail.TableReaders(context.Background(), "acme-prod.marts.orders"); !OnlyViewScanFailed(err) {
		t.Fatalf("TableReaders error = %v, want the view scan's", err)
	}
	// The readers Dataplex found still come, and its own failure isn't the scan's.
	failScan := &fakeExec{startErr: &warehouse.APIError{Status: http.StatusForbidden, Message: "Access Denied: INFORMATION_SCHEMA.VIEWS"}}
	srcKnown := NewSource(search, tables, nil, nil).WithViewDefinitions(failScan, ViewReadersConfig{}, nil)
	if got, err := srcKnown.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code"); len(got) != 1 || !OnlyViewScanFailed(err) {
		t.Errorf("ColumnLinks = %+v, %v, want Dataplex's reader and the scan's error", got, err)
	}
	srcBoth := NewSource(stubSearcher{err: errors.New("lineage down")}, tables, nil, nil).WithViewDefinitions(failScan, ViewReadersConfig{}, nil)
	if _, err := srcBoth.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code"); err == nil || OnlyViewScanFailed(err) {
		t.Errorf("ColumnLinks error = %v, want Dataplex's too", err)
	}
	if covFail := srcFail.ViewsCoverage(); covFail == nil || covFail.Status != "failed" {
		t.Fatalf("failed ViewsCoverage = %+v", covFail)
	}
	if w := srcFail.Warnings(); len(w) != 1 || !strings.Contains(w[0], "metadataViewer") {
		t.Errorf("expected metadataViewer warning, got %v", w)
	}

	// 401 reports authentication failure rather than missing metadataViewer.
	src401 := NewSource(stubSearcher{}, tables, nil, nil).
		WithViewDefinitions(&fakeExec{startErr: &warehouse.APIError{Status: http.StatusUnauthorized, Message: "Invalid Credentials"}}, ViewReadersConfig{}, nil)
	_, _ = src401.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code")
	if w := src401.Warnings(); len(w) != 1 || !strings.Contains(w[0], "authentication failed") {
		t.Errorf("expected authentication failed warning on 401, got %v", w)
	}
}

// B1 regression: views Dataplex already tracks at table level (plus live
// project actions) must NOT be added by the view-definition heuristic on
// ColumnLinks, preventing false Criticals on column name collisions or c.*.
func TestViewDefinitionsSkipsDataplexTrackedViewsAndProjectActions(t *testing.T) {
	tables := fakeTables(map[string]string{
		"acme-prod.marts.orders": "EU",
	})
	// Dataplex tracks join_name_collision_v and join_star_v at table level,
	// with NO column link for orders.updated_at (they read c.updated_at / c.*).
	search := &fakeSearch{
		links: map[string][]Link{
			"acme-prod.marts.orders": {
				link("acme-prod.marts.orders", "", "acme-prod.ext.join_name_collision_v", ""),
				link("acme-prod.marts.orders", "", "acme-prod.ext.join_star_v", ""),
			},
		},
	}
	g := project.NewGraph([]*project.Action{
		{ID: "acme-prod.int.inrepo_v", Kind: project.KindView, Target: project.Target{Database: "acme-prod", Schema: "int", Name: "inrepo_v"}},
	})
	exec := &fakeExec{
		pages: map[string][]*warehouse.Page{
			"acme-prod": {
				{
					Complete: true,
					Rows: [][]any{
						{"acme-prod", "ext", "join_name_collision_v", "SELECT o.order_id, c.updated_at FROM `acme-prod.marts.orders` o JOIN `acme-prod.crm.customers` c USING (customer_id)"},
						{"acme-prod", "ext", "join_star_v", "SELECT o.order_id, c.* FROM `acme-prod.marts.orders` o JOIN `acme-prod.crm.customers` c USING (customer_id)"},
						{"acme-prod", "int", "inrepo_v", "SELECT o.updated_at FROM `acme-prod.marts.orders` o"},
						{"acme-prod", "ext", "untracked_tf_v", "SELECT o.updated_at FROM `acme-prod.marts.orders` o"},
					},
				},
			},
		},
	}
	src := NewSource(search, tables, g, nil).
		WithViewDefinitions(exec, ViewReadersConfig{}, nil)

	links, err := src.ColumnLinks(context.Background(), "acme-prod.marts.orders", "updated_at")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, l := range links {
		got[l.Table] = true
	}
	if got["acme-prod.ext.join_name_collision_v"] {
		t.Errorf("tracked Dataplex view with name collision must not be emitted: %+v", links)
	}
	if got["acme-prod.ext.join_star_v"] {
		t.Errorf("tracked Dataplex view with c.* must not be emitted: %+v", links)
	}
	if got["acme-prod.int.inrepo_v"] {
		t.Errorf("live project action must be skipped by view scan: %+v", links)
	}
	if !got["acme-prod.ext.untracked_tf_v"] {
		t.Errorf("untracked Terraform/API view should still be discovered: %+v", links)
	}
	if len(exec.starts) != 1 || !strings.Contains(exec.starts[0].SQL, "REGEXP_CONTAINS(view_definition,") {
		t.Errorf("expected REGEXP_CONTAINS prefilter SQL, got %+v", exec.starts)
	}
}

// B2 regression: a truncated INFORMATION_SCHEMA.VIEWS scan (exceeding the
// 2000-row cap) must report status="partial" both on fresh runs and cache hits.
func TestViewDefinitionsExcerptOnDataplexReaders(t *testing.T) {
	const orders = "acme-prod.marts.orders"
	search := &fakeSearch{links: map[string][]Link{
		orders:                 {link(orders, "", "acme-prod.ext.tracked_v", ""), link(orders, "", "acme-prod.int.inrepo_v", "")},
		orders + ".updated_at": {link(orders, "updated_at", "acme-prod.ext.tracked_v", "changed")},
	}}
	g := project.NewGraph([]*project.Action{
		{ID: "acme-prod.int.inrepo_v", Kind: project.KindView, Target: project.Target{Database: "acme-prod", Schema: "int", Name: "inrepo_v"}},
	})
	exec := &fakeExec{pages: map[string][]*warehouse.Page{"acme-prod": {{Complete: true, Rows: [][]any{
		{"acme-prod", "ext", "tracked_v", "SELECT updated_at AS changed FROM `acme-prod.marts.orders` WHERE region = 'EU'"},
		{"acme-prod", "int", "inrepo_v", "SELECT updated_at FROM `acme-prod.marts.orders`"},
	}}}}}
	src := NewSource(search, fakeTables(map[string]string{orders: "EU"}), g, nil).WithViewDefinitions(exec, ViewReadersConfig{}, nil)
	links, err := src.TableReaders(context.Background(), orders)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range links {
		got[l.Table] = l.Excerpt
	}
	if want := "SELECT updated_at AS changed FROM `acme-prod.marts.orders` WHERE region = ?"; got["acme-prod.ext.tracked_v"] != want {
		t.Errorf("tracked view's excerpt = %q, want %q", got["acme-prod.ext.tracked_v"], want)
	}
	if got["acme-prod.int.inrepo_v"] != "" {
		t.Errorf("a reader in the project has its file, not an excerpt: %q", got["acme-prod.int.inrepo_v"])
	}
}

func TestViewDefinitionsTruncationReportsPartialFreshAndCached(t *testing.T) {
	tables := fakeTables(map[string]string{
		"acme-prod.marts.orders": "EU",
	})
	rows := make([][]any, maxViewReadersBatchRows+1)
	for i := range rows {
		rows[i] = []any{"acme-prod", "ext", fmt.Sprintf("v_%d", i), "SELECT order_id FROM `acme-prod.marts.orders`"}
	}
	exec := &fakeExec{
		pages: map[string][]*warehouse.Page{
			"acme-prod": {{Complete: true, Rows: rows}},
		},
	}
	cache := NewViewReadersCache()
	src := NewSource(stubSearcher{}, tables, nil, nil).
		WithViewDefinitions(exec, ViewReadersConfig{}, cache)
	_, err := src.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code")
	if err != nil {
		t.Fatal(err)
	}
	if cov := src.ViewsCoverage(); cov == nil || cov.Status != "partial" {
		t.Fatalf("truncated fresh ViewsCoverage = %+v, want status=partial", cov)
	}
	if w := src.Warnings(); len(w) != 1 || !strings.Contains(w[0], "hit the 2000-view cap") {
		t.Errorf("expected truncation warning, got %v", w)
	}

	// Cache hit on fresh Source must also report status="partial".
	srcCached := NewSource(stubSearcher{}, tables, nil, nil).
		WithViewDefinitions(&fakeExec{}, ViewReadersConfig{}, cache)
	_, _ = srcCached.ColumnLinks(context.Background(), "acme-prod.marts.orders", "promo_code")
	if cov := srcCached.ViewsCoverage(); cov == nil || cov.Status != "partial" {
		t.Fatalf("truncated cached ViewsCoverage = %+v, want status=partial", cov)
	}
}
