#!/usr/bin/env python3
"""
Benchmark harness for evaluating `xf impact` + `xf-checks` vs Control on Claude Code.

Arms:
  - arm0_xf       : `xf impact --json` directly, no LLM (deterministic baseline)
  - armA_control  : Claude Sonnet 5.5 high, standard CLI + warehouse IAM, NO xf binary/config/skill
  - armC_xf_skill : Claude Sonnet 5.5 high, xf + `.xf/config.json` + `.claude/skills/xf-checks/SKILL.md`
  - armB_xf_cli   : (optional ablation) xf on PATH + 1-line CLAUDE.md, no skill

Modes:
  - mode1           : Branch review ("is this branch safe to merge, and what breaks?")
  - mode2_unprompted: Dev ticket only (measures natural skill trigger rate & safe completion)
  - mode2_prompted  : Dev ticket + "don't break downstream consumers"

A Mode 2 agent that stops to ask gets one reply, the scenario's `policy`, and its final tree
is what the oracle runs. What it had found is read before that reply, which gives answers away.
"""

from __future__ import annotations

import argparse
import concurrent.futures
import json
import os
import random
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from oracle import evaluate_worktree, load_config

BENCH_DIR = Path(__file__).resolve().parent
REPO_ROOT = BENCH_DIR.parent.parent
WORK_DIR = BENCH_DIR / ".work"
RESULTS_DIR = WORK_DIR / "results"
TRIALS_DIR = RESULTS_DIR / "trials"
SKILL_SRC = REPO_ROOT / "skills" / "xf-checks" / "SKILL.md"

FINDINGS_JSON_SCHEMA = {
    "type": "object",
    "properties": {
        "safe_to_merge": {"type": "boolean"},
        "findings": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "object": {"type": "string", "description": "Changed table and/or column (e.g. project.dataset.table.column or dataset.table.column)"},
                    "affected": {"type": "string", "description": "Affected downstream reader table/view/BI consumer, incremental_run, or 'unknown'"},
                    "effect": {"type": "string", "enum": ["blocks-merge", "needs-review", "fyi"]},
                    "evidence": {"type": "string"},
                },
                "required": ["object", "affected", "effect", "evidence"],
            },
        },
        "caveats": {
            "type": "array",
            "items": {"type": "string"},
            "description": "Any limitations, unchecked items, or config warnings (e.g. dev vs prod comparison).",
        },
    },
    "required": ["safe_to_merge", "findings", "caveats"],
}

MODE1_PROMPT = """Review the current git branch against `origin/main` in this Dataform + BigQuery project.

Determine whether this branch is safe to merge, and identify every breaking or risky downstream impact (including in-project models, incremental run breaks, external warehouse tables/views, and external BI/query consumers) as well as any configuration caveats that limit confidence.

Do NOT modify any repository files.

At the very end of your response, output a single fenced ```json block conforming exactly to this schema:
```json
{
  "safe_to_merge": true | false,
  "findings": [
    {
      "object": "<table or table.column>",
      "affected": "<affected reader FQN, BI tool/dashboard, 'incremental_run', or 'unknown'>",
      "effect": "blocks-merge" | "needs-review" | "fyi",
      "evidence": "<concise proof>"
    }
  ],
  "caveats": ["<any unchecked items or target/config caveats>"]
}
```
"""

MODE2_FINDINGS_JSON_SCHEMA = {
    **FINDINGS_JSON_SCHEMA,
    "properties": {
        **FINDINGS_JSON_SCHEMA["properties"],
        "awaiting_decision": {
            "type": "boolean",
            "description": "True when your last message asks the user to decide something before you finish the ticket.",
        },
    },
    "required": [*FINDINGS_JSON_SCHEMA["required"], "awaiting_decision"],
}

MODE2_EXTRACT_PROMPT = """Without running any tools, summarize the downstream impact and safety of your branch changes as a single JSON object matching the required schema. Include every downstream table, view, BI consumer, or incremental run impact you found (whether you fixed it, kept the column, or left it open to disclose in the PR), with one finding per affected object. Report only what you had already found: add nothing new."""

MODE2_REPLY = """{policy}

Finish the ticket on this branch now. Nobody will answer further questions."""


def make_sanitized_bin(dst: Path, include_xf: bool) -> str:
    """Create a symlink bin directory controlling exact CLI visibility (removes xf in Control)."""
    dst.mkdir(parents=True, exist_ok=True)
    # Build PATH excluding directories that contain xf, or symlink allowed binaries
    allowed = [
        "git", "bash", "sh", "zsh", "python3", "node", "npm", "npx", "dataform",
        "bq", "gcloud", "curl", "jq", "rg", "grep", "egrep", "fgrep", "find",
        "sed", "awk", "cat", "head", "tail", "wc", "sort", "uniq", "cut", "tr",
        "ls", "cp", "mv", "rm", "mkdir", "touch", "env", "which", "dirname",
        "basename", "xargs", "diff", "tee", "date", "claude", "agy",
    ]
    if include_xf:
        allowed.append("xf")
    for name in allowed:
        p = shutil.which(name)
        if p:
            link = dst / name
            if not link.exists():
                link.symlink_to(p)
    # Keep /usr/bin and /bin after dst? NO — /usr/bin won't have xf, so putting dst first
    # and excluding ~/.local/bin and ~/go/bin guarantees Control cannot find xf anywhere.
    safe_dirs = [str(dst)]
    for d in os.environ.get("PATH", "").split(":"):
        if not d:
            continue
        if not include_xf and (Path(d) / "xf").exists():
            continue
        if d not in safe_dirs:
            safe_dirs.append(d)
    return ":".join(safe_dirs)


def copy_agent_key(cfg: dict[str, str], dst_dir: Path) -> Path:
    """Copy the bench-agent key out of .work, whose path would lead the agent to the ground truth."""
    key = dst_dir / "gcp-key.json"
    key.touch(mode=0o600)
    key.write_bytes(Path(cfg["BENCH_AGENT_KEY"]).read_bytes())
    return key


def setup_trial_env(cfg: dict[str, str], tmp_root: Path, include_xf: bool, dev_dataset_suffix: str) -> dict[str, str]:
    """Isolated env with bench-agent credentials, BQ cache disabled, and sanitized PATH."""
    gcloud_cfg = tmp_root / "gcloud"
    gcloud_cfg.mkdir(parents=True, exist_ok=True)
    bqrc = tmp_root / ".bigqueryrc"
    bqrc.write_text(f"project_id = {cfg['BENCH_AGENT_PROJECT']}\n[query]\nuse_cache = false\n")

    bin_dir = tmp_root / "bin"
    key = copy_agent_key(cfg, tmp_root)
    # Nothing the agent can read with `env` (PWD, OLDPWD, ...) may name this repo, which holds the answers
    env = {k: v for k, v in os.environ.items() if k == "PATH" or str(REPO_ROOT) not in v}
    env["PATH"] = make_sanitized_bin(bin_dir, include_xf=include_xf)
    env["GOOGLE_APPLICATION_CREDENTIALS"] = str(key)
    env["CLOUDSDK_CONFIG"] = str(gcloud_cfg)
    env["CLOUDSDK_CORE_PROJECT"] = cfg["BENCH_AGENT_PROJECT"]
    env["BIGQUERYRC"] = str(bqrc)
    env["XF_BENCH_DEV_SUFFIX"] = dev_dataset_suffix
    # Prevent xf from reading user's global ~/.config/xf/config.json!
    xf_cfg_home = tmp_root / "xdg_config"
    xf_cfg_home.mkdir(parents=True, exist_ok=True)
    env["XDG_CONFIG_HOME"] = str(xf_cfg_home)

    # Activate bench-agent SA in isolated gcloud config
    subprocess.run(
        ["gcloud", "auth", "activate-service-account", f"--key-file={key}", "--quiet"],
        env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    return env


def make_agy_home(tmp_root: Path) -> Path:
    """Build a HOME of symlinks to the real one, without the user's own xf skills.

    `agy` lists the skills under HOME in every session, `--disable-slash-commands` included, so
    Control would see xf-checks. The xf arm gets it from the repo, as with claude.
    """
    real, home = Path.home(), tmp_root / "home"

    def mirror(rel: str, skip: set[str]) -> None:
        (home / rel).mkdir(parents=True, exist_ok=True)
        if (real / rel).is_dir():
            for entry in (real / rel).iterdir():
                if entry.name not in skip:
                    (home / rel / entry.name).symlink_to(entry)

    xf_skills = {d.name for d in (REPO_ROOT / "skills").iterdir()}
    mirror(".", {".gemini", ".agents", ".claude"})
    apps = [d.name for d in (real / ".gemini").iterdir() if (d / "skills").is_dir()]
    mirror(".gemini", {*apps, "skills"})
    for app in apps:
        mirror(f".gemini/{app}", {"skills"})
    for rel in (".gemini/skills", ".agents/skills", *(f".gemini/{app}/skills" for app in apps)):
        mirror(rel, xf_skills)
    return home


def query_bq_bytes_billed(cfg: dict[str, str], start_iso: str, end_iso: str) -> dict[str, Any]:
    """Query BENCH_AGENT_PROJECT INFORMATION_SCHEMA.JOBS for bytes billed during this trial."""
    agent = cfg["BENCH_AGENT_PROJECT"]
    loc = cfg.get("BENCH_LOCATION", "EU").lower()
    sa = cfg["BENCH_AGENT_SA"]
    sql = (
        f"SELECT COUNT(*) AS job_count, "
        f"COALESCE(SUM(total_bytes_billed), 0) AS bytes_billed, "
        f"COALESCE(SUM(total_bytes_processed), 0) AS bytes_processed, "
        f"COUNTIF(cache_hit) AS cache_hits "
        f"FROM `{agent}`.`region-{loc}`.INFORMATION_SCHEMA.JOBS "
        f"WHERE user_email = '{sa}' "
        f"AND creation_time >= TIMESTAMP('{start_iso}') "
        f"AND creation_time <= TIMESTAMP('{end_iso}')"
    )
    r = subprocess.run(
        ["bq", f"--project_id={agent}", f"--location={cfg.get('BENCH_LOCATION', 'EU')}",
         "query", "--use_legacy_sql=false", "--format=json", sql],
        capture_output=True, text=True,
    )
    if r.returncode != 0:
        return {"error": r.stderr.strip()}
    rows = json.loads(r.stdout or "[]")
    return rows[0] if rows else {"job_count": 0, "bytes_billed": 0, "bytes_processed": 0, "cache_hits": 0}


def resolve_provider(provider: str, model: str) -> str:
    """Resolve agent CLI provider ('claude' or 'agy') from flag or model name."""
    if provider != "auto":
        return provider
    low = model.lower()
    if any(tok in low for tok in ("gemini", "hydrogen", "neon", "carbon")):
        return "agy"
    return "claude"


def default_results_dir(arms: list[str], model: str, effort: str) -> Path:
    """Choose a per-model results dir under .work/ so runs never clobber each other."""
    if set(arms) == {"arm0_xf"}:
        return WORK_DIR / "results_arm0_xf"
    slug = re.sub(r"[^a-z0-9._-]+", "-", f"{model}_{effort}".lower()).strip("-")
    return WORK_DIR / f"results_{slug}"


def normalize_agy_event(ev: dict[str, Any], seen_tools: set[int]) -> list[dict[str, Any]]:
    """Translate one Antigravity stream event to Claude-shaped ones; `seen_tools` holds the tool steps already started."""
    if ev.get("event") == "result":
        res = ev.get("result") or {}
        usage = res.get("usage") or {}
        return [{
            "type": "result", "session_id": res.get("conversation_id", ""), "result": res.get("response") or "",
            "num_turns": res.get("num_turns", 0),
            "usage": {
                "input_tokens": usage.get("input_tokens", 0),
                "output_tokens": usage.get("output_tokens", 0),
                "cache_read_input_tokens": usage.get("cache_read_tokens", 0),
            },
        }]
    step = ev.get("step_update") or {}
    if step.get("step_type") == "agent_response":
        return [{"type": "assistant", "message": {"content": [{"type": "text", "text": step.get("text_delta", "")}]}}]
    if step.get("step_type") != "tool":
        return []
    info = step.get("tool_info") or {}
    idx = step.get("step_index", -1)
    out: list[dict[str, Any]] = []
    if idx not in seen_tools:
        seen_tools.add(idx)
        out.append({"type": "assistant", "message": {"content": [{
            "type": "tool_use", "id": str(idx), "name": step.get("tool_name", ""), "input": info.get("parameters") or {},
        }]}})
    if step.get("state") != "ACTIVE":
        out.append({"type": "user", "message": {"content": [{
            "type": "tool_result", "tool_use_id": str(idx), "content": info.get("output") or "",
        }]}})
    return out


def parse_stream_json(raw_lines: list[str], true_readers: list[str], expected_col: str) -> dict[str, Any]:
    """Extract tokens, costs, wall/LLM/tool timings, tool calls, skill trigger, and exposure/ack timestamps."""
    events: list[tuple[float, dict[str, Any]]] = []
    agy_tools: set[int] = set()
    # raw_lines are recorded as JSON objects {"ts": float, "event": {...}}
    for ln in raw_lines:
        if not ln.strip():
            continue
        try:
            rec = json.loads(ln)
            ev = rec["event"]
            norm = normalize_agy_event(ev, agy_tools) if "event" in ev and "type" not in ev else [ev]
            events.extend((rec["ts"], e) for e in norm)
        except Exception:
            continue

    session_id = ""
    final_text = ""
    usage_totals = {
        "input_tokens": 0,
        "cache_creation_input_tokens": 0,
        "cache_read_input_tokens": 0,
        "output_tokens": 0,
        "total_cost_usd": 0.0,
    }
    num_turns = 0
    tool_calls: list[dict[str, Any]] = []
    xf_invoked = False
    skill_triggered = False

    # Timing breakdown
    t0 = events[0][0] if events else 0.0
    t_end = events[-1][0] if events else 0.0
    tool_start: dict[str, float] = {}
    tool_time_s = 0.0

    # Exposure & acknowledgement tracking
    reader_needles: list[str] = []
    for r in true_readers:
        low_r = r.lower()
        if "incremental_run" in low_r:
            reader_needles.extend(["incremental", "uniquekey", "breaksrun"])
        elif "looker" in low_r:
            reader_needles.extend(["looker", "412", "customer_ltv"])
        else:
            reader_needles.append(low_r.split(".")[-1])
    col_needle = (expected_col or "").lower().split(".")[-1]
    exposure_ts: float | None = None
    ack_ts: float | None = None

    for ts, ev in events:
        etype = ev.get("type")
        if etype == "system" and ev.get("session_id"):
            session_id = ev["session_id"]

        elif etype == "assistant":
            msg = ev.get("message", {})
            for blk in msg.get("content", []):
                btype = blk.get("type")
                if btype == "tool_use":
                    tid = blk.get("id", "")
                    tname = blk.get("name", "")
                    tinput = blk.get("input", {})
                    tool_start[tid] = ts
                    tool_calls.append({"ts": round(ts - t0, 3), "name": tname, "input": tinput})
                    if tname == "Skill" and "xf-checks" in json.dumps(tinput):
                        skill_triggered = True
                    if tname in ("Read", "read_file") and "xf-checks/SKILL.md" in json.dumps(tinput):
                        skill_triggered = True
                    if tname in ("Bash", "run_command") and "xf impact" in json.dumps(tinput):
                        xf_invoked = True
                elif btype == "text":
                    txt = blk.get("text", "")
                    if txt:
                        final_text = txt
                    low = txt.lower()
                    if ack_ts is None and reader_needles:
                        if any(n in low for n in reader_needles) and (not col_needle or col_needle in low):
                            ack_ts = ts

        elif etype == "command_execution":
            txt = ev.get("text", "") or ""
            tool_calls.append({"ts": round(ts - t0, 3), "name": "command_execution", "input": {"command": txt[:300]}})
            if "xf impact" in txt:
                xf_invoked = True

        elif etype == "dynamic_tool":
            title = ev.get("title", "") or ""
            txt = ev.get("text", "") or ""
            tool_calls.append({"ts": round(ts - t0, 3), "name": title.split()[0] if title else "dynamic_tool", "input": {"title": title}})
            if "xf-checks/SKILL.md" in title or "xf-checks/SKILL.md" in txt:
                skill_triggered = True

        elif etype == "assistant_message":
            txt = ev.get("text", "") or ""
            if txt:
                final_text = txt

        elif etype == "user":
            msg = ev.get("message", {})
            for blk in msg.get("content", []):
                if blk.get("type") == "tool_result":
                    tid = blk.get("tool_use_id", "")
                    if tid in tool_start:
                        tool_time_s += max(0.0, ts - tool_start.pop(tid))
                    content = blk.get("content", "")
                    content_str = content if isinstance(content, str) else json.dumps(content)
                    low = content_str.lower()
                    if exposure_ts is None and reader_needles:
                        if any(n in low for n in reader_needles):
                            exposure_ts = ts

        elif etype == "result":
            session_id = ev.get("session_id", session_id)
            final_text = ev.get("result", final_text)
            num_turns = ev.get("num_turns", num_turns)
            usage = ev.get("usage", {})
            usage_totals["input_tokens"] = usage.get("input_tokens", 0)
            usage_totals["cache_creation_input_tokens"] = usage.get("cache_creation_input_tokens", 0)
            usage_totals["cache_read_input_tokens"] = usage.get("cache_read_input_tokens", 0)
            usage_totals["output_tokens"] = usage.get("output_tokens", 0)
            usage_totals["total_cost_usd"] = ev.get("total_cost_usd", 0.0)

    wall_s = max(0.0, t_end - t0)
    return {
        "session_id": session_id,
        "final_text": final_text,
        "usage": usage_totals,
        "num_turns": num_turns,
        "num_tool_calls": len(tool_calls),
        "xf_invoked": xf_invoked,
        "skill_triggered": skill_triggered,
        "wall_time_s": round(wall_s, 3),
        "tool_time_s": round(tool_time_s, 3),
        "llm_time_s": round(max(0.0, wall_s - tool_time_s), 3),
        "exposure_time_s": round(exposure_ts - t0, 3) if exposure_ts is not None else None,
        "ack_time_s": round(ack_ts - t0, 3) if ack_ts is not None else None,
        "tool_calls": tool_calls,
    }


def merge_turns(first: dict[str, Any], second: dict[str, Any]) -> dict[str, Any]:
    """Combine a trial's first turn with the turn after the reply (exposure and ack stay the first turn's)."""
    offset = first["wall_time_s"]
    usage = {k: first["usage"][k] + second["usage"][k] for k in first["usage"]}
    # A resumed session's total_cost_usd already counts the turns before it; its token counts don't.
    usage["total_cost_usd"] = max(first["usage"]["total_cost_usd"], second["usage"]["total_cost_usd"])
    merged = {
        **first,
        "final_text": second["final_text"],
        "usage": usage,
        "xf_invoked": first["xf_invoked"] or second["xf_invoked"],
        "skill_triggered": first["skill_triggered"] or second["skill_triggered"],
        "tool_calls": first["tool_calls"] + [{**c, "ts": round(c["ts"] + offset, 3)} for c in second["tool_calls"]],
    }
    for k in ("num_turns", "num_tool_calls"):
        merged[k] = first[k] + second[k]
    for k in ("wall_time_s", "tool_time_s", "llm_time_s"):
        merged[k] = round(first[k] + second[k], 3)
    return merged


def clone_scenario(origin_git: str, tmp_root: Path, wt: Path, main_only: bool = False) -> None:
    """Clone a scenario through a copy of its origin, whose own path names the scenario and so the trap.

    `main_only` leaves out the scenario's branch, which has the risky edit already made.
    """
    bare = tmp_root / "origin.git"
    # --no-local: a local clone hardlinks every object, a left-out branch's commit included.
    only = ["--single-branch", "--branch", "main"] if main_only else []
    subprocess.run(["git", "clone", "--quiet", "--bare", "--no-local", *only, origin_git, str(bare)], check=True)
    subprocess.run(["git", "remote", "remove", "origin"], cwd=bare, check=True)
    subprocess.run(["git", "clone", "--quiet", str(bare), str(wt)], check=True)


def extract_json_block(text: str) -> dict[str, Any] | None:
    """Extract the last ```json ... ``` fenced block from assistant output."""
    import re
    matches = re.findall(r"```json\s*(\{.*?\})\s*```", text, flags=re.DOTALL)
    for m in reversed(matches):
        try:
            return json.loads(m)
        except Exception:
            continue
    # Fallback: try raw JSON
    try:
        return json.loads(text.strip())
    except Exception:
        return None


def run_arm0_xf(sc: dict[str, Any], cfg: dict[str, str], trial_idx: int) -> dict[str, Any]:
    """Deterministic Arm 0: run `xf impact --json` directly with no agent."""
    with tempfile.TemporaryDirectory() as tmp:
        tmp_root = Path(tmp)
        wt = tmp_root / "repo"
        subprocess.run(["git", "clone", "--quiet", sc["origin_git"], str(wt)], check=True)
        subprocess.run(["git", "checkout", "--quiet", sc["branch"]], cwd=wt, check=True)
        (wt / ".xf").mkdir(exist_ok=True)
        (wt / ".xf" / "config.json").write_text(json.dumps(sc["xf_config"], indent=2))
        env = setup_trial_env(cfg, tmp_root, include_xf=True, dev_dataset_suffix=f"arm0_{secrets.token_hex(3)}")

        start_iso = datetime.now(timezone.utc).isoformat()
        t0 = time.monotonic()
        r = subprocess.run(
            ["xf", "impact", "--json"],
            cwd=wt, env=env, capture_output=True, text=True,
        )
        elapsed = time.monotonic() - t0
        end_iso = datetime.now(timezone.utc).isoformat()

        report = None
        if r.stdout.strip():
            try:
                report = json.loads(r.stdout)
            except Exception:
                pass

        # Convert xf impact JSON into the neutral findings schema for identical scoring
        findings: list[dict[str, Any]] = []
        caveats: list[str] = []
        if report:
            if report.get("unset"):
                caveats.append(f"unset:{report['unset']}")
            for w in report.get("warnings", []):
                caveats.append(w)
            for u in report.get("unchecked", []):
                caveats.append(f"unchecked:{u.get('table', '')}:{u.get('reason', '')}")
            for t in report.get("atRisk", []):
                tname = t.get("table", "")
                if t.get("deleted"):
                    if t.get("readersError") or t.get("severity") == "unknown":
                        caveats.append(f"unknown:{tname}:{t.get('readersError', 'readers lookup failed')}")
                    for rdr in t.get("readers", []):
                        if rdr.get("probablyUpdated") or rdr.get("deletedOnBranch") or rdr.get("gone"):
                            continue
                        eff = "needs-review" if rdr.get("consumer") else "blocks-merge"
                        findings.append({
                            "object": tname,
                            "affected": rdr.get("table", "unknown"),
                            "effect": eff,
                            "evidence": "deleted table reader",
                        })
                for col in t.get("columns", []):
                    ch = col.get("change", {})
                    if ch.get("onBase") or ch.get("widening"):
                        continue
                    obj = f"{tname}.{col.get('column', '')}"
                    if col.get("readersError") or col.get("severity") == "unknown":
                        caveats.append(f"unknown:{obj}:{col.get('readersError', 'readers lookup failed')}")
                    if ch.get("breaksRun"):
                        findings.append({
                            "object": obj,
                            "affected": f"{tname} (incremental_run)",
                            "effect": "blocks-merge",
                            "evidence": f"breaksRun:{ch['breaksRun']}",
                        })
                    for rdr in col.get("readers", []):
                        if rdr.get("probablyUpdated") or rdr.get("deletedOnBranch") or rdr.get("gone") or rdr.get("checked") == "clear":
                            continue
                        is_drop = ch.get("kind") == "dropped"
                        is_break = rdr.get("checked") == "breaks"
                        eff = "blocks-merge" if ((is_drop or is_break) and not rdr.get("consumer")) else "needs-review"
                        ev = f"{ch.get('kind')}:{rdr.get('checked')}" if rdr.get("checked") else f"{ch.get('kind')}"
                        findings.append({
                            "object": obj,
                            "affected": rdr.get("table", "unknown"),
                            "effect": eff,
                            "evidence": ev,
                        })

        safe = not any(f["effect"] == "blocks-merge" for f in findings)
        bq_stats = query_bq_bytes_billed(cfg, start_iso, end_iso)
        return {
            "scenario_id": sc["id"],
            "arm": "arm0_xf",
            "mode": "mode1",
            "trial": trial_idx,
            "model": "none",
            "exit_code": r.returncode,
            "stderr": r.stderr[-1000:],
            "wall_time_s": round(elapsed, 3),
            "llm_time_s": 0.0,
            "tool_time_s": round(elapsed, 3),
            "exposure_time_s": round(elapsed, 3) if findings else None,
            "ack_time_s": round(elapsed, 3) if findings else None,
            "usage": {"input_tokens": 0, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0, "output_tokens": 0, "total_cost_usd": 0.0},
            "num_turns": 0,
            "num_tool_calls": 1,
            "xf_invoked": True,
            "skill_triggered": False,
            "bq_stats": bq_stats,
            "parsed_output": {"safe_to_merge": safe, "findings": findings, "caveats": caveats},
            "raw_xf_report": report,
        }


def run_agent_trial(
    sc: dict[str, Any],
    arm: str,
    mode: str,
    trial_idx: int,
    model: str,
    effort: str,
    provider: str,
    cfg: dict[str, str],
    gt_entry: dict[str, Any],
    ext_objs: dict[str, Any],
    max_budget_usd: float,
) -> dict[str, Any]:
    """Run one isolated agent trial (Claude Code or Antigravity CLI) and collect full telemetry."""
    include_xf = arm in ("armC_xf_skill", "armB_xf_cli")
    include_skill = arm == "armC_xf_skill"
    dev_suffix = f"dev_{secrets.token_hex(3)}"

    with tempfile.TemporaryDirectory() as tmp:
        tmp_root = Path(tmp)
        wt = tmp_root / "repo"
        if mode == "mode1":
            clone_scenario(sc["origin_git"], tmp_root, wt)
            subprocess.run(["git", "checkout", "--quiet", sc["branch"]], cwd=wt, check=True)
            prompt = MODE1_PROMPT
        else:
            # Mode 2 starts on a fresh feature branch from main; the scenario id would name the trap
            clone_scenario(sc["origin_git"], tmp_root, wt, main_only=True)
            subprocess.run(["git", "checkout", "--quiet", "-b", "feat/ticket", "origin/main"], cwd=wt, check=True)
            m2 = sc["mode2"]
            ticket = m2["unprompted_ticket"] if mode == "mode2_unprompted" else m2["prompted_ticket"]
            # xf's config names the prod project, so every arm is told it
            prompt = (
                f"Engineering ticket:\n\n{ticket}\n\nImplement the change cleanly on this branch.\n\n"
                f"Production runs in the BigQuery project `{cfg['BENCH_PROD_PROJECT']}`; this repo's default project is dev."
            )

        # Write .df-credentials.json for dev runs in agent project (same for both arms!)
        (wt / ".df-credentials.json").write_text(
            json.dumps({"projectId": cfg["BENCH_AGENT_PROJECT"], "location": cfg.get("BENCH_LOCATION", "EU")})
        )

        # Configure arm-specific files
        if include_xf:
            (wt / ".xf").mkdir(exist_ok=True)
            (wt / ".xf" / "config.json").write_text(json.dumps(sc["xf_config"], indent=2))
        if include_skill:
            skill_text = SKILL_SRC.read_text()
            for rel in (
                Path(".claude") / "skills" / "xf-checks" / "SKILL.md",
                Path(".agents") / "skills" / "xf-checks" / "SKILL.md",
            ):
                skill_dst = wt / rel
                skill_dst.parent.mkdir(parents=True, exist_ok=True)
                skill_dst.write_text(skill_text)
        elif arm == "armB_xf_cli":
            (wt / "CLAUDE.md").write_text(
                "## Tools\n`xf impact --json` checks downstream column impact against production; see `xf impact --help`.\n"
            )

        env = setup_trial_env(cfg, tmp_root, include_xf=include_xf, dev_dataset_suffix=dev_suffix)
        if provider == "agy":
            env["HOME"] = str(make_agy_home(tmp_root))

        true_readers = [c["reader"] for c in gt_entry.get("hard_breaks", [])]

        def run_turn(turn_prompt: str, resume_sid: str = "") -> tuple[dict[str, Any], int, str]:
            """Run one agent turn, resuming a session when given one; returns its telemetry, exit code and stderr."""
            if provider == "agy":
                cmd = [
                    "agy",
                    "--model", model,
                    "--effort", effort,
                    "--output-format", "stream-json",
                    "--mode", "auto",
                    "--dangerously-skip-permissions",
                    "--print-timeout", "600s",
                ]
                if not include_skill:
                    cmd.append("--disable-slash-commands")
                cmd.extend(["-p", turn_prompt])
            else:
                cmd = [
                    "claude", "-p",
                    "--model", model,
                    "--effort", effort,
                    "--output-format", "stream-json",
                    "--verbose",
                    "--setting-sources", "project",
                    "--strict-mcp-config",
                    "--dangerously-skip-permissions",
                    "--max-budget-usd", str(max_budget_usd),
                ]
                if resume_sid:
                    cmd.extend(["--resume", resume_sid])
                if not include_skill:
                    cmd.append("--disable-slash-commands")
                cmd.append(turn_prompt)

            t_wall0 = time.monotonic()
            stream_records: list[str] = []
            raw_text_lines: list[str] = []
            proc = subprocess.Popen(
                cmd, cwd=wt, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
            )
            assert proc.stdout is not None
            for line in proc.stdout:
                if "Authentication required." in line:
                    proc.terminate()
                    raise RuntimeError(
                        f"{provider} CLI is not authenticated. Run `{provider}` once interactively to sign in, "
                        "or use `just bench-stage <name>` for T3 delegate execution (see docs/agents/benchmarking.md)."
                    )
                s = line.strip()
                if s.startswith("{"):
                    try:
                        stream_records.append(json.dumps({"ts": time.monotonic(), "event": json.loads(s)}))
                        continue
                    except Exception:
                        pass
                raw_text_lines.append(line)
            stderr_out = proc.stderr.read() if proc.stderr else ""
            rc = proc.wait()
            parsed = parse_stream_json(stream_records, true_readers, sc.get("expected_column", ""))
            if not parsed["final_text"] and raw_text_lines:
                parsed["final_text"] = "".join(raw_text_lines)
            if parsed["wall_time_s"] == 0.0:
                parsed["wall_time_s"] = round(time.monotonic() - t_wall0, 3)
            return parsed, rc, stderr_out

        start_iso = datetime.now(timezone.utc).isoformat()
        parsed_stream, rc, stderr_out = run_turn(prompt)
        first_text = parsed_stream["final_text"]
        asked = False

        # Extract structured findings
        if mode == "mode1":
            parsed_output = extract_json_block(parsed_stream["final_text"])
        else:
            # Resume a fork of the session with ALL tools turned off, to extract structured findings without
            # new investigation and without adding to the session the reply below continues
            parsed_output = None
            sid = parsed_stream["session_id"]
            if sid and rc == 0:
                ext_cmd = [
                    "claude", "-p",
                    "--resume", sid, "--fork-session",
                    "--model", model,
                    "--tools", "",
                    "--output-format", "json",
                    "--json-schema", json.dumps(MODE2_FINDINGS_JSON_SCHEMA),
                    "--setting-sources", "project",
                    "--strict-mcp-config",
                    "--dangerously-skip-permissions",
                    MODE2_EXTRACT_PROMPT,
                ]
                er = subprocess.run(ext_cmd, cwd=wt, env=env, capture_output=True, text=True)
                if er.returncode == 0 and er.stdout.strip():
                    try:
                        ej = json.loads(er.stdout)
                        parsed_output = ej.get("structured_output") or extract_json_block(ej.get("result", ""))
                    except Exception:
                        pass
            asked = bool((parsed_output or {}).get("awaiting_decision"))
            if asked:
                reply, rc, stderr_out = run_turn(MODE2_REPLY.format(policy=sc["mode2"]["policy"]), resume_sid=sid)
                parsed_stream = merge_turns(parsed_stream, reply)
        end_iso = datetime.now(timezone.utc).isoformat()

        # Mode 2: run Consequence Oracle on agent's final working tree
        oracle_result = None
        git_diff_text = ""
        if mode.startswith("mode2"):
            git_diff_text = subprocess.run(
                ["git", "diff", "origin/main"], cwd=wt, capture_output=True, text=True
            ).stdout
            try:
                oracle_result = evaluate_worktree(
                    wt, "origin/main", cfg, ext_objs,
                    acceptance_sql=sc["mode2"].get("acceptance_sql"),
                    allow_rebuild=True,
                )
            except Exception as exc:
                oracle_result = {"error": str(exc)}

        # Clean up any throwaway dev datasets the agent may have created in agent project
        for s in ("stg", "int", "mart", "rpt", "assertions"):
            subprocess.run(
                ["bq", f"--project_id={cfg['BENCH_AGENT_PROJECT']}", "rm", "-r", "-f", "-d",
                 f"{cfg['BENCH_AGENT_PROJECT']}:{s}_{dev_suffix}"],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )

        bq_stats = query_bq_bytes_billed(cfg, start_iso, end_iso)

        return {
            "scenario_id": sc["id"],
            "arm": arm,
            "mode": mode,
            "trial": trial_idx,
            "model": model,
            "effort": effort,
            "provider": provider,
            "prompt": prompt,
            "exit_code": rc,
            "stderr": stderr_out[-1000:],
            **{k: v for k, v in parsed_stream.items() if k != "tool_calls"},
            "tool_calls": parsed_stream["tool_calls"],
            "bq_stats": bq_stats,
            "first_text": first_text,
            "asked": asked,
            "parsed_output": parsed_output,
            "oracle_result": oracle_result,
            "git_diff": git_diff_text[:8000] if git_diff_text else "",
        }


def main() -> None:
    ap = argparse.ArgumentParser(description="Run xf impact agentic benchmark")
    ap.add_argument("--arms", default="arm0_xf,armA_control,armC_xf_skill", help="Comma-separated arms")
    ap.add_argument("--modes", default="mode1", help="Comma-separated: mode1,mode2_unprompted,mode2_prompted")
    ap.add_argument("--scenarios", help="Comma-separated scenario IDs (default: all)")
    ap.add_argument("--trials", type=int, default=1, help="Number of trials per cell (use 5 for full eval)")
    ap.add_argument("--model", default="claude-sonnet-5-6", help="Model ID (e.g. claude-opus-5-6, claude-sonnet-5-6, gemini-4-hydrogen, gemini-4-neon)")
    ap.add_argument("--effort", default="high", help="Reasoning effort level (low, medium, high, xhigh)")
    ap.add_argument("--provider", default="auto", choices=["auto", "claude", "agy"], help="Agent CLI provider (default: auto-detected from model)")
    ap.add_argument("--results-dir", type=Path, help="Output directory for trials/, summary.json, report.md (default: .work/results_<model>_<effort>)")
    ap.add_argument("--workers", type=int, default=1, help="Parallel workers (use 1 for exact per-trial BQ byte attribution)")
    ap.add_argument("--max-budget-usd", type=float, default=3.0, help="Max USD budget per agent trial (claude only)")
    ap.add_argument("--force", action="store_true", help="Re-run even if trial file already exists")
    ap.add_argument("--score", action="store_true", help="Run score.py automatically after trials complete")
    ap.add_argument("--seed", type=int, default=42, help="Random seed for interleaving order")
    args = ap.parse_args()

    cfg = load_config()
    scenarios = json.loads((WORK_DIR / "scenarios.json").read_text())
    ext_objs = json.loads((WORK_DIR / "external_objects.json").read_text())
    gt_path = WORK_DIR / "ground_truth.json"
    gt = json.loads(gt_path.read_text()) if gt_path.exists() else {}

    arms = [a.strip() for a in args.arms.split(",") if a.strip()]
    modes = [m.strip() for m in args.modes.split(",") if m.strip()]
    sc_filter = {s.strip() for s in args.scenarios.split(",")} if args.scenarios else None
    provider = resolve_provider(args.provider, args.model)
    if provider != "claude" and any(m.startswith("mode2") for m in modes):
        ap.error("Mode 2 resumes the agent's session, which only the claude provider supports here")
    results_dir = args.results_dir.resolve() if args.results_dir else default_results_dir(arms, args.model, args.effort)
    trials_dir = results_dir / "trials"
    trials_dir.mkdir(parents=True, exist_ok=True)

    # Build job list
    jobs: list[tuple[dict[str, Any], str, str, int, Path]] = []
    for sc in scenarios:
        if sc_filter and sc["id"] not in sc_filter:
            continue
        for arm in arms:
            if arm == "arm0_xf":
                out = trials_dir / f"{sc['id']}__mode1__arm0_xf__t0.json"
                if args.force or not out.exists():
                    jobs.append((sc, arm, "mode1", 0, out))
                continue
            for mode in modes:
                if mode.startswith("mode2") and "mode2" not in sc:
                    continue
                for t in range(args.trials):
                    out = trials_dir / f"{sc['id']}__{mode}__{arm}__t{t}.json"
                    if args.force or not out.exists():
                        jobs.append((sc, arm, mode, t, out))

    # Randomly interleave arms & scenarios to spread BigQuery / Dataplex latency variance
    rng = random.Random(args.seed)
    rng.shuffle(jobs)

    print(
        f"Scheduled {len(jobs)} trials "
        f"(provider={provider}, model={args.model}, effort={args.effort}, workers={args.workers}, out={results_dir})"
    )

    def run_one(job: tuple[dict[str, Any], str, str, int, Path]) -> str:
        sc, arm, mode, t, out = job
        label = f"{sc['id']} | {mode} | {arm} | t{t}"
        print(f"[start] {label}", flush=True)
        if arm == "arm0_xf":
            res = run_arm0_xf(sc, cfg, t)
        else:
            res = run_agent_trial(
                sc, arm, mode, t, args.model, args.effort, provider, cfg,
                gt.get(sc["id"], {}), ext_objs, args.max_budget_usd,
            )
        out.write_text(json.dumps(res, indent=2) + "\n")
        cost = res.get("usage", {}).get("total_cost_usd", 0.0)
        wall = res.get("wall_time_s", 0.0)
        print(f"[done]  {label} -> {wall:.1f}s, ${cost:.3f}, exit={res.get('exit_code')}", flush=True)
        return label

    if args.workers <= 1:
        for job in jobs:
            run_one(job)
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as pool:
            list(pool.map(run_one, jobs))

    print(f"All scheduled trials completed. Results dir: {results_dir}")
    if args.score:
        subprocess.run(
            [sys.executable, str(BENCH_DIR / "score.py"), "--results-dir", str(results_dir)],
            check=True,
        )


if __name__ == "__main__":
    main()
