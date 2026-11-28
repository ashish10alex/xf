#!/usr/bin/env bash
set -euo pipefail

# Seeds (or weekly-refreshes) BENCH_PROD_PROJECT with:
#   1. 7 small synthetic raw tables (exact schema including STRING(10) and STRUCT)
#   2. Full Dataform build of the ~200-model deployed project -> creates prod tables + Dataplex lineage
#   3. 3 external out-of-repo tables (Dataplex lineage) + 1 unqueried external view (H1)
#   4. Seeded BI SELECT queries run as looker-bi and tableau-bi SAs (INFORMATION_SCHEMA.JOBS)

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCH_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
WORK_DIR="$BENCH_DIR/.work"
CONFIG_FILE="$BENCH_DIR/config.env"

if [ ! -f "$CONFIG_FILE" ]; then
  echo "Missing $CONFIG_FILE. Run provision_gcp.sh first." >&2
  exit 1
fi
# shellcheck disable=SC1090
source "$CONFIG_FILE"

DEPLOYED_DIR="$WORK_DIR/deployed"
if [ ! -d "$DEPLOYED_DIR" ]; then
  echo "Missing $DEPLOYED_DIR. Run python3 bench/impact/gen_project.py first." >&2
  exit 1
fi

echo "=== Refreshing prod sandbox: $BENCH_PROD_PROJECT (location: $BENCH_LOCATION) ==="

# 1. Ensure datasets exist
for ds in raw stg int mart rpt assertions ext_analytics; do
  bq --project_id="$BENCH_PROD_PROJECT" --location="$BENCH_LOCATION" mk --dataset --force "${BENCH_PROD_PROJECT}:${ds}" >/dev/null 2>&1 || true
done

# 2. Create/replace 7 small synthetic raw tables (~40-60 rows each)
echo "=== Seeding raw tables ==="
bq --project_id="$BENCH_PROD_PROJECT" --location="$BENCH_LOCATION" query --use_legacy_sql=false --nouse_cache <<EOF
CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_customers\` (
  customer_id INT64,
  email STRING,
  country_code STRING(10),
  loyalty_tier STRING,
  acquisition_channel STRING,
  status STRING,
  region STRING,
  segment STRING,
  address STRUCT<street STRING, city STRING, zip STRING, country STRING>,
  created_at TIMESTAMP
) AS
SELECT
  id AS customer_id,
  CONCAT('user', CAST(id AS STRING), '@northstar.example') AS email,
  CASE MOD(id, 4) WHEN 0 THEN 'GB' WHEN 1 THEN 'US' WHEN 2 THEN 'DE' ELSE 'SG' END AS country_code,
  CASE MOD(id, 4) WHEN 0 THEN 'bronze' WHEN 1 THEN 'silver' WHEN 2 THEN 'gold' ELSE 'platinum' END AS loyalty_tier,
  CASE MOD(id, 3) WHEN 0 THEN 'organic' WHEN 1 THEN 'paid_search' ELSE 'referral' END AS acquisition_channel,
  CASE MOD(id, 5) WHEN 0 THEN 'inactive' ELSE 'active' END AS status,
  CASE MOD(id, 3) WHEN 0 THEN 'emea' WHEN 1 THEN 'na' ELSE 'apac' END AS region,
  CASE MOD(id, 3) WHEN 0 THEN 'smb' WHEN 1 THEN 'mid_market' ELSE 'enterprise' END AS segment,
  STRUCT(
    CONCAT(CAST(id * 10 AS STRING), ' High St') AS street,
    CASE MOD(id, 3) WHEN 0 THEN 'London' WHEN 1 THEN 'New York' ELSE 'Singapore' END AS city,
    CONCAT('Z', LPAD(CAST(1000 + id AS STRING), 4, '0')) AS zip,
    CASE MOD(id, 3) WHEN 0 THEN 'UK' WHEN 1 THEN 'US' ELSE 'SG' END AS country
  ) AS address,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL id DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 50)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_orders\` AS
SELECT
  id AS order_id,
  MOD(id - 1, 50) + 1 AS customer_id,
  DATE_SUB(CURRENT_DATE(), INTERVAL MOD(id, 30) DAY) AS order_date,
  CASE MOD(id, 4) WHEN 0 THEN 'paid' WHEN 1 THEN 'shipped' WHEN 2 THEN 'completed' ELSE 'cancelled' END AS status,
  CASE MOD(id, 3) WHEN 0 THEN 'emea' WHEN 1 THEN 'na' ELSE 'apac' END AS region,
  CASE MOD(id, 3) WHEN 0 THEN 'GBP' WHEN 1 THEN 'USD' ELSE 'SGD' END AS currency_code,
  (MOD(id, 10) + 1) * 2500 AS total_cents,
  ROUND(MOD(id * 17, 100) / 100.0, 2) AS risk_score,
  IF(MOD(id, 3) = 0, CONCAT('DISC', CAST(MOD(id, 5) AS STRING)), NULL) AS discount_code,
  IF(MOD(id, 4) = 0, CONCAT('PROMO', CAST(MOD(id, 4) AS STRING)), NULL) AS promo_code,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL MOD(id, 30) DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 120)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_order_items\` AS
SELECT
  id AS item_id,
  MOD(id - 1, 120) + 1 AS order_id,
  MOD(id - 1, 25) + 1 AS product_id,
  CONCAT('SKU-', LPAD(CAST(MOD(id - 1, 25) + 1 AS STRING), 4, '0')) AS sku,
  MOD(id, 4) + 1 AS qty,
  (MOD(id, 8) + 2) * 1000 AS unit_price_cents,
  (MOD(id, 5) + 1) * 500 AS unit_cost_cents,
  'fulfilled' AS status,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL MOD(id, 30) DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 200)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_payments\` AS
SELECT
  id AS payment_id,
  MOD(id - 1, 120) + 1 AS order_id,
  MOD(id - 1, 50) + 1 AS customer_id,
  DATE_SUB(CURRENT_DATE(), INTERVAL MOD(id, 20) DAY) AS payment_date,
  (MOD(id, 10) + 1) * 2500 AS amount_cents,
  CASE MOD(id, 3) WHEN 0 THEN 'card' WHEN 1 THEN 'bank_transfer' ELSE 'wallet' END AS method,
  CASE MOD(id, 2) WHEN 0 THEN 'clearing' ELSE 'settled' END AS ledger_bucket,
  CASE MOD(id, 4) WHEN 0 THEN 'pending' ELSE 'captured' END AS status,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL MOD(id, 20) DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 120)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_products\` AS
SELECT
  id AS product_id,
  CONCAT('SKU-', LPAD(CAST(id AS STRING), 4, '0')) AS sku,
  CASE MOD(id, 3) WHEN 0 THEN 'hardware' WHEN 1 THEN 'accessories' ELSE 'software' END AS category,
  CASE MOD(id, 4) WHEN 0 THEN 'Northstar' WHEN 1 THEN 'Polaris' WHEN 2 THEN 'Vega' ELSE 'Orion' END AS brand,
  (MOD(id, 6) + 1) * 400 AS unit_cost_cents,
  MOD(id, 5) = 0 AS legacy_flag,
  'active' AS status,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL id DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 25)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_subscriptions\` AS
SELECT
  id AS sub_id,
  MOD(id - 1, 50) + 1 AS customer_id,
  CASE MOD(id, 3) WHEN 0 THEN 'starter' WHEN 1 THEN 'growth' ELSE 'enterprise' END AS plan_code,
  CASE MOD(id, 3) WHEN 0 THEN 4900 WHEN 1 THEN 19900 ELSE 99900 END AS mrr_cents,
  CASE MOD(id, 4) WHEN 0 THEN 'churned' ELSE 'active' END AS status,
  CASE MOD(id, 3) WHEN 0 THEN 'emea' WHEN 1 THEN 'na' ELSE 'apac' END AS region,
  DATE_SUB(CURRENT_DATE(), INTERVAL id * 3 DAY) AS started_at,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL id DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 40)) AS id;

CREATE OR REPLACE TABLE \`${BENCH_PROD_PROJECT}.raw.raw_events\` AS
SELECT
  id AS event_id,
  MOD(id - 1, 50) + 1 AS customer_id,
  CASE MOD(id, 4) WHEN 0 THEN 'page_view' WHEN 1 THEN 'add_to_cart' WHEN 2 THEN 'checkout' ELSE 'purchase' END AS event_type,
  CASE MOD(id, 3) WHEN 0 THEN 'web' WHEN 1 THEN 'ios' ELSE 'android' END AS channel,
  'processed' AS status,
  CASE MOD(id, 3) WHEN 0 THEN 'emea' WHEN 1 THEN 'na' ELSE 'apac' END AS region,
  TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL MOD(id, 14) DAY) AS created_at
FROM UNNEST(GENERATE_ARRAY(1, 150)) AS id;
EOF

# 3. Build the ~200-model Dataform project into BENCH_PROD_PROJECT
echo "=== Running dataform run into $BENCH_PROD_PROJECT (full-refresh) ==="
cat > "$DEPLOYED_DIR/.df-credentials.json" <<EOF
{
  "projectId": "${BENCH_PROD_PROJECT}",
  "location": "${BENCH_LOCATION}"
}
EOF

(
  cd "$DEPLOYED_DIR"
  dataform run \
    --default-database="$BENCH_PROD_PROJECT" \
    --default-location="$BENCH_LOCATION" \
    --full-refresh
)

# 3b. Also seed the dev baseline in BENCH_AGENT_PROJECT (EU) so default-target dry runs
#     (xf impact without defer-to-prod, plus H2 unset-prodCompilerOptions) resolve cleanly in EU.
echo "=== Seeding dev baseline in $BENCH_AGENT_PROJECT (EU) ==="
for ds in stg int mart rpt assertions; do
  bq --project_id="$BENCH_AGENT_PROJECT" --location="$BENCH_LOCATION" mk --dataset --force "${BENCH_AGENT_PROJECT}:${ds}" >/dev/null 2>&1 || true
done
cat > "$DEPLOYED_DIR/.df-credentials.json" <<EOF
{
  "projectId": "${BENCH_AGENT_PROJECT}",
  "location": "${BENCH_LOCATION}"
}
EOF
(
  cd "$DEPLOYED_DIR"
  dataform run \
    --default-database="$BENCH_AGENT_PROJECT" \
    --default-location="$BENCH_LOCATION" \
    --full-refresh
)

# 4. Materialize external out-of-repo tables & create unqueried external view
echo "=== Seeding external out-of-repo tables and unqueried view ==="
python3 - "$WORK_DIR/external_objects.json" "$BENCH_PROD_PROJECT" "$BENCH_LOCATION" <<'PY'
import json, subprocess, sys
ext = json.load(open(sys.argv[1]))
prod, loc = sys.argv[2], sys.argv[3]

for tbl in ext["external_tables"]:
    tid = tbl["id"]
    print(f"  [ext table] {tid}")
    sql = f"CREATE OR REPLACE TABLE `{tid}` AS\n{tbl['sql']}"
    subprocess.run(
        ["bq", f"--project_id={prod}", f"--location={loc}", "query", "--use_legacy_sql=false", "--nouse_cache", sql],
        check=True,
        stdout=subprocess.DEVNULL,
    )

for vw in ext["external_views"]:
    vid = vw["id"]
    print(f"  [ext view]  {vid} (unqueried)")
    sql = f"CREATE OR REPLACE VIEW `{vid}` AS\n{vw['sql']}"
    subprocess.run(
        ["bq", f"--project_id={prod}", f"--location={loc}", "query", "--use_legacy_sql=false", "--nouse_cache", sql],
        check=True,
        stdout=subprocess.DEVNULL,
    )
PY

# 5. Replay seeded BI SELECT queries as looker-bi and tableau-bi service accounts
echo "=== Seeding BI query history (Looker & Tableau SAs) ==="
python3 - "$WORK_DIR/external_objects.json" "$BENCH_PROD_PROJECT" "$BENCH_LOCATION" "$CONFIG_FILE" <<'PY'
import json, os, subprocess, sys, tempfile

ext = json.load(open(sys.argv[1]))
prod, loc, cfg_path = sys.argv[2], sys.argv[3], sys.argv[4]
cfg = {}
for line in open(cfg_path):
    line = line.strip()
    if line and not line.startswith("#") and "=" in line:
        k, v = line.split("=", 1)
        cfg[k.strip()] = v.strip().strip('"').strip("'")

for q in ext["bi_queries"]:
    key_path = cfg[q["sa_key_var"]]
    print(f"  [bi query]  {q['id']} x{q['runs']}")
    with tempfile.TemporaryDirectory() as tmpcfg:
        env = os.environ.copy()
        env["CLOUDSDK_CONFIG"] = tmpcfg
        env["GOOGLE_APPLICATION_CREDENTIALS"] = key_path
        subprocess.run(
            ["gcloud", "auth", "activate-service-account", f"--key-file={key_path}", "--quiet"],
            env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        for i in range(q["runs"]):
            subprocess.run(
                [
                    "bq", f"--project_id={prod}", f"--location={loc}",
                    "query", "--use_legacy_sql=false", "--nouse_cache",
                    "--format=none", q["sql"],
                ],
                env=env, check=True, stdout=subprocess.DEVNULL,
            )
PY

date -u +"%Y-%m-%dT%H:%M:%SZ" > "$WORK_DIR/last_prod_refresh.txt"
echo "=== Prod refresh complete at $(cat "$WORK_DIR/last_prod_refresh.txt") ==="
echo "Note: Dataplex column-level lineage typically appears ~2 hours after table builds."
