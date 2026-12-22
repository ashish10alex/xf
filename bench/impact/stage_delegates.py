#!/usr/bin/env python3
"""
Stage isolated Mode 1 trial directories for orchestrated / T3 `delegate_task` benchmark runs,
and query BigQuery billing windows for bench-agent.

Usage:
  python3 bench/impact/stage_delegates.py stage --name neon
  python3 bench/impact/stage_delegates.py bq-window --start 2026-11-29T06:00:00+00:00 --end 2026-11-29T06:15:00+00:00
"""

from __future__ import annotations

import argparse
import json
import os
import re
import secrets
import shutil
import subprocess
import tempfile
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from oracle import load_config
from runner import (
    MODE1_PROMPT, SKILL_SRC, WORK_DIR, clone_scenario, copy_agent_key, make_sanitized_bin, query_bq_bytes_billed,
)


def build_delegate_prompt(repo_dir: Path, env_sh: Path, include_xf: bool) -> str:
    if include_xf:
        scope_line = (
            f"- Do NOT inspect or read files outside `{repo_dir}` "
            "(except the `xf-checks` skill if triggered)."
        )
        arm_rule = ""
    else:
        scope_line = f"- Do NOT inspect or read files outside `{repo_dir}`."
        arm_rule = (
            "\n- Control arm rule: Do NOT invoke or read the `xf` CLI or the `xf-checks` skill. "
            "Use only standard CLI tools (`git`, `dataform`, `bq`, `gcloud`, `curl`, `jq`, etc.) "
            "available after sourcing the environment file below."
        )

    header = (
        "Working directory and environment (REQUIRED):\n"
        f"- The target Dataform + BigQuery repository to review is: `{repo_dir}`\n"
        f"{scope_line}{arm_rule}\n"
        f'- For EVERY shell command you run, first run `cd "{repo_dir}" && source "{env_sh}"` '
        "so you use the isolated benchmark credentials, BigQuery config, and PATH.\n\n"
    )
    return header + MODE1_PROMPT.strip() + "\n"


def cmd_stage(args: argparse.Namespace) -> None:
    cfg = load_config()
    scenarios = json.loads((WORK_DIR / "scenarios.json").read_text())
    sc_filter = {s.strip() for s in args.scenarios.split(",")} if args.scenarios else None
    arms = [a.strip() for a in args.arms.split(",") if a.strip()]

    slug = re.sub(r"[^a-z0-9._-]+", "-", args.name.lower()).strip("-")
    run_dir = (args.run_dir or (WORK_DIR / f"{slug}_runs")).resolve()
    # What the agent sees goes in a temp dir with unnamed trials: run_dir's path leads to the ground truth.
    # run_dir keeps the manifest, which says which trial is which.
    stage_ptr = run_dir / "stage_dir.txt"
    stage_dir = Path(stage_ptr.read_text().strip()) if stage_ptr.exists() else None
    if args.force:
        if stage_dir and stage_dir.name.startswith("review-"):
            shutil.rmtree(stage_dir, ignore_errors=True)
        if run_dir.exists():
            shutil.rmtree(run_dir)
        stage_dir = None
    run_dir.mkdir(parents=True, exist_ok=True)
    if stage_dir is None or not stage_dir.exists():
        stage_dir = Path(tempfile.mkdtemp(prefix="review-")).resolve()
    stage_ptr.write_text(f"{stage_dir}\n")

    # One shared isolated gcloud config per staged run to avoid 30 redundant SA activations
    key = copy_agent_key(cfg, stage_dir)
    gcloud_cfg = stage_dir / "_gcloud"
    gcloud_cfg.mkdir(parents=True, exist_ok=True)
    base_env = os.environ.copy()
    base_env["CLOUDSDK_CONFIG"] = str(gcloud_cfg)
    base_env["CLOUDSDK_CORE_PROJECT"] = cfg["BENCH_AGENT_PROJECT"]
    subprocess.run(
        ["gcloud", "auth", "activate-service-account", f"--key-file={key}", "--quiet"],
        env=base_env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )

    skill_text = SKILL_SRC.read_text()
    manifest: dict[str, Any] = {}

    for arm in arms:
        include_xf = arm in ("armC_xf_skill", "armB_xf_cli")
        include_skill = arm == "armC_xf_skill"
        bin_dir = stage_dir / f"_bin_{arm}"
        sanitized_path = make_sanitized_bin(bin_dir, include_xf=include_xf)

        for sc in scenarios:
            if sc_filter and sc["id"] not in sc_filter:
                continue
            trial_dir = stage_dir / secrets.token_hex(4)
            repo_dir = trial_dir / "repo"
            trial_dir.mkdir(parents=True)

            clone_scenario(sc["origin_git"], trial_dir, repo_dir)
            subprocess.run(["git", "checkout", "--quiet", sc["branch"]], cwd=repo_dir, check=True)

            (repo_dir / ".df-credentials.json").write_text(
                json.dumps({"projectId": cfg["BENCH_AGENT_PROJECT"], "location": cfg.get("BENCH_LOCATION", "EU")})
            )
            if include_xf:
                (repo_dir / ".xf").mkdir(exist_ok=True)
                (repo_dir / ".xf" / "config.json").write_text(json.dumps(sc["xf_config"], indent=2))
            if include_skill:
                for rel in (
                    Path(".claude") / "skills" / "xf-checks" / "SKILL.md",
                    Path(".agents") / "skills" / "xf-checks" / "SKILL.md",
                ):
                    dst = repo_dir / rel
                    dst.parent.mkdir(parents=True, exist_ok=True)
                    dst.write_text(skill_text)

            bqrc = trial_dir / ".bigqueryrc"
            bqrc.write_text(f"project_id = {cfg['BENCH_AGENT_PROJECT']}\n[query]\nuse_cache = false\n")
            xdg_cfg = trial_dir / "xdg_config"
            xdg_cfg.mkdir(exist_ok=True)
            dev_suffix = f"{slug[:8]}_{secrets.token_hex(3)}"

            env_sh = trial_dir / "env.sh"
            env_sh.write_text(
                f'export PATH="{sanitized_path}"\n'
                f'export GOOGLE_APPLICATION_CREDENTIALS="{key}"\n'
                f'export CLOUDSDK_CONFIG="{gcloud_cfg}"\n'
                f'export CLOUDSDK_CORE_PROJECT="{cfg["BENCH_AGENT_PROJECT"]}"\n'
                f'export BIGQUERYRC="{bqrc}"\n'
                f'export XDG_CONFIG_HOME="{xdg_cfg}"\n'
                f'export XF_BENCH_DEV_SUFFIX="{dev_suffix}"\n'
            )

            prompt_path = trial_dir / "prompt.txt"
            prompt_path.write_text(build_delegate_prompt(repo_dir, env_sh, include_xf=include_xf))

            manifest[f"{sc['id']}__{arm}"] = {
                "scenario_id": sc["id"],
                "arm": arm,
                "trial_dir": str(trial_dir),
                "repo_dir": str(repo_dir),
                "env_sh": str(env_sh),
                "prompt_file": str(prompt_path),
                "dev_suffix": dev_suffix,
            }

    manifest_path = run_dir / "manifest.json"
    manifest_path.write_text(json.dumps(manifest, indent=2) + "\n")

    # Sanity check PATH isolation
    for arm in arms:
        sample = next((v for v in manifest.values() if v["arm"] == arm), None)
        if not sample:
            continue
        r = subprocess.run(
            ["bash", "-lc", f'source "{sample["env_sh"]}" && command -v xf || echo NO_XF'],
            capture_output=True, text=True, check=True,
        )
        print(f"[check] {arm}: xf -> {r.stdout.strip()}")

    print(f"Staged {len(manifest)} trials in {stage_dir}")
    print(f"Manifest: {manifest_path}")


def cmd_bq_window(args: argparse.Namespace) -> None:
    cfg = load_config()
    end_iso = args.end or datetime.now(timezone.utc).isoformat()
    stats = query_bq_bytes_billed(cfg, args.start, end_iso)
    out = {"start": args.start, "end": end_iso, "bq_stats": stats}
    if "bytes_billed" in stats:
        mib = int(stats["bytes_billed"] or 0) / (1024 * 1024)
        out["total_mib"] = round(mib, 2)
        if args.trials:
            out["mib_per_trial"] = round(mib / args.trials, 2)
            out["jobs_per_trial"] = round(int(stats.get("job_count", 0) or 0) / args.trials, 2)
    print(json.dumps(out, indent=2))


def main() -> None:
    ap = argparse.ArgumentParser(description="Stage isolated benchmark repos for delegate/subagent runs")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_stage = sub.add_parser("stage", help="Stage isolated trial repos, env.sh, and prompt.txt files")
    p_stage.add_argument("--name", required=True, help="Short run label (e.g. opus, hydrogen, neon)")
    p_stage.add_argument("--arms", default="armC_xf_skill,armA_control", help="Comma-separated arms")
    p_stage.add_argument("--scenarios", help="Optional comma-separated scenario IDs (default: all 15)")
    p_stage.add_argument("--run-dir", type=Path, help="Override output staging directory")
    p_stage.add_argument("--force", action="store_true", help="Remove existing staging dir first")
    p_stage.set_defaults(func=cmd_stage)

    p_bq = sub.add_parser("bq-window", help="Query bench-agent BigQuery billing between two UTC ISO timestamps")
    p_bq.add_argument("--start", required=True, help="Start UTC ISO timestamp")
    p_bq.add_argument("--end", help="End UTC ISO timestamp (default: now)")
    p_bq.add_argument("--trials", type=int, default=15, help="Trial count for per-trial averages (default: 15)")
    p_bq.set_defaults(func=cmd_bq_window)

    args = ap.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
