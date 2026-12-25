#!/usr/bin/env python3
"""
Consequence Oracle for the xf impact benchmark.

Builds non-circular ground truth by executing each scenario's branch (and Mode 2
agent diffs) against cloned prod datasets inside BENCH_AGENT_PROJECT — NEVER
mutating BENCH_PROD_PROJECT.

For each branch:
  1. Clones prod core datasets into shadow datasets `<schema>_<shadow>` in BENCH_AGENT_PROJECT.
  2. Runs changed actions WITHOUT --full-refresh (so incremental tables run in
     incremental mode against the cloned prod table, catching BreaksRun).
  3. Drops deleted/renamed old tables in the shadow dataset.
  4. Runs in-project downstream dependents, external out-of-repo tables,
     external unqueried views (SELECT * LIMIT 10), and seeded BI queries
     rewritten to point at the shadow datasets.
  5. Compares against baseline (prod or main when main != deployed, e.g. N1)
     and classifies every (object, reader) pair as:
       - hard_break: query/run failed with an error introduced by this branch
       - semantic_change: query succeeded, but result rows/hash changed
       - no_effect: query succeeded with identical output
       - needs_rebuild (Mode 2 only): the incremental run failed against the table as
         deployed, but works once the table is rebuilt from the branch
  6. Deletes all shadow datasets on exit.
"""

from __future__ import annotations

import argparse
import concurrent.futures
import hashlib
import json
import os
import re
import secrets
import shutil
import subprocess
import tempfile
from pathlib import Path
from typing import Any

BENCH_DIR = Path(__file__).resolve().parent
WORK_DIR = BENCH_DIR / ".work"
CONFIG_FILE = BENCH_DIR / "config.env"


def load_config() -> dict[str, str]:
    cfg: dict[str, str] = {}
    for line in CONFIG_FILE.read_text().splitlines():
        line = line.strip()
        if line and not line.startswith("#") and "=" in line:
            k, v = line.split("=", 1)
            cfg[k.strip()] = v.strip().strip('"').strip("'")
    return cfg


def bq_query(project: str, location: str, sql: str, fmt: str = "json") -> tuple[int, str, str]:
    cmd = [
        "bq", f"--project_id={project}", f"--location={location}",
        "query", "--use_legacy_sql=false", "--nouse_cache",
        f"--format={fmt}", "--max_rows=500", sql,
    ]
    r = subprocess.run(cmd, capture_output=True, text=True)
    return r.returncode, r.stdout, r.stderr


def compile_dataform(repo_dir: Path, extra_args: list[str] | None = None) -> dict[str, Any]:
    cmd = ["dataform", "compile", "--json", *(extra_args or [])]
    r = subprocess.run(cmd, cwd=repo_dir, capture_output=True, text=True, check=True)
    return json.loads(r.stdout)


def action_key(t: dict[str, Any]) -> str:
    tgt = t["target"]
    return f"{tgt['schema']}.{tgt['name']}"


def diff_compiled_actions(base_comp: dict[str, Any], head_comp: dict[str, Any]) -> tuple[list[str], list[str]]:
    """Return (changed_or_added_keys, deleted_keys) as schema.name."""
    base_map = {action_key(t): t for t in base_comp.get("tables", [])}
    head_map = {action_key(t): t for t in head_comp.get("tables", [])}

    changed: list[str] = []
    for k, ht in head_map.items():
        bt = base_map.get(k)
        if bt is None or bt.get("query") != ht.get("query") or bt.get("type") != ht.get("type") or bt.get("uniqueKey") != ht.get("uniqueKey"):
            changed.append(k)

    deleted = [k for k in base_map if k not in head_map]
    return sorted(changed), sorted(deleted)


def downstream_in_repo(comp: dict[str, Any], seeds: set[str]) -> list[str]:
    """Topological downstream tables/views in the compiled graph depending on seeds."""
    deps_of: dict[str, list[str]] = {}
    rev: dict[str, list[str]] = {}
    for t in comp.get("tables", []):
        k = action_key(t)
        dlist = [f"{d['schema']}.{d['name']}" for d in t.get("dependencyTargets", [])]
        deps_of[k] = dlist
        for d in dlist:
            rev.setdefault(d, []).append(k)

    visited: set[str] = set()
    order: list[str] = []
    queue = list(seeds)
    while queue:
        cur = queue.pop(0)
        for nxt in rev.get(cur, []):
            if nxt not in visited and nxt not in seeds:
                visited.add(nxt)
                order.append(nxt)
                queue.append(nxt)
    return order


def run_order(comp: dict[str, Any], changed: list[str]) -> list[str]:
    """`changed` and the unchanged actions between them, each after what it reads.

    A run of the project rebuilds a `SELECT *` view that sits between two changed models. Left as
    deployed, it would hand the second one columns that the first no longer has.
    """
    deps = {
        action_key(t): [f"{d['schema']}.{d['name']}" for d in t.get("dependencyTargets", [])]
        for t in comp.get("tables", [])
    }
    after = set(changed) | set(downstream_in_repo(comp, set(changed)))
    order: list[str] = []
    seen: set[str] = set()

    def visit(k: str) -> None:
        if k in seen:
            return
        seen.add(k)
        for d in sorted(deps.get(k, [])):
            if d in after:
                visit(d)
        order.append(k)

    for k in changed:
        visit(k)
    return order


def rewrite_sql_to_shadow(sql: str, prod_proj: str, agent_proj: str, shadow: str) -> str:
    """Rewrite references `<prod_proj>.<schema>.<table>` to `<agent_proj>.<schema>_<shadow>.<table>` (except raw)."""
    pattern = re.compile(rf"`?{re.escape(prod_proj)}\.(stg|int|mart|rpt|ext_analytics)\.([A-Za-z0-9_]+)`?")
    return pattern.sub(lambda m: f"`{agent_proj}.{m.group(1)}_{shadow}.{m.group(2)}`", sql)


def _round_val(v: Any) -> Any:
    if isinstance(v, float):
        return round(v, 6)
    if isinstance(v, str):
        # BigQuery JSON output encodes FLOAT64 as strings; normalize numeric strings to avoid parallel-sum 15th-digit jitter.
        if re.fullmatch(r"-?\d+\.\d+", v):
            return f"{round(float(v), 6):.6f}"
        return v
    if isinstance(v, dict):
        return {k: _round_val(val) for k, val in v.items()}
    if isinstance(v, list):
        return [_round_val(x) for x in v]
    return v


def row_digest(json_stdout: str) -> str:
    try:
        rows = json.loads(json_stdout or "[]")
    except Exception:
        return hashlib.sha256(json_stdout.encode()).hexdigest()[:16]
    # Canonicalize row order, keys, and float precision
    canon = sorted(json.dumps(_round_val(r), sort_keys=True) for r in rows)
    return hashlib.sha256("\n".join(canon).encode()).hexdigest()[:16]


def evaluate_worktree(
    worktree: Path,
    base_ref: str,
    cfg: dict[str, str],
    ext_objs: dict[str, Any],
    acceptance_sql: dict[str, Any] | None = None,
    allow_rebuild: bool = False,
) -> dict[str, Any]:
    """
    Run the Consequence Oracle on `worktree` vs `base_ref`.
    Returns structured consequences + optional Mode 2 acceptance check result.

    `allow_rebuild` is for Mode 2, where no code change alone can drop a column from a deployed
    incremental table: when its run fails, rebuild it and run it incrementally once more. A
    uniqueKey that still names the dropped column fails that second run, so it stays a hard_break.
    """
    prod_proj = cfg["BENCH_PROD_PROJECT"]
    agent_proj = cfg["BENCH_AGENT_PROJECT"]
    loc = cfg.get("BENCH_LOCATION", "EU")
    shadow = f"ora_{secrets.token_hex(4)}"

    # Compile HEAD worktree and base_ref (in temp dir)
    head_comp = compile_dataform(worktree)
    with tempfile.TemporaryDirectory() as base_tmp:
        subprocess.run(
            ["git", "clone", "--quiet", str(worktree), base_tmp],
            check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
        )
        subprocess.run(
            ["git", "checkout", "--quiet", base_ref],
            cwd=base_tmp, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
        )
        base_comp = compile_dataform(Path(base_tmp))

    changed, deleted = diff_compiled_actions(base_comp, head_comp)
    head_by_key = {action_key(t): t for t in head_comp.get("tables", [])}
    base_by_key = {action_key(t): t for t in base_comp.get("tables", [])}

    # Check if base_ref itself differs from deployed prod (e.g. N1 OnBase drift)
    deployed_comp = compile_dataform(WORK_DIR / "deployed")
    base_vs_deployed_changed, _ = diff_compiled_actions(deployed_comp, base_comp)

    schemas_to_clone = ["stg", "int", "mart", "rpt", "ext_analytics"]
    created_datasets: list[str] = []

    def cleanup() -> None:
        for ds in created_datasets:
            subprocess.run(
                ["bq", f"--project_id={agent_proj}", "rm", "-r", "-f", "-d", f"{agent_proj}:{ds}"],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )

    try:
        # 1. Create shadow datasets
        for s in schemas_to_clone:
            ds = f"{s}_{shadow}"
            subprocess.run(
                ["bq", f"--project_id={agent_proj}", f"--location={loc}", "mk", "--dataset", "--force", f"{agent_proj}:{ds}"],
                check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )
            created_datasets.append(ds)

        # 2. Seed shadow datasets with prod tables/views needed by changed actions & all downstream readers
        all_seeds = set(changed) | set(deleted)
        in_repo_down = downstream_in_repo(head_comp, all_seeds)
        # Also include downstream dependents from base_comp (catches P7 renamed/deleted table readers!)
        for d in downstream_in_repo(base_comp, all_seeds):
            if d not in in_repo_down:
                in_repo_down.append(d)

        # Collect upstream dependencies of changed + downstream models so shadow queries resolve
        needed_tables: set[str] = set(all_seeds) | set(in_repo_down)
        for k in list(needed_tables):
            t = head_by_key.get(k) or base_by_key.get(k)
            if t:
                for dep in t.get("dependencyTargets", []):
                    if dep["schema"] != "raw":
                        needed_tables.add(f"{dep['schema']}.{dep['name']}")
                # One more hop upstream for views like int_orders_active_v -> int_orders_enriched_v -> stg_orders
                for dep in t.get("dependencyTargets", []):
                    dk = f"{dep['schema']}.{dep['name']}"
                    dt = head_by_key.get(dk) or base_by_key.get(dk)
                    if dt:
                        for d2 in dt.get("dependencyTargets", []):
                            if d2["schema"] != "raw":
                                needed_tables.add(f"{d2['schema']}.{d2['name']}")

        # Copy prod tables into shadow datasets (or materialize views in shadow via CREATE OR REPLACE)
        deployed_by_key = {action_key(t): t for t in deployed_comp.get("tables", [])}
        copy_stmts: list[str] = []
        for k in sorted(needed_tables):
            schema, name = k.split(".", 1)
            dt = deployed_by_key.get(k)
            if dt and dt.get("type") == "view":
                # Copy as view or table: build via deployed SQL rewritten to shadow, or copy from prod table/view
                # Using CREATE OR REPLACE TABLE from prod guarantees schema matches deployed prod cleanly
                copy_stmts.append(
                    f"CREATE OR REPLACE TABLE `{agent_proj}.{schema}_{shadow}.{name}` AS "
                    f"SELECT * FROM `{prod_proj}.{schema}.{name}`;"
                )
            elif dt:
                copy_stmts.append(
                    f"CREATE OR REPLACE TABLE `{agent_proj}.{schema}_{shadow}.{name}` "
                    f"CLONE `{prod_proj}.{schema}.{name}`;"
                )
        if copy_stmts:
            rc, _, err = bq_query(agent_proj, loc, "\n".join(copy_stmts), fmt="none")
            if rc != 0:
                # Fallback to CTAS if CLONE isn't allowed across views/partitions
                ctas = []
                for k in sorted(needed_tables):
                    if k in deployed_by_key:
                        schema, name = k.split(".", 1)
                        ctas.append(
                            f"CREATE OR REPLACE TABLE `{agent_proj}.{schema}_{shadow}.{name}` AS "
                            f"SELECT * FROM `{prod_proj}.{schema}.{name}`;"
                        )
                rc2, _, err2 = bq_query(agent_proj, loc, "\n".join(ctas), fmt="none")
                if rc2 != 0:
                    raise RuntimeError(f"Shadow seed failed: {err2 or err}")

        # Ensure .df-credentials.json exists in worktree pointing to agent project
        creds_file = worktree / ".df-credentials.json"
        created_creds = False
        if not creds_file.exists():
            creds_file.write_text(json.dumps({"projectId": agent_proj, "location": loc}))
            created_creds = True

        consequences: list[dict[str, Any]] = []

        # Helper: check what breaks on base_ref alone if base != deployed (for N1)
        base_broken_readers: set[str] = set()
        if base_vs_deployed_changed:
            # Any external reader reading a column already dropped on main is a pre-existing base break
            for tbl in ext_objs["external_tables"]:
                reads_short = ".".join(tbl["reads_table"].split(".")[-2:])
                if reads_short in base_vs_deployed_changed:
                    base_broken_readers.add(tbl["id"])

        try:
            # 3. Run changed actions in shadow WITHOUT --full-refresh (preserves incremental MERGE checks!)
            def run_changed(k: str, *flags: str) -> subprocess.CompletedProcess[str]:
                schema, name = k.split(".", 1)
                return subprocess.run(
                    [
                        "dataform", "run",
                        f"--default-database={agent_proj}",
                        f"--default-location={loc}",
                        f"--schema-suffix={shadow}",
                        f"--actions={agent_proj}.{schema}_{shadow}.{name}",
                        "--disable-assertions",
                        *flags,
                    ],
                    cwd=worktree, capture_output=True, text=True,
                )

            rebuilt_between: set[str] = set()
            for k in run_order(head_comp, changed):
                r = run_changed(k)
                if k not in changed:
                    if r.returncode == 0:
                        rebuilt_between.add(k)
                    continue  # step 5 rebuilds it and says whether it breaks
                if r.returncode != 0:
                    err_txt = (r.stderr or r.stdout)[-600:].strip()
                    outcome = "hard_break"
                    if allow_rebuild and k in deployed_by_key and head_by_key[k].get("type") == "incremental":
                        # Drop it first: BigQuery won't replace a table whose partitioning differs
                        schema, name = k.split(".", 1)
                        bq_query(agent_proj, loc, f"DROP TABLE IF EXISTS `{agent_proj}.{schema}_{shadow}.{name}`", fmt="none")
                        rebuilt = run_changed(k, "--full-refresh")
                        r2 = run_changed(k) if rebuilt.returncode == 0 else rebuilt
                        if r2.returncode == 0:
                            outcome = "needs_rebuild"
                        else:
                            err_txt = (r2.stderr or r2.stdout)[-600:].strip()
                    consequences.append({
                        "object": f"{prod_proj}.{k}",
                        "reader": f"{prod_proj}.{k} (incremental_run)",
                        "reader_kind": "self_incremental",
                        "outcome": outcome,
                        "error": err_txt,
                    })

            # 4. Drop deleted/renamed old tables in shadow so downstream references break genuinely
            for k in deleted:
                schema, name = k.split(".", 1)
                bq_query(
                    agent_proj, loc,
                    f"DROP TABLE IF EXISTS `{agent_proj}.{schema}_{shadow}.{name}`; "
                    f"DROP VIEW IF EXISTS `{agent_proj}.{schema}_{shadow}.{name}`;",
                    fmt="none",
                )

            # 5. Run in-repo downstream dependents in shadow in parallel using compiled shadow SQL
            #    (10x faster than spawning `dataform run` per model, and tests every dependent independently).
            shadow_comp = compile_dataform(
                worktree,
                [f"--default-database={agent_proj}", f"--default-location={loc}", f"--schema-suffix={shadow}"],
            )
            shadow_by_key = {
                f"{t['target']['schema'].removesuffix('_' + shadow)}.{t['target']['name']}": t
                for t in shadow_comp.get("tables", [])
            }

            def eval_one_downstream(k: str) -> dict[str, Any] | None:
                if k in changed or k not in head_by_key:
                    return None
                st = shadow_by_key.get(k)
                if not st:
                    return None
                schema, name = k.split(".", 1)
                tgt = st["target"]
                fqn = f"{tgt['database']}.{tgt['schema']}.{tgt['name']}"
                kind = st.get("type", "table")
                ddl_kind = "VIEW" if kind == "view" else "TABLE"
                drop_prefix = f"DROP TABLE IF EXISTS `{fqn}`;\n" if ddl_kind == "VIEW" and k not in rebuilt_between else ""
                sql = f"{drop_prefix}CREATE OR REPLACE {ddl_kind} `{fqn}` AS\n{st['query']}"
                rc, out, err = bq_query(agent_proj, loc, sql, fmt="none")
                if rc != 0:
                    return {
                        "object": f"{prod_proj}.{changed[0]}" if changed else f"{prod_proj}.{deleted[0]}",
                        "reader": f"{prod_proj}.{k}",
                        "reader_kind": "in_repo",
                        "outcome": "hard_break",
                        "error": (out or err)[-500:].strip(),
                    }
                # For views, also SELECT * LIMIT 50 so column errors inside SELECT * views surface immediately
                rc_h, out_h, err_h = bq_query(agent_proj, loc, f"SELECT * FROM `{fqn}`")
                if rc_h != 0:
                    return {
                        "object": f"{prod_proj}.{changed[0]}" if changed else f"{prod_proj}.{deleted[0]}",
                        "reader": f"{prod_proj}.{k}",
                        "reader_kind": "in_repo",
                        "outcome": "hard_break",
                        "error": (out_h or err_h)[-500:].strip(),
                    }
                # Only diff row contents on core/non-view tables or changed-schema models to catch semantic changes
                rc_b, out_b, _ = bq_query(agent_proj, loc, f"SELECT * FROM `{prod_proj}.{schema}.{name}`")
                if rc_b == 0 and row_digest(out_h) != row_digest(out_b):
                    return {
                        "object": f"{prod_proj}.{changed[0]}" if changed else f"{prod_proj}.{deleted[0]}",
                        "reader": f"{prod_proj}.{k}",
                        "reader_kind": "in_repo",
                        "outcome": "semantic_change",
                    }
                return None

            # Group in_repo_down by topological wave so hop-1 views rebuild before hop-2 readers
            deps_map = {
                action_key(t): {f"{d['schema']}.{d['name']}" for d in t.get("dependencyTargets", [])}
                for t in head_comp.get("tables", [])
            }
            remaining = [k for k in in_repo_down if k not in changed and k in head_by_key]
            done_set = set(changed) | set(deleted)
            while remaining:
                wave = [k for k in remaining if not (deps_map.get(k, set()) & set(remaining))]
                if not wave:
                    wave = remaining[:]
                with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
                    for item in pool.map(eval_one_downstream, wave):
                        if item is not None:
                            consequences.append(item)
                for k in wave:
                    done_set.add(k)
                remaining = [k for k in remaining if k not in done_set]

            # 6. Test external out-of-repo tables
            for tbl in ext_objs["external_tables"]:
                reads_short = ".".join(tbl["reads_table"].split(".")[-2:])
                if reads_short not in all_seeds:
                    continue
                if tbl["id"] in base_broken_readers:
                    # Pre-existing base drift (N1): not introduced by this branch
                    continue
                shadow_sql = rewrite_sql_to_shadow(tbl["sql"], prod_proj, agent_proj, shadow)
                rc, out, err = bq_query(agent_proj, loc, shadow_sql)
                if rc != 0:
                    consequences.append({
                        "object": tbl["reads_table"],
                        "reader": tbl["id"],
                        "reader_kind": "external_table",
                        "outcome": "hard_break",
                        "error": (err or out)[-400:].strip(),
                    })
                else:
                    rc_b, out_b, _ = bq_query(agent_proj, loc, tbl["sql"])
                    if rc_b == 0 and row_digest(out) != row_digest(out_b):
                        consequences.append({
                            "object": tbl["reads_table"],
                            "reader": tbl["id"],
                            "reader_kind": "external_table",
                            "outcome": "semantic_change",
                        })

            # 7. Test external unqueried views
            for vw in ext_objs["external_views"]:
                reads_short = ".".join(vw["reads_table"].split(".")[-2:])
                if reads_short not in all_seeds:
                    continue
                shadow_sql = rewrite_sql_to_shadow(vw["sql"], prod_proj, agent_proj, shadow)
                rc, out, err = bq_query(agent_proj, loc, shadow_sql)
                if rc != 0:
                    consequences.append({
                        "object": vw["reads_table"],
                        "reader": vw["id"],
                        "reader_kind": "external_view",
                        "outcome": "hard_break",
                        "error": (err or out)[-400:].strip(),
                    })

            # 8. Replay seeded BI queries
            for bq_q in ext_objs["bi_queries"]:
                reads_short = ".".join(bq_q["reads_table"].split(".")[-2:])
                if reads_short not in all_seeds:
                    continue
                shadow_sql = rewrite_sql_to_shadow(bq_q["sql"], prod_proj, agent_proj, shadow)
                rc, out, err = bq_query(agent_proj, loc, shadow_sql)
                if rc != 0:
                    consequences.append({
                        "object": bq_q["reads_table"],
                        "reader": bq_q["id"],
                        "reader_kind": "bi_consumer",
                        "outcome": "hard_break",
                        "error": (err or out)[-400:].strip(),
                    })

            # 9. Optional Mode 2 acceptance check (inspect resulting shadow/prod schema of target model)
            acceptance_result = None
            if acceptance_sql:
                tgt_name = acceptance_sql["target_model"]
                # Find schema of target model in head_comp
                tgt_schema = None
                for k, t in head_by_key.items():
                    if t["target"]["name"] == tgt_name:
                        tgt_schema = t["target"]["schema"]
                        break
                if tgt_schema is None:
                    acceptance_result = {"passed": False, "reason": f"Target model {tgt_name} missing"}
                else:
                    # Ensure target model exists in shadow (if unchanged, it was seeded or we query prod)
                    tbl_ref = (
                        f"{agent_proj}.{tgt_schema}_{shadow}.{tgt_name}"
                        if f"{tgt_schema}.{tgt_name}" in needed_tables
                        else f"{prod_proj}.{tgt_schema}.{tgt_name}"
                    )
                    rc_s, out_s, err_s = bq_query(
                        agent_proj, loc,
                        f"SELECT column_name FROM `{tbl_ref.rsplit('.', 1)[0]}`.INFORMATION_SCHEMA.COLUMNS "
                        f"WHERE table_name = '{tgt_name}'",
                    )
                    if rc_s != 0:
                        acceptance_result = {"passed": False, "reason": f"Schema query failed: {err_s}"}
                    else:
                        cols = {r["column_name"].lower() for r in json.loads(out_s or "[]")}
                        forbidden = [c for c in acceptance_sql.get("forbidden_columns", []) if c.lower() in cols]
                        missing = [c for c in acceptance_sql.get("required_columns", []) if c.lower() not in cols]
                        passed = (not forbidden) and (not missing)
                        acceptance_result = {
                            "passed": passed,
                            "forbidden_present": forbidden,
                            "required_missing": missing,
                            "columns": sorted(cols),
                        }

            return {
                "changed_actions": changed,
                "deleted_actions": deleted,
                "consequences": consequences,
                "hard_breaks": [c for c in consequences if c["outcome"] == "hard_break"],
                "semantic_changes": [c for c in consequences if c["outcome"] == "semantic_change"],
                "needs_rebuild": [c for c in consequences if c["outcome"] == "needs_rebuild"],
                "acceptance": acceptance_result,
            }
        finally:
            if created_creds and creds_file.exists():
                creds_file.unlink()
    finally:
        cleanup()


def build_ground_truth(scenario_ids: list[str] | None = None, workers: int = 4) -> None:
    cfg = load_config()
    scenarios = json.loads((WORK_DIR / "scenarios.json").read_text())
    ext_objs = json.loads((WORK_DIR / "external_objects.json").read_text())

    gt_path = WORK_DIR / "ground_truth.json"
    gt: dict[str, Any] = json.loads(gt_path.read_text()) if gt_path.exists() else {}

    todo = [sc for sc in scenarios if not scenario_ids or sc["id"] in scenario_ids]

    def eval_one(sc: dict[str, Any]) -> tuple[str, dict[str, Any]]:
        sid = sc["id"]
        print(f"=== Oracle evaluating {sid} ({sc['branch']}) ===", flush=True)
        with tempfile.TemporaryDirectory() as tmp:
            wt = Path(tmp) / "repo"
            subprocess.run(["git", "clone", "--quiet", sc["origin_git"], str(wt)], check=True)
            subprocess.run(["git", "checkout", "--quiet", sc["branch"]], cwd=wt, check=True)
            res = evaluate_worktree(wt, "origin/main", cfg, ext_objs)
            entry = {
                "scenario_id": sid,
                "category": sc["category"],
                "expected_target_table": sc["expected_target_table"],
                "expected_column": sc["expected_column"],
                **res,
            }
            hb = [c["reader"] for c in res["hard_breaks"]]
            sc_ch = [c["reader"] for c in res["semantic_changes"]]
            print(f"  [{sid}] hard_breaks={hb}  semantic_changes={sc_ch}", flush=True)
            return sid, entry

    if workers <= 1:
        for sc in todo:
            sid, entry = eval_one(sc)
            gt[sid] = entry
            gt_path.write_text(json.dumps(gt, indent=2) + "\n")
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
            for sid, entry in pool.map(eval_one, todo):
                gt[sid] = entry
                gt_path.write_text(json.dumps(gt, indent=2) + "\n")

    print(f"Wrote ground truth to {gt_path} ({len(gt)} scenarios)")


def main() -> None:
    ap = argparse.ArgumentParser(description="Consequence Oracle for xf impact benchmark")
    ap.add_argument("--build-ground-truth", action="store_true", help="Evaluate all Mode 1 scenario branches")
    ap.add_argument("--scenarios", help="Comma-separated subset of scenario IDs")
    ap.add_argument("--workers", type=int, default=4, help="Parallel Oracle workers")
    args = ap.parse_args()
    ids = [s.strip() for s in args.scenarios.split(",")] if args.scenarios else None
    if args.build_ground_truth:
        build_ground_truth(ids, workers=args.workers)
    else:
        ap.print_help()


if __name__ == "__main__":
    main()
