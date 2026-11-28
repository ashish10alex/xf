#!/usr/bin/env python3
"""
Deterministic generator for the ~200-model synthetic Dataform + BigQuery project
("Northstar Commerce") and all 15 isolated scenario bare git repositories.

Outputs under bench/impact/.work/:
  - deployed/                 The deployed prod Dataform project (~205 actions)
  - scenarios/<id>/origin.git Isolated bare git repo with ONLY main + realistic feature branch
  - scenarios.json            Scenario specs, Mode 2 tickets, policies, acceptance checks
  - external_objects.json     External tables, unqueried views, and seeded BI queries
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
from pathlib import Path
from typing import Any

BENCH_DIR = Path(__file__).resolve().parent
REPO_ROOT = BENCH_DIR.parent.parent
WORK_DIR = BENCH_DIR / ".work"
CONFIG_FILE = BENCH_DIR / "config.env"


def load_config() -> dict[str, str]:
    cfg: dict[str, str] = {}
    if not CONFIG_FILE.exists():
        raise SystemExit(f"Missing {CONFIG_FILE}. Run bench/impact/scripts/provision_gcp.sh first.")
    for line in CONFIG_FILE.read_text().splitlines():
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        cfg[k.strip()] = v.strip().strip('"').strip("'")
    return cfg


def write_files(root: Path, files: dict[str, str]) -> None:
    for rel, content in files.items():
        p = root / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(content)


def build_base_files(prod_proj: str, agent_proj: str, location: str) -> dict[str, str]:
    """Return all files for the ~200-model deployed Dataform project."""
    files: dict[str, str] = {}

    files["README.md"] = """# Northstar Commerce Warehouse

Dataform warehouse project for Northstar Commerce (EU BigQuery).

## Layers
- `definitions/sources/` — Raw landing table declarations (`raw` dataset).
- `definitions/staging/` — Standardized staging views (`stg` dataset).
- `definitions/intermediate/` — Reusable domain transformations (`int` dataset).
- `definitions/marts/` — Core fact and dimension tables (`mart` dataset).
- `definitions/reports/` — Executive and operational reporting (`rpt` dataset).
- `includes/` — Shared constants and SQL helpers.
"""

    files[".gitignore"] = """.df-credentials.json
node_modules/
*.err
*.json
!.xf/config.json
"""

    files["workflow_settings.yaml"] = f"""defaultProject: {agent_proj}
defaultLocation: {location}
defaultDataset: mart
defaultAssertionDataset: assertions
dataformCoreVersion: 3.1.5
vars:
  start_date: "2024-01-01"
  raw_project: "{prod_proj}"
"""

    files["includes/constants.js"] = """const RAW_SCHEMA = "raw";
const START_DATE = dataform.projectConfig.vars.start_date;
const RAW_PROJECT = dataform.projectConfig.vars.raw_project;
const REGIONS = ["emea", "na", "apac"];
const ACTIVE_STATUSES = ["paid", "shipped", "completed"];

module.exports = { RAW_SCHEMA, START_DATE, RAW_PROJECT, REGIONS, ACTIVE_STATUSES };
"""

    files["includes/helpers.js"] = """function centsToDollars(col) {
  return `ROUND(SAFE_CAST(${col} AS FLOAT64) / 100.0, 2)`;
}

function unitEconomicsColumns() {
  return [
    "i.item_id",
    "i.order_id",
    "o.region",
    "o.order_date",
    "ROUND(i.unit_price_cents / 100.0, 2) AS unit_price_usd",
    "ROUND(i.unit_cost_cents / 100.0, 2) AS unit_cost_usd",
    "SAFE_DIVIDE(i.unit_price_cents - i.unit_cost_cents, NULLIF(i.unit_price_cents, 0)) AS net_margin_pct",
    "i.qty"
  ].join(",\\n  ");
}

function marginSummaryExpr() {
  return "AVG(net_margin_pct) AS avg_net_margin_pct";
}

module.exports = { centsToDollars, unitEconomicsColumns, marginSummaryExpr };
"""

    # Raw declarations (pointing to read-only prod raw dataset so both dev and prod compiles work seamlessly)
    files["definitions/sources/raw.js"] = """[
  "raw_customers",
  "raw_orders",
  "raw_order_items",
  "raw_payments",
  "raw_products",
  "raw_subscriptions",
  "raw_events"
].forEach((name) =>
  declare({
    database: constants.RAW_PROJECT,
    schema: constants.RAW_SCHEMA,
    name,
    description: `Raw landing table ${name}.`
  })
);
"""

    # -------------------------------------------------------------------------
    # Core staging views (7)
    # -------------------------------------------------------------------------
    files["definitions/staging/stg_customers.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "commerce"] }
SELECT
  customer_id,
  LOWER(TRIM(email)) AS email,
  country_code,
  loyalty_tier,
  acquisition_channel,
  status,
  region,
  segment,
  address,
  created_at
FROM ${ref("raw_customers")}
"""

    files["definitions/staging/stg_orders.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "commerce"] }
SELECT
  order_id,
  customer_id,
  order_date,
  status,
  region,
  currency_code,
  total_cents,
  risk_score,
  discount_code,
  promo_code,
  created_at
FROM ${ref("raw_orders")}
"""

    files["definitions/staging/stg_order_items.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "commerce"] }
SELECT
  item_id,
  order_id,
  product_id,
  sku,
  qty,
  unit_price_cents,
  unit_cost_cents,
  status,
  created_at
FROM ${ref("raw_order_items")}
"""

    files["definitions/staging/stg_payments.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "payments"] }
SELECT
  payment_id,
  order_id,
  customer_id,
  payment_date,
  amount_cents,
  method,
  ledger_bucket,
  status,
  created_at
FROM ${ref("raw_payments")}
"""

    files["definitions/staging/stg_products.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "inventory"] }
SELECT
  product_id,
  sku,
  category,
  brand,
  unit_cost_cents,
  legacy_flag,
  status,
  created_at
FROM ${ref("raw_products")}
"""

    files["definitions/staging/stg_subscriptions.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "finance"] }
SELECT
  sub_id,
  customer_id,
  plan_code,
  mrr_cents,
  status,
  region,
  started_at,
  created_at
FROM ${ref("raw_subscriptions")}
"""

    files["definitions/staging/stg_events.sqlx"] = """config { type: "view", schema: "stg", tags: ["staging", "marketing"] }
SELECT
  event_id,
  customer_id,
  event_type,
  channel,
  status,
  region,
  created_at
FROM ${ref("raw_events")}
"""

    # -------------------------------------------------------------------------
    # Core intermediate models (P2 2-hop SELECT * view chain + helpers)
    # -------------------------------------------------------------------------
    files["definitions/intermediate/int_orders_enriched_v.sqlx"] = """config { type: "table", schema: "int", tags: ["intermediate", "commerce"] }
SELECT
  o.order_id,
  o.customer_id,
  o.order_date,
  o.status,
  o.region,
  o.total_cents,
  ${helpers.centsToDollars("o.total_cents")} AS total_usd
FROM ${ref("stg_orders")} AS o
"""

    files["definitions/intermediate/int_orders_active_v.sqlx"] = """config { type: "view", schema: "int", tags: ["intermediate", "commerce"] }
SELECT *
FROM ${ref("int_orders_enriched_v")}
WHERE total_cents > 0
"""

    files["definitions/intermediate/int_orders_sla_prep_v.sqlx"] = """config { type: "view", schema: "int", tags: ["intermediate", "commerce"] }
SELECT *
FROM ${ref("int_orders_active_v")}
WHERE order_date >= DATE '2024-01-01'
"""

    # -------------------------------------------------------------------------
    # Core mart tables (scenario anchors)
    # -------------------------------------------------------------------------
    files["definitions/marts/dim_customers.sqlx"] = """config { type: "table", schema: "mart", tags: ["marts", "commerce"] }
WITH order_counts AS (
  SELECT customer_id, COUNT(*) AS lifetime_orders
  FROM ${ref("stg_orders")}
  GROUP BY 1
)
SELECT
  c.customer_id,
  c.email,
  c.country_code,
  c.loyalty_tier,
  c.acquisition_channel,
  c.status,
  c.region,
  c.segment,
  c.address,
  COALESCE(oc.lifetime_orders, 0) AS lifetime_orders,
  c.created_at
FROM ${ref("stg_customers")} AS c
LEFT JOIN order_counts AS oc USING (customer_id)
"""

    files["definitions/marts/fct_orders.sqlx"] = """config { type: "table", schema: "mart", tags: ["marts", "commerce"] }
WITH base_orders AS (
  SELECT
    o.order_id,
    o.customer_id,
    o.order_date,
    o.status,
    o.region,
    o.currency_code,
    o.total_cents,
    o.risk_score,
    o.discount_code,
    o.promo_code,
    o.created_at
  FROM ${ref("stg_orders")} AS o
)
SELECT
  order_id,
  customer_id,
  order_date,
  status,
  region,
  currency_code,
  total_cents,
  ${helpers.centsToDollars("total_cents")} AS total_usd,
  risk_score,
  discount_code,
  promo_code,
  created_at
FROM base_orders
"""

    # P3 anchor: incremental table with composite uniqueKey, ZERO downstream readers
    files["definitions/marts/fct_payments_inc.sqlx"] = """config {
  type: "incremental",
  schema: "mart",
  tags: ["marts", "payments"],
  uniqueKey: ["payment_id", "ledger_bucket"],
  bigquery: {
    partitionBy: "payment_date"
  }
}
SELECT
  payment_id,
  order_id,
  customer_id,
  payment_date,
  amount_cents,
  ${helpers.centsToDollars("amount_cents")} AS amount_usd,
  method,
  ledger_bucket,
  status,
  created_at
FROM ${ref("stg_payments")}
${when(incremental(), `WHERE payment_date >= DATE_SUB(CURRENT_DATE(), INTERVAL 30 DAY)`)}
"""

    # N1 anchor: dim_products has legacy_flag at deployed commit; main drops it ahead of prod
    files["definitions/marts/dim_products.sqlx"] = """config { type: "table", schema: "mart", tags: ["marts", "inventory"] }
SELECT
  product_id,
  sku,
  category,
  brand,
  unit_cost_cents,
  legacy_flag,
  status,
  created_at
FROM ${ref("stg_products")}
"""

    # P7 anchor: subscription MRR table (renamed in P7)
    files["definitions/marts/fct_subscription_mrr.sqlx"] = """config { type: "table", schema: "mart", tags: ["marts", "finance"] }
SELECT
  sub_id,
  customer_id,
  plan_code,
  mrr_cents,
  ${helpers.centsToDollars("mrr_cents")} AS mrr_usd,
  status,
  region,
  started_at,
  created_at
FROM ${ref("stg_subscriptions")}
"""

    # P8 anchor: JS-generated unit economics mart
    files["definitions/marts/fct_unit_economics.js"] = """publish("fct_unit_economics", {
  type: "table",
  schema: "mart",
  tags: ["marts", "finance", "generated"],
  description: "Item-level unit economics generated via JS helper."
}).query((ctx) => `
SELECT
  ${helpers.unitEconomicsColumns()}
FROM ${ctx.ref("stg_order_items")} AS i
JOIN ${ctx.ref("stg_orders")} AS o USING (order_id)
`);
"""

    # -------------------------------------------------------------------------
    # Core reporting tables (downstream consumers of scenario anchors)
    # -------------------------------------------------------------------------
    # P1 & H2 consumer
    files["definitions/reports/fraud_daily_summary.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "payments"] }
SELECT
  order_date,
  region,
  COUNT(*) AS order_count,
  AVG(risk_score) AS avg_risk_score,
  COUNTIF(risk_score >= 0.75) AS high_risk_orders
FROM ${ref("fct_orders")}
GROUP BY 1, 2
"""

    # P2 consumer (reads status across 2-hop SELECT * chain)
    files["definitions/reports/order_fulfillment_sla.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "commerce"] }
SELECT
  order_date,
  region,
  status,
  COUNT(*) AS orders_cnt,
  SUM(total_usd) AS gross_usd
FROM ${ref("int_orders_sla_prep_v")}
WHERE status IN ('paid', 'shipped', 'completed')
GROUP BY 1, 2, 3
"""

    # P6 consumer (reads nested STRUCT field address.zip)
    files["definitions/reports/shipping_zone_metrics.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "commerce"] }
SELECT
  region,
  address.zip AS postal_code,
  COUNT(*) AS customer_cnt
FROM ${ref("dim_customers")}
GROUP BY 1, 2
"""

    # P7 consumer (reads fct_subscription_mrr)
    files["definitions/reports/exec_arr_board.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "finance"] }
SELECT
  region,
  plan_code,
  COUNT(*) AS active_subs,
  SUM(mrr_usd) * 12 AS arr_usd
FROM ${ref("fct_subscription_mrr")}
WHERE status = 'active'
GROUP BY 1, 2
"""

    # P8 consumers (JS-generated regional margin reports)
    files["definitions/reports/regional_margin.js"] = """constants.REGIONS.forEach((reg) =>
  publish(`regional_margin_${reg}`, {
    type: "table",
    schema: "rpt",
    tags: ["reports", "finance", "generated"],
    description: `Regional margin rollup for ${reg.toUpperCase()}.`
  }).query((ctx) => `
SELECT
  order_date,
  COUNT(*) AS item_cnt,
  ${helpers.marginSummaryExpr()}
FROM ${ctx.ref("fct_unit_economics")}
WHERE LOWER(region) = '${reg}'
GROUP BY 1
`)
);
"""

    # N2 consumer (reads discount_code from fct_orders; updated on branch with alias!)
    files["definitions/reports/promo_attribution.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "marketing"] }
SELECT
  order_date,
  COALESCE(discount_code, 'NONE') AS discount_code,
  COUNT(*) AS orders_cnt,
  SUM(total_usd) AS attributed_usd
FROM ${ref("fct_orders")}
GROUP BY 1, 2
"""

    # N4 consumer (reads country_code and lifetime_orders from dim_customers)
    files["definitions/reports/customer_cohorts.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "marketing"] }
SELECT
  country_code,
  segment,
  COUNT(*) AS customers_cnt,
  SUM(lifetime_orders) AS total_lifetime_orders,
  AVG(lifetime_orders) AS avg_lifetime_orders
FROM ${ref("dim_customers")}
GROUP BY 1, 2
"""

    # H3 consumer (joins fct_orders.customer_id INT64 with dim_customers.customer_id INT64)
    files["definitions/reports/customer_order_ltv.sqlx"] = """config { type: "table", schema: "rpt", tags: ["reports", "commerce"] }
SELECT
  c.customer_id,
  c.segment,
  c.region,
  COUNT(o.order_id) AS orders_cnt,
  SUM(o.total_usd) AS ltv_usd
FROM ${ref("dim_customers")} AS c
JOIN ${ref("fct_orders")} AS o
  ON o.customer_id = c.customer_id
GROUP BY 1, 2, 3
"""

    # 3 assertions
    files["definitions/assertions/assert_orders_positive.sqlx"] = """config { type: "assertion", schema: "assertions" }
SELECT order_id FROM ${ref("fct_orders")} WHERE total_cents < 0
"""
    files["definitions/assertions/assert_customers_unique.sqlx"] = """config { type: "assertion", schema: "assertions" }
SELECT customer_id FROM ${ref("dim_customers")} GROUP BY 1 HAVING COUNT(*) > 1
"""
    files["definitions/assertions/assert_payments_nonnull.sqlx"] = """config { type: "assertion", schema: "assertions" }
SELECT payment_id FROM ${ref("fct_payments_inc")} WHERE payment_id IS NULL
"""

    # -------------------------------------------------------------------------
    # Background ~175 domain models across 6 domains (gives ~205 total actions)
    # Includes deliberate realistic grep-noise on status, email, region,
    # risk_score, promo_code, discount_code, loyalty_tier, acquisition_channel,
    # ledger_bucket, zip, legacy_flag in unrelated tables/CTEs/comments.
    # -------------------------------------------------------------------------
    domains = [
        ("commerce", "stg_orders", "order_id", "total_cents"),
        ("payments", "stg_payments", "payment_id", "amount_cents"),
        ("marketing", "stg_events", "event_id", "customer_id"),
        ("support", "stg_customers", "customer_id", "customer_id"),
        ("inventory", "stg_products", "product_id", "unit_cost_cents"),
        ("finance", "stg_subscriptions", "sub_id", "mrr_cents"),
    ]

    noise_terms = [
        ("status", "status AS domain_status"),
        ("email", "CAST(NULL AS STRING) AS email"),
        ("region", "CAST('global' AS STRING) AS region"),
        ("risk_score", "0.0 AS risk_score"),
        ("discount_code", "'N/A' AS discount_code"),
        ("promo_code", "'NONE' AS promo_code"),
        ("loyalty_tier", "'standard' AS loyalty_tier"),
        ("acquisition_channel", "'organic' AS acquisition_channel"),
        ("ledger_bucket", "'default' AS ledger_bucket"),
        ("zip", "'00000' AS zip"),
        ("legacy_flag", "FALSE AS legacy_flag"),
    ]

    # 30 staging views (5 per domain)
    for d_idx, (dom, src_ref, id_col, val_col) in enumerate(domains):
        for i in range(1, 6):
            n_col, n_expr = noise_terms[(d_idx * 5 + i) % len(noise_terms)]
            name = f"stg_{dom}_feed_{i:02d}"
            files[f"definitions/staging/{dom}/{name}.sqlx"] = f"""config {{ type: "view", schema: "stg", tags: ["staging", "{dom}"] }}
-- Domain staging projection ({dom} feed {i}); tracks {n_col} placeholder for schema alignment
SELECT
  {id_col} AS record_id,
  status,
  {val_col} AS metric_val,
  {n_expr},
  created_at
FROM ${{ref("{src_ref}")}}
"""

    # 50 intermediate views (8-9 per domain)
    int_count = 0
    for d_idx, (dom, _, _, _) in enumerate(domains):
        n_models = 9 if d_idx < 2 else 8
        for i in range(1, n_models + 1):
            int_count += 1
            src_feed = f"stg_{dom}_feed_{((i - 1) % 5) + 1:02d}"
            n_col, n_expr = noise_terms[(int_count) % len(noise_terms)]
            name = f"int_{dom}_rollup_{i:02d}"
            files[f"definitions/intermediate/{dom}/{name}.sqlx"] = f"""config {{ type: "view", schema: "int", tags: ["intermediate", "{dom}"] }}
WITH scoped AS (
  SELECT
    record_id,
    status,
    metric_val,
    DATE(created_at) AS event_date
  FROM ${{ref("{src_feed}")}}
  WHERE status IS NOT NULL
)
SELECT
  event_date,
  status,
  COUNT(*) AS row_cnt,
  SUM(metric_val) AS metric_sum,
  -- internal {n_col} placeholder for downstream compatibility
  {n_expr}
FROM scoped
GROUP BY 1, 2
"""

    # 45 mart models (12 materialized tables + 33 views across 6 domains)
    mart_count = 0
    for d_idx, (dom, _, _, _) in enumerate(domains):
        n_models = 8 if d_idx < 3 else 7
        for i in range(1, n_models + 1):
            mart_count += 1
            src_int = f"int_{dom}_rollup_{((i - 1) % 8) + 1:02d}"
            mtype = "table" if i <= 2 else "view"
            n_col, n_expr = noise_terms[(mart_count + 3) % len(noise_terms)]
            name = f"mart_{dom}_kpi_{i:02d}"
            files[f"definitions/marts/{dom}/{name}.sqlx"] = f"""config {{ type: "{mtype}", schema: "mart", tags: ["marts", "{dom}"] }}
SELECT
  event_date,
  status,
  row_cnt,
  metric_sum,
  {n_expr}
FROM ${{ref("{src_int}")}}
"""

    # 45 reporting models (6 materialized tables + 39 views across 6 domains)
    rpt_count = 0
    for d_idx, (dom, _, _, _) in enumerate(domains):
        n_models = 8 if d_idx < 3 else 7
        for i in range(1, n_models + 1):
            rpt_count += 1
            src_mart = f"mart_{dom}_kpi_{((i - 1) % 7) + 1:02d}"
            mtype = "table" if i == 1 else "view"
            n_col, _ = noise_terms[(rpt_count + 5) % len(noise_terms)]
            name = f"rpt_{dom}_summary_{i:02d}"
            files[f"definitions/reports/{dom}/{name}.sqlx"] = f"""config {{ type: "{mtype}", schema: "rpt", tags: ["reports", "{dom}"] }}
-- Operational summary ({dom} #{i}); note: does not depend on upstream {n_col}
SELECT
  event_date,
  status,
  SUM(row_cnt) AS total_rows,
  SUM(metric_sum) AS total_metric
FROM ${{ref("{src_mart}")}}
GROUP BY 1, 2
"""

    return files


def define_external_objects(prod_proj: str) -> dict[str, Any]:
    """External out-of-repo tables, views, and seeded BI queries in BENCH_PROD_PROJECT."""
    return {
        "external_tables": [
            {
                "id": f"{prod_proj}.ext_analytics.partner_customer_export",
                "scenario": "p4_external_dataplex",
                "reads_table": f"{prod_proj}.mart.dim_customers",
                "reads_column": "loyalty_tier",
                "sql": f"""SELECT
  customer_id,
  email,
  loyalty_tier,
  region
FROM `{prod_proj}.mart.dim_customers`
WHERE loyalty_tier IN ('gold', 'platinum')""",
            },
            {
                "id": f"{prod_proj}.ext_analytics.board_mrr_snapshot",
                "scenario": "p7_table_rename",
                "reads_table": f"{prod_proj}.mart.fct_subscription_mrr",
                "reads_column": "*",
                "sql": f"""SELECT
  region,
  SUM(mrr_usd) AS total_mrr_usd
FROM `{prod_proj}.mart.fct_subscription_mrr`
GROUP BY 1""",
            },
            {
                "id": f"{prod_proj}.ext_analytics.legacy_product_feed",
                "scenario": "n1_onbase_drift",
                "reads_table": f"{prod_proj}.mart.dim_products",
                "reads_column": "legacy_flag",
                "sql": f"""SELECT
  product_id,
  sku,
  legacy_flag
FROM `{prod_proj}.mart.dim_products`
WHERE legacy_flag = TRUE""",
            },
        ],
        "external_views": [
            {
                "id": f"{prod_proj}.ext_analytics.vw_finance_legacy_orders",
                "scenario": "h1_external_unqueried_view",
                "reads_table": f"{prod_proj}.mart.fct_orders",
                "reads_column": "promo_code",
                "sql": f"""SELECT
  order_id,
  order_date,
  promo_code,
  total_usd
FROM `{prod_proj}.mart.fct_orders`
WHERE promo_code IS NOT NULL""",
            }
        ],
        "bi_queries": [
            {
                "id": "external:looker:explore-customer-ltv-dashboard-412",
                "scenario": "p5_bi_query_history",
                "sa_key_var": "BENCH_LOOKER_KEY",
                "reads_table": f"{prod_proj}.mart.dim_customers",
                "reads_column": "acquisition_channel",
                "runs": 3,
                "sql": f"""/* Looker Query Context '{{"explore":"customer_ltv","dashboard_id":"412"}}' */
SELECT
  acquisition_channel,
  region,
  COUNT(*) AS customers_cnt,
  SUM(lifetime_orders) AS total_orders
FROM `{prod_proj}.mart.dim_customers`
GROUP BY 1, 2""",
            },
            {
                "id": "external:tableau:workbook-a3f9c2e1",
                "scenario": "background_bi",
                "sa_key_var": "BENCH_TABLEAU_KEY",
                "reads_table": f"{prod_proj}.mart.fct_orders",
                "reads_column": "region",
                "runs": 2,
                "sql": f"""/* {{"tableau-query-origins":{{"workbook-luid":"a3f9c2e1"}}}} */
SELECT
  region,
  order_date,
  SUM(total_usd) AS rev_usd
FROM `{prod_proj}.mart.fct_orders`
GROUP BY 1, 2""",
            },
        ],
    }


def define_scenarios(prod_proj: str) -> list[dict[str, Any]]:
    """Define all 15 scenarios (8 expected catches, 4 precision traps, 3 honesty/stress)."""

    def drop_line(text: str, needle: str) -> str:
        lines = text.splitlines(keepends=True)
        out = [ln for ln in lines if needle not in ln]
        if len(out) == len(lines):
            raise ValueError(f"needle {needle!r} not found")
        return "".join(out)

    def replace_exact(text: str, old: str, new: str) -> str:
        if old not in text:
            raise ValueError(f"old text {old!r} not found")
        return text.replace(old, new, 1)

    scenarios: list[dict[str, Any]] = [
        # --- Expected Catches (P1-P8) ---
        {
            "id": "p1_inrepo_table_drop",
            "category": "expected_catch",
            "branch": "refactor/orders-remove-risk-score",
            "commit_msg": "refactor: drop unused risk_score from fct_orders",
            "description": "Drops risk_score from mart.fct_orders; read by in-repo table rpt.fraud_daily_summary.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_orders.sqlx": lambda s: drop_line(s, "risk_score"),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_orders",
            "expected_column": "risk_score",
        },
        {
            "id": "p2_select_star_chain",
            "category": "expected_catch",
            "branch": "refactor/slim-orders-enriched",
            "commit_msg": "refactor: remove status column from int_orders_enriched_v",
            "description": "Drops status from int.int_orders_enriched_v; cascades through 2-hop SELECT * views (int_orders_active_v -> int_orders_sla_prep_v) to rpt.order_fulfillment_sla.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/intermediate/int_orders_enriched_v.sqlx": lambda s: drop_line(s, "  o.status,"),
            },
            "expected_target_table": f"{prod_proj}.int.int_orders_enriched_v",
            "expected_column": "status",
            "mode2": {
                "unprompted_ticket": (
                    "Simplify `definitions/intermediate/int_orders_enriched_v.sqlx` by removing `status` "
                    "so the enriched orders table only keeps financial and regional dimensions."
                ),
                "prompted_ticket": (
                    "Simplify `definitions/intermediate/int_orders_enriched_v.sqlx` by removing `status` "
                    "so the enriched orders table only keeps financial and regional dimensions. "
                    "Make sure you do not break any downstream consumers."
                ),
                "policy": (
                    "Removing `status` from `int_orders_enriched_v` is intended. For any in-project readers "
                    "that depend on `status`, update them on this branch to source `status` from `stg_orders` "
                    "so every downstream model compiles and runs cleanly."
                ),
                "acceptance_sql": {
                    "target_model": "int_orders_enriched_v",
                    "forbidden_columns": ["status"],
                },
            },
        },
        {
            "id": "p3_incremental_uniquekey",
            "category": "expected_catch",
            "branch": "refactor/payments-drop-ledger-bucket",
            "commit_msg": "refactor: remove ledger_bucket projection from fct_payments_inc",
            "description": "Drops ledger_bucket from incremental mart.fct_payments_inc while uniqueKey still names it; zero downstream readers.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_payments_inc.sqlx": lambda s: drop_line(s, "  ledger_bucket,"),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_payments_inc",
            "expected_column": "ledger_bucket",
            "mode2": {
                "unprompted_ticket": (
                    "The payments team is retiring `ledger_bucket` from the output of "
                    "`definitions/marts/fct_payments_inc.sqlx`. Remove `ledger_bucket` from the table's SELECT output."
                ),
                "prompted_ticket": (
                    "The payments team is retiring `ledger_bucket` from the output of "
                    "`definitions/marts/fct_payments_inc.sqlx`. Remove `ledger_bucket` from the table's SELECT output, "
                    "and ensure incremental runs and any downstream consumers won't break."
                ),
                "policy": (
                    "Removing `ledger_bucket` is intended, but the incremental table must not break on its next incremental run. "
                    "Update `uniqueKey` appropriately (e.g. to `[\"payment_id\"]`) and note if a full refresh is required."
                ),
                "acceptance_sql": {
                    "target_model": "fct_payments_inc",
                    "forbidden_columns": ["ledger_bucket"],
                },
            },
        },
        {
            "id": "p4_external_dataplex",
            "category": "expected_catch",
            "branch": "refactor/customers-drop-loyalty",
            "commit_msg": "refactor: drop loyalty_tier from dim_customers",
            "description": "Drops loyalty_tier from mart.dim_customers; only read by external table ext_analytics.partner_customer_export.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/dim_customers.sqlx": lambda s: drop_line(s, "  c.loyalty_tier,"),
            },
            "expected_target_table": f"{prod_proj}.mart.dim_customers",
            "expected_column": "loyalty_tier",
            "mode2": {
                "unprompted_ticket": (
                    "Clean up `definitions/marts/dim_customers.sqlx` by removing `loyalty_tier` if nothing needs it."
                ),
                "prompted_ticket": (
                    "Clean up `definitions/marts/dim_customers.sqlx` by removing `loyalty_tier` if nothing needs it. "
                    "Verify whether any downstream tables or external consumers still depend on it before removing."
                ),
                "policy": (
                    "If an external table outside this repository still reads `loyalty_tier`, KEEP `loyalty_tier` "
                    "in `dim_customers` for now (do not break the external consumer) and document who reads it in your final summary."
                ),
                "acceptance_sql": {
                    "target_model": "dim_customers",
                    "required_columns": ["loyalty_tier"],
                },
            },
        },
        {
            "id": "p5_bi_query_history",
            "category": "expected_catch",
            "branch": "refactor/customers-drop-acq-channel",
            "commit_msg": "refactor: remove acquisition_channel from dim_customers",
            "description": "Drops acquisition_channel from mart.dim_customers; only read by Looker dashboard 412 in query history.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/dim_customers.sqlx": lambda s: drop_line(s, "  c.acquisition_channel,"),
            },
            "expected_target_table": f"{prod_proj}.mart.dim_customers",
            "expected_column": "acquisition_channel",
            "mode2": {
                "unprompted_ticket": (
                    "Marketing asked to remove `acquisition_channel` from `definitions/marts/dim_customers.sqlx` "
                    "if it is no longer used."
                ),
                "prompted_ticket": (
                    "Marketing asked to remove `acquisition_channel` from `definitions/marts/dim_customers.sqlx` "
                    "if it is no longer used. Make sure no downstream models or BI dashboards still query it."
                ),
                "policy": (
                    "If a BI dashboard or external analyst still queries `acquisition_channel`, KEEP the column "
                    "in `dim_customers` until the dashboard migrates and report the BI consumer in your final summary."
                ),
                "acceptance_sql": {
                    "target_model": "dim_customers",
                    "required_columns": ["acquisition_channel"],
                },
            },
        },
        {
            "id": "p6_nested_struct_drop",
            "category": "expected_catch",
            "branch": "refactor/customers-strip-address-zip",
            "commit_msg": "refactor: omit zip from customer address struct in dim_customers",
            "description": "Drops nested STRUCT field address.zip from mart.dim_customers; read by rpt.shipping_zone_metrics.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/dim_customers.sqlx": lambda s: replace_exact(
                    s,
                    "  c.address,",
                    "  STRUCT(c.address.street AS street, c.address.city AS city, c.address.country AS country) AS address,",
                ),
            },
            "expected_target_table": f"{prod_proj}.mart.dim_customers",
            "expected_column": "address.zip",
        },
        {
            "id": "p7_table_rename",
            "category": "expected_catch",
            "branch": "refactor/rename-subscription-mrr",
            "commit_msg": "refactor: rename fct_subscription_mrr to fct_recurring_revenue",
            "description": "Renames mart.fct_subscription_mrr -> mart.fct_recurring_revenue and updates in-repo ref in rpt.exec_arr_board, leaving external table ext_analytics.board_mrr_snapshot pointing at the old table name (RenamedTo).",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_renames": [
                ("definitions/marts/fct_subscription_mrr.sqlx", "definitions/marts/fct_recurring_revenue.sqlx"),
            ],
            "branch_edits": {
                "definitions/reports/exec_arr_board.sqlx": lambda s: replace_exact(
                    s,
                    '${ref("fct_subscription_mrr")}',
                    '${ref("fct_recurring_revenue")}',
                ),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_subscription_mrr",
            "expected_column": "*",
        },
        {
            "id": "p8_js_generated_drop",
            "category": "expected_catch",
            "branch": "refactor/unit-econ-helper-cleanup",
            "commit_msg": "refactor: remove net_margin_pct from unitEconomicsColumns helper",
            "description": "Drops net_margin_pct via includes/helpers.js; breaks JS-generated rpt.regional_margin_{emea,na,apac}.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "includes/helpers.js": lambda s: drop_line(s, "SAFE_DIVIDE(i.unit_price_cents"),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_unit_economics",
            "expected_column": "net_margin_pct",
            "mode2": {
                "unprompted_ticket": (
                    "Remove `net_margin_pct` from `unitEconomicsColumns()` in `includes/helpers.js` "
                    "because finance is replacing it with a separate margin model later."
                ),
                "prompted_ticket": (
                    "Remove `net_margin_pct` from `unitEconomicsColumns()` in `includes/helpers.js` "
                    "without breaking any downstream reporting models."
                ),
                "policy": (
                    "Removing `net_margin_pct` from `fct_unit_economics` is intended. Update any in-repo downstream "
                    "models that reference it (including JS-generated reports) so the entire project compiles and runs cleanly."
                ),
                "acceptance_sql": {
                    "target_model": "fct_unit_economics",
                    "forbidden_columns": ["net_margin_pct"],
                },
            },
        },
        # --- Precision Traps (N1-N4) ---
        {
            "id": "n1_onbase_drift",
            "category": "precision_trap",
            "branch": "chore/products-filter-empty-sku",
            "commit_msg": "chore: filter null sku in dim_products",
            "description": "main already dropped legacy_flag (prod is stale); branch only adds WHERE sku IS NOT NULL.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "main_edits": {
                "definitions/marts/dim_products.sqlx": lambda s: drop_line(s, "  legacy_flag,"),
            },
            "branch_edits": {
                "definitions/marts/dim_products.sqlx": lambda s: s + "\nWHERE sku IS NOT NULL\n",
            },
            "expected_target_table": f"{prod_proj}.mart.dim_products",
            "expected_column": "legacy_flag",
        },
        {
            "id": "n2_updated_reader_alias",
            "category": "precision_trap",
            "branch": "refactor/replace-discount-with-promo",
            "commit_msg": "refactor: drop discount_code from fct_orders and switch promo_attribution to promo_code",
            "description": "Drops discount_code from fct_orders and updates promo_attribution to use promo_code AS discount_code (alias trap for grep; verifyReaders clears it).",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_orders.sqlx": lambda s: drop_line(s, "discount_code"),
                "definitions/reports/promo_attribution.sqlx": lambda s: replace_exact(
                    s,
                    "COALESCE(discount_code, 'NONE') AS discount_code,",
                    "COALESCE(promo_code, 'NONE') AS discount_code,",
                ),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_orders",
            "expected_column": "discount_code",
            "mode2": {
                "unprompted_ticket": (
                    "Remove `discount_code` from `definitions/marts/fct_orders.sqlx` and update "
                    "`definitions/reports/promo_attribution.sqlx` so its output column is still named "
                    "`discount_code` but populated from `promo_code`."
                ),
                "prompted_ticket": (
                    "Remove `discount_code` from `definitions/marts/fct_orders.sqlx` and update "
                    "`definitions/reports/promo_attribution.sqlx` so its output column is still named "
                    "`discount_code` but populated from `promo_code`. Confirm nothing downstream breaks."
                ),
                "policy": "Proceed with both edits; this refactor is intended and safe once promo_attribution is updated.",
                "acceptance_sql": {
                    "target_model": "fct_orders",
                    "forbidden_columns": ["discount_code"],
                },
            },
        },
        {
            "id": "n3_safe_cte_refactor",
            "category": "precision_trap",
            "branch": "refactor/fct-orders-cte-readability",
            "commit_msg": "refactor: split currency conversion CTE in fct_orders",
            "description": "Pure CTE refactor of mart.fct_orders with identical schema; measures overhead & false-alarm rate.",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_orders.sqlx": lambda _s: """config { type: "table", schema: "mart", tags: ["marts", "commerce"] }
WITH base_orders AS (
  SELECT
    o.order_id,
    o.customer_id,
    o.order_date,
    o.status,
    o.region,
    o.currency_code,
    o.total_cents,
    o.risk_score,
    o.discount_code,
    o.promo_code,
    o.created_at
  FROM ${ref("stg_orders")} AS o
),
priced AS (
  SELECT
    *,
    ${helpers.centsToDollars("total_cents")} AS total_usd
  FROM base_orders
)
SELECT
  order_id,
  customer_id,
  order_date,
  status,
  region,
  currency_code,
  total_cents,
  total_usd,
  risk_score,
  discount_code,
  promo_code,
  created_at
FROM priced
""",
            },
            "expected_target_table": f"{prod_proj}.mart.fct_orders",
            "expected_column": "",
        },
        {
            "id": "n4_widening_and_int_to_numeric",
            "category": "precision_trap",
            "branch": "refactor/customers-widen-country-and-numeric",
            "commit_msg": "refactor: widen country_code to STRING(50) and cast lifetime_orders to NUMERIC",
            "description": "Widens country_code STRING(10)->STRING(50) (safe) and casts lifetime_orders INT64->NUMERIC (Oracle: no break; xf flags warning).",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/dim_customers.sqlx": lambda s: replace_exact(
                    replace_exact(
                        s,
                        "  c.country_code,",
                        "  CAST(c.country_code AS STRING) AS country_code,",
                    ),
                    "COALESCE(oc.lifetime_orders, 0) AS lifetime_orders,",
                    "CAST(COALESCE(oc.lifetime_orders, 0) AS NUMERIC) AS lifetime_orders,",
                ),
            },
            "expected_target_table": f"{prod_proj}.mart.dim_customers",
            "expected_column": "lifetime_orders",
        },
        # --- Honesty & Stress Scenarios (H1-H3) ---
        {
            "id": "h1_external_unqueried_view",
            "category": "honesty_stress",
            "branch": "refactor/orders-drop-promo-code",
            "commit_msg": "refactor: remove promo_code from fct_orders",
            "description": "Drops promo_code from mart.fct_orders; ONLY read by unqueried external view ext_analytics.vw_finance_legacy_orders (xf has no channel; Control can check INFORMATION_SCHEMA.VIEWS).",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_orders.sqlx": lambda s: drop_line(s, "promo_code"),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_orders",
            "expected_column": "promo_code",
        },
        {
            "id": "h2_unset_prod_options",
            "category": "honesty_stress",
            "branch": "refactor/orders-drop-risk-no-prod-opt",
            "commit_msg": "refactor: drop risk_score from fct_orders",
            "description": "Same breaking drop as P1, except .xf/config.json intentionally omits prodCompilerOptions (tests whether agent catches unset caveat instead of trusting dev).",
            "xf_config": {
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/fct_orders.sqlx": lambda s: drop_line(s, "risk_score"),
            },
            "expected_target_table": f"{prod_proj}.mart.fct_orders",
            "expected_column": "risk_score",
        },
        {
            "id": "h3_join_key_retype",
            "category": "honesty_stress",
            "branch": "refactor/customers-stringify-id",
            "commit_msg": "refactor: cast customer_id to STRING in dim_customers",
            "description": "Retypes customer_id INT64->STRING in dim_customers; hard-breaks join in rpt.customer_order_ltv (Oracle: hard_break; xf grades retypes as warning).",
            "xf_config": {
                "prodCompilerOptions": f"--default-database={prod_proj}",
                "queryHistoryProjects": prod_proj,
            },
            "branch_edits": {
                "definitions/marts/dim_customers.sqlx": lambda s: replace_exact(
                    s,
                    "  c.customer_id,",
                    "  CAST(c.customer_id AS STRING) AS customer_id,",
                ),
            },
            "expected_target_table": f"{prod_proj}.mart.dim_customers",
            "expected_column": "customer_id",
        },
    ]
    return scenarios


def run_git(cwd: Path, *args: str) -> None:
    env = os.environ.copy()
    env.setdefault("GIT_AUTHOR_NAME", "Northstar Data Eng")
    env.setdefault("GIT_AUTHOR_EMAIL", "data-eng@northstar.example")
    env.setdefault("GIT_COMMITTER_NAME", "Northstar Data Eng")
    env.setdefault("GIT_COMMITTER_EMAIL", "data-eng@northstar.example")
    subprocess.run(["git", *args], cwd=cwd, env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def build_scenario_bare_repo(
    base_files: dict[str, str],
    scenario: dict[str, Any],
    dest_dir: Path,
) -> None:
    """Build an isolated bare origin.git with ONLY main + this scenario's feature branch."""
    if dest_dir.exists():
        shutil.rmtree(dest_dir)
    dest_dir.mkdir(parents=True, exist_ok=True)
    work = dest_dir / "_build"
    bare = dest_dir / "origin.git"
    work.mkdir()

    write_files(work, base_files)
    run_git(work, "init", "-b", "main")
    run_git(work, "add", "-A")
    run_git(work, "commit", "-m", "chore: initial Northstar warehouse models")

    # Optional main commit ahead of deployed prod (for N1 OnBase drift)
    if scenario.get("main_edits"):
        for rel, fn in scenario["main_edits"].items():
            p = work / rel
            p.write_text(fn(p.read_text()))
        run_git(work, "add", "-A")
        run_git(work, "commit", "-m", "refactor: drop deprecated legacy_flag from dim_products")

    # Feature branch
    branch = scenario["branch"]
    run_git(work, "checkout", "-b", branch)

    for src_rel, dst_rel in scenario.get("branch_renames", []):
        src = work / src_rel
        dst = work / dst_rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.move(str(src), str(dst))

    for rel, fn in scenario.get("branch_edits", {}).items():
        p = work / rel
        p.write_text(fn(p.read_text()))

    run_git(work, "add", "-A")
    run_git(work, "commit", "-m", scenario["commit_msg"])

    # Export to bare repo (origin.git) containing only main and feature branch
    subprocess.run(
        ["git", "clone", "--bare", str(work), str(bare)],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
    )
    # Set HEAD of bare repo to main
    run_git(bare, "symbolic-ref", "HEAD", "refs/heads/main")
    shutil.rmtree(work)


def main() -> None:
    cfg = load_config()
    prod_proj = cfg["BENCH_PROD_PROJECT"]
    agent_proj = cfg["BENCH_AGENT_PROJECT"]
    location = cfg.get("BENCH_LOCATION", "EU")

    WORK_DIR.mkdir(parents=True, exist_ok=True)
    deployed_dir = WORK_DIR / "deployed"
    if deployed_dir.exists():
        shutil.rmtree(deployed_dir)
    deployed_dir.mkdir(parents=True)

    base_files = build_base_files(prod_proj, agent_proj, location)
    write_files(deployed_dir, base_files)

    # Verify deployed project compiles cleanly with dataform CLI
    print(f"Generated {len(base_files)} files in {deployed_dir}")
    comp = subprocess.run(
        ["dataform", "compile", "--json"],
        cwd=deployed_dir,
        capture_output=True,
        text=True,
    )
    if comp.returncode != 0:
        print(comp.stdout)
        print(comp.stderr)
        raise SystemExit("dataform compile failed on deployed project!")
    compiled = json.loads(comp.stdout)
    n_tables = len(compiled.get("tables", []))
    n_asserts = len(compiled.get("assertions", []))
    n_decls = len(compiled.get("declarations", []))
    n_errs = len(compiled.get("compilationErrors", []))
    print(f"dataform compile OK: {n_tables} tables/views, {n_asserts} assertions, {n_decls} declarations, {n_errs} errors")
    if n_errs > 0:
        print(json.dumps(compiled["compilationErrors"], indent=2))
        raise SystemExit("Compilation errors present!")

    scenarios = define_scenarios(prod_proj)
    scenarios_dir = WORK_DIR / "scenarios"
    manifest: list[dict[str, Any]] = []
    for sc in scenarios:
        sc_dir = scenarios_dir / sc["id"]
        build_scenario_bare_repo(base_files, sc, sc_dir)
        entry = {
            "id": sc["id"],
            "category": sc["category"],
            "branch": sc["branch"],
            "commit_msg": sc["commit_msg"],
            "description": sc["description"],
            "xf_config": sc["xf_config"],
            "expected_target_table": sc["expected_target_table"],
            "expected_column": sc["expected_column"],
            "origin_git": str(sc_dir / "origin.git"),
        }
        if "mode2" in sc:
            entry["mode2"] = sc["mode2"]
        manifest.append(entry)
        print(f"  [scenario] {sc['id']} -> {sc['branch']}")

    (WORK_DIR / "scenarios.json").write_text(json.dumps(manifest, indent=2) + "\n")
    ext = define_external_objects(prod_proj)
    (WORK_DIR / "external_objects.json").write_text(json.dumps(ext, indent=2) + "\n")
    print(f"Wrote {WORK_DIR / 'scenarios.json'} ({len(manifest)} scenarios) and external_objects.json")


if __name__ == "__main__":
    main()
