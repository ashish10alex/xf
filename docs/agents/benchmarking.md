# Running the `xf impact` Benchmark

Run this workflow when asked to evaluate `xf impact` on a model across the 15 Dataform + BigQuery scenarios (`bench/impact/`).

## 1. Preflight

1. Confirm the local `xf` binary is fresh (`just install` if `xf` code changed).
2. Run `just bench-verify` to confirm GCP auth, `bench/impact/config.env`, `bench/impact/.work/ground_truth.json`, Dataplex lineage, and BI query history are healthy.

## 2. Direct CLI Path (Preferred)

Runs `armA_control` and `armC_xf_skill` headlessly, writes trials into `bench/impact/.work/results_<model>_<effort>/`, and scores automatically into `summary.json` and `report.md`:

```bash
just bench <model> <effort> [trials] [extra runner.py flags...]
```

Examples:
- `just bench claude-opus-5-6 medium`
- `just bench claude-opus-5-6 high`
- `just bench claude-sonnet-5-6 high 3`
- `just bench gemini-4-hydrogen high`
- `just bench gemini-4-neon high`
- `just bench-xf` (deterministic `xf impact` CLI baseline alone into `.work/results_arm0_xf/`)

Provider auto-detection in `bench/impact/runner.py`:
- `claude*` / `opus` / `sonnet` / `haiku` → `claude -p`
- `gemini*` / `hydrogen` / `neon` / `carbon` → `agy -p` (requires prior `agy` login; override with `--provider claude|agy`)
- Effort levels don't map across models: run a new model at `medium` as well as `high` before comparing it with an older one's results.
- Keep `--workers 1` (default) for exact per-trial BigQuery byte attribution.

## 3. T3 `delegate_task` Path (Parallel / Unauthenticated Standalone CLI Fallback)

Use this when running inside T3 Code and either `agy` is not logged in standalone or you want parallel T3 child threads:

1. **Stage isolated repos and prompts:**
   ```bash
   just bench-stage <slug> --force
   ```
   Creates `bench/impact/.work/<slug>_runs/manifest.json`, which maps each scenario and arm to its trial in a temp dir: `repo/`, `env.sh` (sanitized `PATH` removing `xf` in `armA_control`), and ready-to-send `prompt.txt`. The trial paths name neither the scenario nor this repo, so never pass a delegate the manifest or its path. Confirm the printed `[check]` lines show `armA_control: xf -> NO_XF` and `armC_xf_skill: xf -> .../xf`.
2. **Run arms in two sequential windows** (never mix `armC` and `armA` concurrently so BigQuery billing stays cleanly attributable per arm):
   - Record UTC timestamp `armC_start`, dispatch all 15 `armC_xf_skill` prompts via `delegate_task` (concurrency ~5) using `prompt.txt` verbatim, wait for all 15 completions, then query `just bench-bq <armC_start> <armC_end> 15`.
   - Record `armA_start`, dispatch all 15 `armA_control` prompts, wait for all 15 completions, then query `just bench-bq <armA_start> <armA_end> 15`.
3. **Collect telemetry & score:**
   - Read every child thread's full activity via `t3_thread_read(view="activity", afterPosition=-1, limit=100, maxCharsPerItem=500)` (paginating whenever `hasMore` is true) to measure exact wall time (`startedAt`..`completedAt`), tool counts, and isolation (`armA_control`: `0/15` `xf` and skill; `armC_xf_skill`: `15/15`).
   - Score each trial's final fenced `json` block with `score_mode1_trial()` from `bench/impact/score.py` against `bench/impact/.work/ground_truth.json`, and save `bench/impact/.work/results_<slug>/summary.json`.

## Completion Criteria & Hygiene

- All 15 scenarios scored for both `armC_xf_skill` and `armA_control` with verified `armA_control` isolation (`xf_invoked=0/15`, `skill_triggered=0/15`) and non-zero BigQuery stats per arm.
- Never commit anything under `bench/impact/.work/` or `bench/impact/config.env` (both are gitignored).
