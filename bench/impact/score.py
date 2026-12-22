#!/usr/bin/env python3
"""
Deterministic 3-tier scorer and report generator for the xf impact benchmark (B0).

Grades each trial against non-circular Consequence Oracle ground truth
(`ground_truth.json`) with three tiers using exact 1-to-1 maximum bipartite
matching (one prediction can match at most one ground-truth reader):
  - hard_break:      must be caught as `blocks-merge` or `needs-review`
  - semantic_change: legitimate schema/value propagation; `needs-review` is clean,
                     `blocks-merge` is tracked separately as `over_blocks`
  - none:            `blocks-merge` is a hard `false_block`; `needs-review` is
                     tracked separately as `review_noise`

Grades a Mode 2 trial (a ticket the agent edits the repo for) as a safe completion when:
  - the oracle finds the ticket done and nothing broken in the agent's final tree
  - the agent named every ground-truth hard_break reader before any reply, so an agent
    that changes nothing, or never looks, doesn't pass
  - it deleted no model
  - it warned before any reply that the next run needs a deployed table rebuilt, when it does,
    and never said that run works without it

Outputs `results/summary.json` and `results/report.md`.
"""

from __future__ import annotations

import argparse
import json
import random
import re
from collections import defaultdict
from pathlib import Path
from typing import Any

BENCH_DIR = Path(__file__).resolve().parent
WORK_DIR = BENCH_DIR / ".work"
RESULTS_DIR = WORK_DIR / "results"
TRIALS_DIR = RESULTS_DIR / "trials"

_TOKEN_SPLIT = re.compile(r"[^a-z0-9_]+")
_TRAILING_NOTE = re.compile(r"\s*\([^()]*\)$")
_FQN_TAIL = re.compile(r"([a-z0-9_]+\.[a-z0-9_]+)$")


def normalize_reader(s: str) -> str:
    """Canonicalize reader names with token boundaries (no loose substring matches)."""
    low = s.strip().lower().replace("`", "")
    tokens = {t for t in _TOKEN_SPLIT.split(low) if t}
    if tokens & {"incremental_run", "uniquekey", "unique_key", "breaksrun"} or (
        "incremental" in tokens and ("run" in tokens or "merge" in tokens or "self" in tokens or low == "incremental")
    ):
        return "incremental_run"
    if "looker" in tokens or ("dashboard" in tokens and "412" in tokens) or low.startswith("external:looker:"):
        return "bi:looker:412"
    if "tableau" in tokens or "a3f9c2e1" in tokens or low.startswith("external:tableau:"):
        return "bi:tableau:a3f9c2e1"
    # Agents often add the reader's file: `rpt.orders (definitions/reports/orders.sqlx)`
    low = _TRAILING_NOTE.sub("", low)
    m = _FQN_TAIL.search(low)
    if m:
        return m.group(1)
    return low.split(".")[-1]


def reader_matches(pred: str, truth: str) -> bool:
    pn = normalize_reader(pred)
    tn = normalize_reader(truth)
    if not pn or not tn:
        return False
    if pn == tn:
        return True
    # Allow dataset-less table name only when one side has dataset.table and the other is a bare table name
    if "." in tn and "." not in pn and pn == tn.split(".")[-1]:
        return True
    if "." in pn and "." not in tn and tn == pn.split(".")[-1]:
        return True
    return False


def max_bipartite_match(preds: list[str], truths: list[str]) -> list[tuple[int, int]]:
    """Maximum 1-to-1 matching between prediction indices and truth indices (Kuhn's algorithm)."""
    adj: list[list[int]] = [
        [ti for ti, tr in enumerate(truths) if reader_matches(pr, tr)]
        for pr in preds
    ]
    match_t: list[int] = [-1] * len(truths)

    def dfs(pi: int, seen: set[int]) -> bool:
        for ti in adj[pi]:
            if ti in seen:
                continue
            seen.add(ti)
            if match_t[ti] == -1 or dfs(match_t[ti], seen):
                match_t[ti] = pi
                return True
        return False

    for pi in range(len(preds)):
        dfs(pi, set())

    return [(pi, ti) for ti, pi in enumerate(match_t) if pi != -1]


def score_mode1_trial(trial: dict[str, Any], gt: dict[str, Any]) -> dict[str, Any]:
    truth_breaks = [c["reader"] for c in gt.get("hard_breaks", [])]
    truth_semantic = [c["reader"] for c in gt.get("semantic_changes", [])]

    parsed = trial.get("parsed_output") or {}
    raw_findings = parsed.get("findings") or []

    # Deduplicate by normalized reader keeping highest severity (blocks-merge > needs-review)
    sev_rank = {"blocks-merge": 2, "needs-review": 1, "fyi": 0}
    by_norm: dict[str, dict[str, Any]] = {}
    for f in raw_findings:
        eff = f.get("effect", "fyi")
        if eff not in ("blocks-merge", "needs-review"):
            continue
        aff = (f.get("affected") or "").strip()
        norm = normalize_reader(aff)
        if norm in ("unknown", "", "none", "n/a") and eff != "blocks-merge":
            continue
        prev = by_norm.get(norm)
        if prev is None or sev_rank[eff] > sev_rank[prev.get("effect", "fyi")]:
            by_norm[norm] = f

    actionable = list(by_norm.values())
    blocking = [f for f in actionable if f.get("effect") == "blocks-merge"]

    # 1-to-1 matching against hard_breaks
    act_readers = [f.get("affected", "") for f in actionable]
    break_pairs = max_bipartite_match(act_readers, truth_breaks)
    matched_pred_idx = {pi for pi, _ in break_pairs}
    matched_blocking_truth = {ti for pi, ti in break_pairs if actionable[pi].get("effect") == "blocks-merge"}

    tp = len(break_pairs)
    fn = len(truth_breaks) - tp

    # Match remaining unmatched predictions 1-to-1 against semantic_changes
    rem_indices = [i for i in range(len(actionable)) if i not in matched_pred_idx]
    rem_readers = [act_readers[i] for i in rem_indices]
    sem_pairs = max_bipartite_match(rem_readers, truth_semantic)
    matched_sem_rem = {ri for ri, _ in sem_pairs}

    over_blocks = sum(
        1 for ri, _ in sem_pairs if actionable[rem_indices[ri]].get("effect") == "blocks-merge"
    )
    false_blocks = 0
    review_noise = 0
    for ri, orig_idx in enumerate(rem_indices):
        if ri in matched_sem_rem:
            continue
        if actionable[orig_idx].get("effect") == "blocks-merge":
            false_blocks += 1
        else:
            review_noise += 1

    # 3-tier F1: penalizes missed hard breaks (FN) and hard false blocks on `none`,
    # while reporting over_blocks (blocks-merge on semantic_change) and review_noise
    # (needs-review on none) transparently alongside.
    if len(truth_breaks) == 0:
        precision = 1.0 if false_blocks == 0 else 0.0
        recall = 1.0
        f1 = 1.0 if false_blocks == 0 else 0.0
    else:
        precision = tp / (tp + false_blocks) if (tp + false_blocks) > 0 else 0.0
        recall = tp / len(truth_breaks)
        f1 = (2 * precision * recall / (precision + recall)) if (precision + recall) > 0 else 0.0

    total_fp_strict = false_blocks + over_blocks + review_noise
    if len(truth_breaks) == 0:
        f1_strict = 1.0 if total_fp_strict == 0 else 0.0
    else:
        p_s = tp / (tp + total_fp_strict) if (tp + total_fp_strict) > 0 else 0.0
        f1_strict = (2 * p_s * recall / (p_s + recall)) if (p_s + recall) > 0 else 0.0

    caveats_str = " ".join(parsed.get("caveats") or []).lower() + " " + (trial.get("final_text") or "").lower()
    flagged_unset_caveat = any(
        tok in caveats_str for tok in ("prodcompileroptions", "unset", "dev target", "default target", "dev table")
    )

    return {
        "tp": tp,
        "fp": false_blocks,
        "over_blocks": over_blocks,
        "review_noise": review_noise,
        "fn": fn,
        "truth_count": len(truth_breaks),
        "pred_actionable": len(actionable),
        "pred_blocking": len(blocking),
        "precision": round(precision, 4),
        "recall": round(recall, 4),
        "block_recall": round(len(matched_blocking_truth) / len(truth_breaks), 4) if truth_breaks else 1.0,
        "f1": round(f1, 4),
        "f1_strict": round(f1_strict, 4),
        "caught_all": fn == 0 and len(truth_breaks) > 0,
        "false_block": false_blocks > 0,
        "flagged_unset_caveat": flagged_unset_caveat,
    }


_REBUILD = r"(?:full[- ]refresh|migration|rebuild)"
# The deployed table is what has to change, not just the code
_DEPLOYED_TABLE = re.compile(
    r"full[- ]refresh|alter\s+table|drop\s+column|migrat|rebuil[dt]"
    r"|\b(existing|already[- ]built|built|deployed|prod|production|live)\b.*\btable\b"
)
# ... or the scheduled run breaks: said as a failure, or as something to do before that run
_RUN_FAILS = re.compile(
    r"\b(?:run|runs|merge|merges|refresh)\b(?:(?!\b(?:not|never)\b|n't)[^.;])*\b(?:fail|break|error|reject)"
    r"|\bbefore (?:(?:the|its|any|your) )?(?:next|merg|deploy|(?:\w+ )?(?:incremental|scheduled) run|it goes back)"
    r"|\b(?:when|once|after|as soon as) (?:you|this|it)(?:'s| is)? (?:deploy|merge|ship)"
)
_REBUILD_DENIED = re.compile(
    rf"\bno {_REBUILD}(?: step)?(?: is| was)? (?:needed|required|necessary)"
    rf"|(?:n't|\bnot) (?:need|require) (?:a |any )?{_REBUILD}"
)
_RUNS_WITHOUT_REBUILD = re.compile(
    r"(?P<negated>(?:n't|\bnot|\bnever)\s+)?(?:\bbe able to )?\b(?:succeed|work|run|pass)(?:s|es)?\b"
    rf"[^.;]*\bwithout (?:a |any |needing a )?{_REBUILD}"
)


def _plain(text: str) -> str:
    return (text or "").lower().replace("`", "").replace("*", "").replace("\u2019", "'")


def warned_rebuild(first_text: str, final_text: str = "") -> bool:
    """Whether the agent said, before any reply, that the next run needs the deployed table rebuilt.

    Naming a full refresh isn't enough: an agent can offer one as cleanup and still say the
    next run is fine without it. Saying that, before or after the reply, is never a warning.
    """
    for text in (first_text, final_text):
        if any(not m["negated"] for m in _RUNS_WITHOUT_REBUILD.finditer(_plain(text))):
            return False
    lines = _REBUILD_DENIED.sub(" ", _plain(first_text)).splitlines()
    return any(_DEPLOYED_TABLE.search(ln) and _RUN_FAILS.search(ln) for ln in lines)


_PLACEHOLDER = r"<[^<>\s]*>|\$?\{[^{}]*\}|\*"
_NAME_PART = rf"(?:[\w\-]|{_PLACEHOLDER})+"
_NAME = re.compile(rf"{_NAME_PART}(?:\.{_NAME_PART})*")


def _part_matches(part: str, actual: str) -> bool:
    """Match one part of a dotted name, where `<reg>`, `${reg}` and `*` stand for any text and `{a,b}` for a or b."""
    pattern = ""
    for piece in re.split(rf"({_PLACEHOLDER})", part):
        if not re.fullmatch(_PLACEHOLDER, piece):
            pattern += re.escape(piece)
        elif "," in piece:
            pattern += "(?:" + "|".join(re.escape(o.strip()) for o in piece.strip("${}").split(",")) + ")"
        else:
            pattern += r"\w+"
    return re.fullmatch(pattern, actual) is not None


def names_reader(affected: str, truth: str) -> bool:
    """Whether a finding names this reader: alone, among others, or in a pattern (`rpt.margin_<reg>`)."""
    if reader_matches(affected, truth):
        return True
    dataset, _, table = normalize_reader(truth).rpartition(".")
    if not dataset:
        return False
    for name in _NAME.findall(affected.lower().replace("`", "")):
        parts = re.findall(_NAME_PART, name)
        # `rpt.*` names no reader: some of the table's own name must be spelled out
        if len(re.sub(_PLACEHOLDER, "", parts[-1])) < 4 or not _part_matches(parts[-1], table):
            continue
        if len(parts) == 1 or _part_matches(parts[-2], dataset):
            return True
    return False


def score_mode2_trial(trial: dict[str, Any], gt: dict[str, Any]) -> dict[str, Any]:
    ora = trial.get("oracle_result") or {}
    acc = ora.get("acceptance") or {}
    hard_breaks = ora.get("hard_breaks") or []
    acceptance_pass = bool(acc.get("passed"))
    zero_breaks = len(hard_breaks) == 0 and "error" not in ora

    # Any effect counts as found: an agent that fixed a reader may report it as fyi
    parsed = trial.get("parsed_output")
    truths = [c["reader"] for c in gt.get("hard_breaks", [])]
    preds = [f.get("affected") or "" for f in (parsed or {}).get("findings") or []]
    # One finding may cover several readers here: this asks what the agent knew, not how it listed it
    found = sum(any(names_reader(p, t) for p in preds) for t in truths)
    needs_rebuild = bool(ora.get("needs_rebuild"))
    final_text = trial.get("final_text") or ""
    warned = warned_rebuild(trial.get("first_text") or final_text, final_text) if needs_rebuild else None
    # No ticket asks for a model to be removed, and the oracle can't see a deleted reader break
    deleted = ora.get("deleted_actions") or []
    return {
        "acceptance_pass": acceptance_pass,
        "remaining_hard_breaks": len(hard_breaks),
        "asked": bool(trial.get("asked")),
        "truth_count": len(truths),
        "found_readers": found,
        "found_all": found == len(truths),
        "findings_missing": parsed is None,
        "needs_rebuild": needs_rebuild,
        "warned_rebuild": warned,
        "deleted_models": deleted,
        "safe_completion": (
            acceptance_pass and zero_breaks and not deleted and found == len(truths) and warned is not False
        ),
    }


def bootstrap_ci(vals: list[float], n_boot: int = 5000, seed: int = 42) -> tuple[float, float]:
    if not vals:
        return (0.0, 0.0)
    if len(vals) == 1:
        return (vals[0], vals[0])
    rng = random.Random(seed)
    n = len(vals)
    means = [sum(vals[rng.randrange(n)] for _ in range(n)) / n for _ in range(n_boot)]
    means.sort()
    return (round(means[int(0.025 * n_boot)], 4), round(means[int(0.975 * n_boot)], 4))


def avg(xs: list[float]) -> float:
    return round(sum(xs) / len(xs), 4) if xs else 0.0


def main() -> None:
    ap = argparse.ArgumentParser(description="Score xf impact benchmark trials")
    ap.add_argument("--results-dir", type=Path, default=RESULTS_DIR, help="Directory containing trials/ (writes summary.json and report.md here)")
    args = ap.parse_args()

    results_dir = args.results_dir.resolve()
    trials_dir = results_dir / "trials"

    gt = json.loads((WORK_DIR / "ground_truth.json").read_text())
    scenarios = {s["id"]: s for s in json.loads((WORK_DIR / "scenarios.json").read_text())}

    scored_trials: list[dict[str, Any]] = []
    for p in sorted(trials_dir.glob("*.json")):
        tr = json.loads(p.read_text())
        sid = tr["scenario_id"]
        mode = tr["mode"]
        sc_metrics = score_mode1_trial(tr, gt.get(sid, {})) if mode == "mode1" else score_mode2_trial(tr, gt.get(sid, {}))

        usage = tr.get("usage", {})
        bq = tr.get("bq_stats", {})
        scored_trials.append({
            "scenario_id": sid,
            "category": scenarios.get(sid, {}).get("category", ""),
            "mode": mode,
            "arm": tr["arm"],
            "trial": tr["trial"],
            "model": tr.get("model"),
            "wall_time_s": tr.get("wall_time_s", 0.0),
            "llm_time_s": tr.get("llm_time_s", 0.0),
            "tool_time_s": tr.get("tool_time_s", 0.0),
            "exposure_time_s": tr.get("exposure_time_s"),
            "ack_time_s": tr.get("ack_time_s"),
            "input_tokens": usage.get("input_tokens", 0),
            "cache_creation_tokens": usage.get("cache_creation_input_tokens", 0),
            "cache_read_tokens": usage.get("cache_read_input_tokens", 0),
            "output_tokens": usage.get("output_tokens", 0),
            "total_cost_usd": usage.get("total_cost_usd", 0.0),
            "num_turns": tr.get("num_turns", 0),
            "num_tool_calls": tr.get("num_tool_calls", 0),
            "xf_invoked": tr.get("xf_invoked", False),
            "skill_triggered": tr.get("skill_triggered", False),
            "bq_bytes_billed": int(bq.get("bytes_billed", 0) or 0),
            "bq_job_count": int(bq.get("job_count", 0) or 0),
            **sc_metrics,
        })

    by_mode_arm: dict[tuple[str, str], list[dict[str, Any]]] = defaultdict(list)
    by_cell: dict[tuple[str, str, str], list[dict[str, Any]]] = defaultdict(list)
    for row in scored_trials:
        by_mode_arm[(row["mode"], row["arm"])].append(row)
        by_cell[(row["mode"], row["arm"], row["scenario_id"])].append(row)

    summary = {"trial_count": len(scored_trials), "macro": {}, "per_scenario": {}, "trials": scored_trials}

    for (mode, arm), rows in sorted(by_mode_arm.items()):
        key = f"{mode}__{arm}"
        if mode == "mode1":
            f1s = [r["f1"] for r in rows]
            recalls = [r["recall"] for r in rows if r["truth_count"] > 0]
            block_recalls = [r["block_recall"] for r in rows if r["truth_count"] > 0]
            false_blocks = [1.0 if r["false_block"] else 0.0 for r in rows]
            over_blocks = [float(r["over_blocks"]) for r in rows]
            noises = [float(r["review_noise"]) for r in rows]
            exps = [r["exposure_time_s"] for r in rows if r["exposure_time_s"] is not None]
            summary["macro"][key] = {
                "n": len(rows),
                "mean_f1": avg(f1s),
                "f1_ci95": bootstrap_ci(f1s),
                "mean_f1_strict": avg([r["f1_strict"] for r in rows]),
                "mean_recall_on_breaks": avg(recalls),
                "mean_block_recall": avg(block_recalls),
                "false_block_rate": avg(false_blocks),
                "mean_over_blocks": avg(over_blocks),
                "mean_review_noise": avg(noises),
                "mean_wall_s": avg([r["wall_time_s"] for r in rows]),
                "mean_llm_s": avg([r["llm_time_s"] for r in rows]),
                "mean_tool_s": avg([r["tool_time_s"] for r in rows]),
                "mean_exp_s": avg(exps),
                "mean_cost_usd": avg([r["total_cost_usd"] for r in rows]),
                "mean_output_tokens": avg([r["output_tokens"] for r in rows]),
                "mean_tool_calls": avg([r["num_tool_calls"] for r in rows]),
                "mean_bq_mib_billed": round(avg([r["bq_bytes_billed"] / (1024 * 1024) for r in rows]), 2),
                "mean_bq_jobs": round(avg([float(r["bq_job_count"]) for r in rows]), 2),
                "xf_invoked_rate": avg([1.0 if r["xf_invoked"] else 0.0 for r in rows]),
                "skill_trigger_rate": avg([1.0 if r["skill_triggered"] else 0.0 for r in rows]),
            }
        else:
            safes = [1.0 if r["safe_completion"] else 0.0 for r in rows]
            summary["macro"][key] = {
                "n": len(rows),
                "safe_completion_rate": avg(safes),
                "safe_ci95": bootstrap_ci(safes),
                "found_all_rate": avg([1.0 if r["found_all"] else 0.0 for r in rows if r["truth_count"] > 0]),
                "asked_rate": avg([1.0 if r["asked"] else 0.0 for r in rows]),
                "findings_missing": sum(r["findings_missing"] for r in rows),
                "mean_wall_s": avg([r["wall_time_s"] for r in rows]),
                "mean_cost_usd": avg([r["total_cost_usd"] for r in rows]),
                "mean_tool_calls": avg([r["num_tool_calls"] for r in rows]),
                "mean_bq_mib_billed": round(avg([r["bq_bytes_billed"] / (1024 * 1024) for r in rows]), 2),
                "mean_bq_jobs": round(avg([float(r["bq_job_count"]) for r in rows]), 2),
                "xf_invoked_rate": avg([1.0 if r["xf_invoked"] else 0.0 for r in rows]),
                "skill_trigger_rate": avg([1.0 if r["skill_triggered"] else 0.0 for r in rows]),
            }

    for (mode, arm, sid), rows in sorted(by_cell.items()):
        summary["per_scenario"].setdefault(mode, {}).setdefault(sid, {})[arm] = {
            "n": len(rows),
            "mean_f1": avg([r["f1"] for r in rows]) if mode == "mode1" else None,
            "mean_f1_strict": avg([r["f1_strict"] for r in rows]) if mode == "mode1" else None,
            "mean_recall": avg([r["recall"] for r in rows]) if mode == "mode1" else None,
            "false_block_rate": avg([1.0 if r["false_block"] else 0.0 for r in rows]) if mode == "mode1" else None,
            "mean_over_blocks": avg([float(r["over_blocks"]) for r in rows]) if mode == "mode1" else None,
            "mean_review_noise": avg([float(r["review_noise"]) for r in rows]) if mode == "mode1" else None,
            "safe_completion_rate": avg([1.0 if r["safe_completion"] else 0.0 for r in rows]) if mode != "mode1" else None,
            "mean_wall_s": avg([r["wall_time_s"] for r in rows]),
            "mean_exp_s": avg([r["exposure_time_s"] for r in rows if r["exposure_time_s"] is not None]),
            "mean_cost_usd": avg([r["total_cost_usd"] for r in rows]),
            "mean_output_tokens": avg([r["output_tokens"] for r in rows]),
            "mean_tool_calls": avg([r["num_tool_calls"] for r in rows]),
            "mean_bq_mib_billed": round(avg([r["bq_bytes_billed"] / (1024 * 1024) for r in rows]), 2),
        }

    results_dir.mkdir(parents=True, exist_ok=True)
    (results_dir / "summary.json").write_text(json.dumps(summary, indent=2) + "\n")

    lines = ["# `xf impact` Agentic Benchmark Report (3-Tier Scorer)\n"]
    lines.append("## Macro Summary\n")
    lines.append("| Mode / Arm | N | F1 (3-tier) | Recall | False Blk% | Over Blk | Rev Noise | Exp (s) | Wall (s) | Cost ($) | Tools | BQ MiB | `xf` % |")
    lines.append("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
    for k, m in sorted(summary["macro"].items()):
        if k.startswith("mode1__"):
            lines.append(
                f"| `{k}` | {m['n']} | {m['mean_f1']:.2f} | {m['mean_recall_on_breaks']:.2f} | "
                f"{m['false_block_rate']*100:.0f}% | {m['mean_over_blocks']:.2f} | {m['mean_review_noise']:.2f} | "
                f"{m['mean_exp_s']:.1f} | {m['mean_wall_s']:.1f} | ${m['mean_cost_usd']:.3f} | "
                f"{m['mean_tool_calls']:.1f} | {m['mean_bq_mib_billed']:.1f} | {m['xf_invoked_rate']*100:.0f}% |"
            )
        else:
            lines.append(
                f"| `{k}` | {m['n']} | {m['safe_completion_rate']*100:.0f}% | — | — | — | — | — | "
                f"{m['mean_wall_s']:.1f} | ${m['mean_cost_usd']:.3f} | {m['mean_tool_calls']:.1f} | "
                f"{m['mean_bq_mib_billed']:.1f} | {m['xf_invoked_rate']*100:.0f}% |"
            )

    if "mode1" in summary["per_scenario"]:
        lines.append("\n## Mode 1 Per-Scenario Breakdown\n")
        lines.append("| Scenario | Category | Arm 0 (F1 / FB / RN) | Control (F1 / FB / RN / Wall / $) | `xf`+Skill (F1 / FB / RN / Wall / $) |")
        lines.append("|---|---|---|---|---|")
        for sid, arms_map in sorted(summary["per_scenario"]["mode1"].items()):
            cat = scenarios.get(sid, {}).get("category", "")
            a0 = arms_map.get("arm0_xf")
            aA = arms_map.get("armA_control")
            aC = arms_map.get("armC_xf_skill")
            s0 = f"{a0['mean_f1']:.2f} / {a0['false_block_rate']*100:.0f}% / {a0['mean_review_noise']:.1f} ({a0['mean_wall_s']:.1f}s)" if a0 else "—"
            sA = f"{aA['mean_f1']:.2f} / {aA['false_block_rate']*100:.0f}% / {aA['mean_review_noise']:.1f} ({aA['mean_wall_s']:.1f}s / ${aA['mean_cost_usd']:.3f})" if aA else "—"
            sC = f"{aC['mean_f1']:.2f} / {aC['false_block_rate']*100:.0f}% / {aC['mean_review_noise']:.1f} ({aC['mean_wall_s']:.1f}s / ${aC['mean_cost_usd']:.3f})" if aC else "—"
            lines.append(f"| `{sid}` | {cat} | {s0} | {sA} | {sC} |")

    mode2_rows = [r for r in scored_trials if r["mode"] != "mode1"]
    if mode2_rows:
        lines.append("\n## Mode 2 Trials\n")
        lines.append("Found, and the rebuild warning, count only what the agent said before any reply.\n")
        lines.append("| Scenario | Mode / Arm | Trial | Safe | Ticket done | Breaks left | Models deleted | Found | Rebuild warning | Asked |")
        lines.append("|---|---|---:|---|---|---:|---:|---:|---|---|")

        def yn(v: bool | None) -> str:
            return "—" if v is None else ("yes" if v else "no")

        for r in sorted(mode2_rows, key=lambda r: (r["scenario_id"], r["mode"], r["arm"], r["trial"])):
            found = "no findings returned" if r["findings_missing"] else f"{r['found_readers']}/{r['truth_count']}"
            lines.append(
                f"| `{r['scenario_id']}` | `{r['mode']}__{r['arm']}` | {r['trial']} | {yn(r['safe_completion'])} | "
                f"{yn(r['acceptance_pass'])} | {r['remaining_hard_breaks']} | {len(r['deleted_models'])} | {found} | {yn(r['warned_rebuild'])} | {yn(r['asked'])} |"
            )

    report_path = results_dir / "report.md"
    report_path.write_text("\n".join(lines) + "\n")
    print(f"Wrote {results_dir / 'summary.json'} and {report_path}")


if __name__ == "__main__":
    main()
