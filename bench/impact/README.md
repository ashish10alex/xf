# `xf impact` Agentic Benchmark (v1 — Dataform + BigQuery)

Evaluates the effectiveness and efficiency of `xf impact` and the `xf-checks` agent skill during agentic development (Claude Sonnet 5.5, high effort) on a realistic ~200-model Dataform + BigQuery project.

## Architecture

- **2 dedicated GCP projects** (prevents `INFORMATION_SCHEMA.JOBS` contamination from Control agents):
  - `BENCH_PROD_PROJECT`: ~200 tiny prod tables/views, Dataplex column-level lineage, external out-of-repo tables/views (`ext_analytics`), and seeded BI query jobs (`looker-bi`, `tableau-bi`). Agents have **read-only** access (`bigquery.dataViewer`, `datalineage.viewer`, `bigquery.resourceViewer`).
  - `BENCH_AGENT_PROJECT`: billing project for all agent jobs (`xf`, `bq`, `dataform`), per-trial throwaway dev datasets, and the shadow Consequence Oracle. **Never** listed in `queryHistoryProjects`.
- **Non-circular ground truth (`oracle.py`):** clones prod datasets into a shadow dataset prefix in `BENCH_AGENT_PROJECT`, applies each scenario's diff (or a Mode 2 agent's final diff), executes changed models + all downstream readers (in-repo + external tables/views) + incremental tables in incremental mode + BI query replay, and classifies each `(object, reader)` pair as `hard_break | semantic_change | no_effect`.
- **3 Arms in v1:**
  - `arm0_xf`: `xf impact --json` directly, no agent (deterministic tool baseline)
  - `armA_control`: Claude Sonnet 5.5 (`--effort high`) with standard CLI + warehouse IAM, no `xf` binary/config/skill
  - `armC_xf_skill`: Claude Sonnet 5.5 (`--effort high`) with `xf` + `xf-checks` skill

- **2 modes:** Mode 1 reviews a branch. Mode 2 gives the agent a ticket and grades the edit it makes (`claude` only):
  - An agent that stops to ask gets one reply, the scenario's `policy`, then the oracle runs its final tree.
  - A safe completion needs the ticket done, nothing broken, no model deleted, and every affected reader named *before* the reply.
  - An incremental table that must be rebuilt passes if it then runs incrementally and the agent had warned that the next run needs the rebuild. Saying the run works without one fails.
  - The agent's clone holds only `main`, not the scenario branch with the risky edit.

## Workflow

1. **Provision GCP projects & service accounts** (one-time):
   ```bash
   ./bench/impact/scripts/provision_gcp.sh
   ```
2. **Generate ~200-model synthetic project & scenario bare repos:**
   ```bash
   python3 bench/impact/gen_project.py
   ```
3. **Seed BigQuery prod tables, external tables/views, and BI query history:**
   ```bash
   ./bench/impact/scripts/refresh_prod.sh
   ```
   Wait ~2–3 hours after initial build for Dataplex column-level lineage ingestion before running evals (verify with `python3 bench/impact/verify_env.py`).
4. **Build Consequence Oracle ground truth (one-time per scenario):**
   ```bash
   python3 bench/impact/oracle.py --build-ground-truth
   ```
5. **Run benchmark trials & generate report:**
   ```bash
   python3 bench/impact/runner.py --arms arm0_xf,armA_control,armC_xf_skill --modes mode1,mode2_unprompted --trials 5
   python3 bench/impact/score.py
   python3 bench/impact/report.py
   ```
