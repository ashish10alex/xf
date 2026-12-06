package dbt

import (
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/project"
)

func TestDeferred(t *testing.T) {
	tg := func(db, schema, name string) project.Target {
		return project.Target{Database: db, Schema: schema, Name: name}
	}
	model := func(t project.Target, name string, kind project.ActionKind, query string, deps ...project.Target) *project.Action {
		return &project.Action{ID: t.ID(), Target: t, Kind: kind, RunName: "shop." + name, Query: query, DependencyTargets: deps}
	}
	devCust, devPay, devEph := tg("dev", "dbt_me", "customers"), tg("dev", "dbt_me", "payments"), tg("dev", "dbt_me", "eph")
	devNew, devOrders := tg("dev", "dbt_me", "brand_new"), tg("dev", "dbt_me", "orders")
	dev := project.NewGraph([]*project.Action{
		model(devCust, "customers", project.KindTable, "select 1"),
		model(devPay, "payments", project.KindTable, "select 1"),
		model(devEph, "eph", project.KindEphemeral, "", devPay),
		model(devNew, "brand_new", project.KindTable, "select 1"),
		model(devOrders, "orders", project.KindTable,
			"select * from `prod`.`shop`.`customers` join `dev`.`dbt_me`.`payments` join `dev`.`dbt_me`.`brand_new`",
			devCust, devEph, devNew),
	})
	prod := project.NewGraph([]*project.Action{
		model(tg("prod", "shop", "customers"), "customers", project.KindTable, ""),
		model(tg("prod", "shop", "payments"), "payments", project.KindTable, ""),
		model(tg("prod", "shop", "orders"), "orders", project.KindTable, ""),
	})
	got := Deferred(dev, prod, []project.ActionID{devOrders.ID()})
	if len(got) != 2 {
		t.Fatalf("got %+v: a model prod hasn't is left out", got)
	}
	if got[0].Dev != devCust || got[0].Prod == nil || *got[0].Prod != tg("prod", "shop", "customers") {
		t.Errorf("customers is read from prod: %+v", got[0])
	}
	if got[1].Dev != devPay || got[1].Prod != nil {
		t.Errorf("payments, through the ephemeral model, is read from dev: %+v", got[1])
	}
	if !slices.Equal(DeferArgs("/s"), []string{"--defer", "--defer-state", "/s"}) || DeferArgs("") != nil {
		t.Error("DeferArgs")
	}
	b := New("dbt", "dev", nil, false)
	if args := b.RunArgs(project.RunOptions{Names: []string{"shop.orders"}, DeferState: "/s"}); !slices.Contains(args, "--defer-state") {
		t.Errorf("a deferred run: %v", args)
	}
}

func TestDeferredDatabricksAndSnowflake(t *testing.T) {
	tg := func(db, schema, name string) project.Target {
		return project.Target{Database: db, Schema: schema, Name: name}
	}
	model := func(t project.Target, name string, query string, deps ...project.Target) *project.Action {
		return &project.Action{ID: t.ID(), Target: t, Kind: project.KindTable, RunName: "shop." + name, Query: query, DependencyTargets: deps}
	}

	// Databricks: unquoted, backticked, mixed-quoted, case-insensitive, plus boundary safety
	// (prod.shop.customers_v2 must NOT match prod.shop.customers, and comments/strings ignored).
	devCust := tg("dev_cat", "dbt_me", "customers")
	devPay := tg("dev_cat", "dbt_me", "payments")
	devSkip := tg("dev_cat", "dbt_me", "ignored")
	devOrders := tg("dev_cat", "dbt_me", "orders")
	dev := project.NewGraph([]*project.Action{
		model(devCust, "customers", "select 1"),
		model(devPay, "payments", "select 1"),
		model(devSkip, "ignored", "select 1"),
		model(devOrders, "orders", `
			-- prod_cat.shop.ignored
			select 'prod_cat.shop.ignored' as note
			from PROD_CAT.shop.customers c
			join dev_cat.`+"`dbt_me`"+`.payments p on c.id = p.id
			join prod_cat.shop.ignored_v2 v on c.id = v.id
		`, devCust, devPay, devSkip),
	})
	dev.Warehouse = project.Databricks
	prod := project.NewGraph([]*project.Action{
		model(tg("prod_cat", "shop", "customers"), "customers", ""),
		model(tg("prod_cat", "shop", "payments"), "payments", ""),
		model(tg("prod_cat", "shop", "ignored"), "ignored", ""),
	})
	got := Deferred(dev, prod, []project.ActionID{devOrders.ID()})
	if len(got) != 2 {
		t.Fatalf("Databricks Deferred = %+v, want 2 entries (customers from prod, payments from dev; ignored excluded)", got)
	}
	if got[0].Dev != devCust || got[0].Prod == nil || *got[0].Prod != tg("prod_cat", "shop", "customers") {
		t.Errorf("customers = %+v, want prod", got[0])
	}
	if got[1].Dev != devPay || got[1].Prod != nil {
		t.Errorf("payments = %+v, want dev", got[1])
	}

	// Snowflake: double-quoted and unquoted case-insensitive identifiers.
	sfDev := project.NewGraph([]*project.Action{
		model(devCust, "customers", "select 1"),
		model(devOrders, "orders", `select * from "PROD_CAT"."SHOP"."CUSTOMERS"`, devCust),
	})
	sfDev.Warehouse = project.Snowflake
	sfGot := Deferred(sfDev, prod, []project.ActionID{devOrders.ID()})
	if len(sfGot) != 1 || sfGot[0].Prod == nil || *sfGot[0].Prod != tg("prod_cat", "shop", "customers") {
		t.Errorf("Snowflake Deferred = %+v, want customers from prod", sfGot)
	}
}
