#!/usr/bin/env bash
set -euo pipefail

# Provision two isolated GCP projects for the xf impact benchmark:
#   - BENCH_PROD_PROJECT: read-only prod tables, Dataplex lineage, external tables/views, seeded BI jobs
#   - BENCH_AGENT_PROJECT: billing project for all agent jobs & throwaway dev datasets (never in queryHistoryProjects)

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCH_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
WORK_DIR="$BENCH_DIR/.work"
KEYS_DIR="$WORK_DIR/keys"
CONFIG_FILE="$BENCH_DIR/config.env"

mkdir -p "$KEYS_DIR"
chmod 700 "$KEYS_DIR"

if [ -f "$CONFIG_FILE" ]; then
  # shellcheck disable=SC1090
  source "$CONFIG_FILE"
fi

SUFFIX="${BENCH_SUFFIX:-$(date -u +%y%m%d)-$(openssl rand -hex 2)}"
BENCH_BILLING_ACCOUNT="${BENCH_BILLING_ACCOUNT:-01D58C-5D0758-28C06B}"
BENCH_LOCATION="${BENCH_LOCATION:-EU}"
BENCH_PROD_PROJECT="${BENCH_PROD_PROJECT:-xf-bench-prod-${SUFFIX}}"
BENCH_AGENT_PROJECT="${BENCH_AGENT_PROJECT:-xf-bench-agent-${SUFFIX}}"

echo "=== Provisioning xf impact benchmark GCP projects ==="
echo "  Prod project:    $BENCH_PROD_PROJECT"
echo "  Agent project:   $BENCH_AGENT_PROJECT"
echo "  Billing account: $BENCH_BILLING_ACCOUNT"
echo "  Location:        $BENCH_LOCATION"

ensure_project() {
  local pid="$1"
  local pname="$2"
  if gcloud projects describe "$pid" >/dev/null 2>&1; then
    echo "[ok] project exists: $pid"
  else
    echo "[create] project: $pid"
    gcloud projects create "$pid" --name="$pname" --quiet
  fi
  gcloud billing projects link "$pid" --billing-account="$BENCH_BILLING_ACCOUNT" --quiet >/dev/null
  echo "[ok] billing linked: $pid -> $BENCH_BILLING_ACCOUNT"
}

ensure_project "$BENCH_PROD_PROJECT" "xf Bench Prod"
ensure_project "$BENCH_AGENT_PROJECT" "xf Bench Agent"

echo "=== Enabling APIs ==="
gcloud services enable \
  bigquery.googleapis.com \
  datalineage.googleapis.com \
  dataplex.googleapis.com \
  iam.googleapis.com \
  --project="$BENCH_PROD_PROJECT" --quiet

gcloud services enable \
  bigquery.googleapis.com \
  datalineage.googleapis.com \
  iam.googleapis.com \
  --project="$BENCH_AGENT_PROJECT" --quiet

ensure_sa() {
  local project="$1"
  local name="$2"
  local display="$3"
  local email="${name}@${project}.iam.gserviceaccount.com"
  if gcloud iam service-accounts describe "$email" --project="$project" >/dev/null 2>&1; then
    echo "[ok] SA exists: $email"
  else
    echo "[create] SA: $email"
    gcloud iam service-accounts create "$name" --display-name="$display" --project="$project" --quiet
    # Brief wait for IAM propagation
    sleep 5
  fi
}

ensure_key() {
  local project="$1"
  local email="$2"
  local key_path="$3"
  if [ -f "$key_path" ]; then
    echo "[ok] key exists: $key_path"
  else
    echo "[create] key: $key_path"
    gcloud iam service-accounts keys create "$key_path" \
      --iam-account="$email" --project="$project" --quiet
    chmod 600 "$key_path"
  fi
}

echo "=== Creating service accounts ==="
ensure_sa "$BENCH_AGENT_PROJECT" "bench-agent" "xf Benchmark Agent (Read-Only Prod, Dev JobUser)"
ensure_sa "$BENCH_PROD_PROJECT" "looker-bi" "Simulated Looker BI Consumer"
ensure_sa "$BENCH_PROD_PROJECT" "tableau-bi" "Simulated Tableau BI Consumer"

AGENT_SA="bench-agent@${BENCH_AGENT_PROJECT}.iam.gserviceaccount.com"
LOOKER_SA="looker-bi@${BENCH_PROD_PROJECT}.iam.gserviceaccount.com"
TABLEAU_SA="tableau-bi@${BENCH_PROD_PROJECT}.iam.gserviceaccount.com"

echo "=== Binding IAM roles ==="
# Agent SA: READ-ONLY on prod (dataViewer + datalineage.viewer + resourceViewer for JOBS history)
for role in roles/bigquery.dataViewer roles/datalineage.viewer roles/bigquery.resourceViewer; do
  gcloud projects add-iam-policy-binding "$BENCH_PROD_PROJECT" \
    --member="serviceAccount:${AGENT_SA}" --role="$role" --quiet >/dev/null
done

# Agent SA: jobUser + dataEditor on agent project (for dry runs, dev builds, and queries billed to agent project)
for role in roles/bigquery.jobUser roles/bigquery.dataEditor; do
  gcloud projects add-iam-policy-binding "$BENCH_AGENT_PROJECT" \
    --member="serviceAccount:${AGENT_SA}" --role="$role" --quiet >/dev/null
done

# BI SAs: jobUser + dataViewer on prod project so their SELECT queries appear in prod INFORMATION_SCHEMA.JOBS
for bi_sa in "$LOOKER_SA" "$TABLEAU_SA"; do
  for role in roles/bigquery.jobUser roles/bigquery.dataViewer; do
    gcloud projects add-iam-policy-binding "$BENCH_PROD_PROJECT" \
      --member="serviceAccount:${bi_sa}" --role="$role" --quiet >/dev/null
  done
done

AGENT_KEY="$KEYS_DIR/bench-agent.json"
LOOKER_KEY="$KEYS_DIR/looker-bi.json"
TABLEAU_KEY="$KEYS_DIR/tableau-bi.json"

ensure_key "$BENCH_AGENT_PROJECT" "$AGENT_SA" "$AGENT_KEY"
ensure_key "$BENCH_PROD_PROJECT" "$LOOKER_SA" "$LOOKER_KEY"
ensure_key "$BENCH_PROD_PROJECT" "$TABLEAU_SA" "$TABLEAU_KEY"

cat > "$CONFIG_FILE" <<EOF
BENCH_PROD_PROJECT="${BENCH_PROD_PROJECT}"
BENCH_AGENT_PROJECT="${BENCH_AGENT_PROJECT}"
BENCH_LOCATION="${BENCH_LOCATION}"
BENCH_BILLING_ACCOUNT="${BENCH_BILLING_ACCOUNT}"
BENCH_AGENT_SA="${AGENT_SA}"
BENCH_AGENT_KEY="${AGENT_KEY}"
BENCH_LOOKER_SA="${LOOKER_SA}"
BENCH_LOOKER_KEY="${LOOKER_KEY}"
BENCH_TABLEAU_SA="${TABLEAU_SA}"
BENCH_TABLEAU_KEY="${TABLEAU_KEY}"
EOF
chmod 600 "$CONFIG_FILE"

echo "=== Wrote $CONFIG_FILE ==="
echo "Done. Next: python3 bench/impact/gen_project.py && ./bench/impact/scripts/refresh_prod.sh"
