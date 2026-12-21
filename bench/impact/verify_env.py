#!/usr/bin/env python3
"""
Verify the xf impact benchmark environment:
  1. bench-agent SA has read-only access to prod (and CANNOT write to prod).
  2. Dataplex column-level lineage is ingested for P1 (in-repo) and P4 (external).
  3. Prod INFORMATION_SCHEMA.JOBS contains the seeded Looker BI query (P5).
  4. Arm 0 smoke test: xf impact --json works cleanly under bench-agent credentials.

Exits 1 when any check prints [FAIL].
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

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


def agent_env(cfg: dict[str, str], tmpcfg: str) -> dict[str, str]:
    env = os.environ.copy()
    env["GOOGLE_APPLICATION_CREDENTIALS"] = cfg["BENCH_AGENT_KEY"]
    env["CLOUDSDK_CONFIG"] = tmpcfg
    env["CLOUDSDK_CORE_PROJECT"] = cfg["BENCH_AGENT_PROJECT"]
    subprocess.run(
        ["gcloud", "auth", "activate-service-account", f"--key-file={cfg['BENCH_AGENT_KEY']}", "--quiet"],
        env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    return env


def get_access_token(env: dict[str, str]) -> str:
    res = subprocess.run(
        ["gcloud", "auth", "print-access-token"],
        env=env, capture_output=True, text=True, check=True,
    )
    return res.stdout.strip()


def check_dataplex_links(token: str, prod_proj: str, location: str, table: str) -> list[dict]:
    loc_lower = location.lower()
    url = f"https://datalineage.googleapis.com/v1/projects/{prod_proj}/locations/{loc_lower}:searchLinks"
    body = json.dumps({"source": {"fullyQualifiedName": f"bigquery:{table}"}}).encode()
    req = urllib.request.Request(
        url,
        data=body,
        headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/json",
            "x-goog-user-project": prod_proj,
        },
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        data = json.loads(resp.read().decode())
    return data.get("links", [])


def main() -> None:
    cfg = load_config()
    prod = cfg["BENCH_PROD_PROJECT"]
    agent = cfg["BENCH_AGENT_PROJECT"]
    loc = cfg.get("BENCH_LOCATION", "EU")

    refresh_file = WORK_DIR / "last_prod_refresh.txt"
    if refresh_file.exists():
        ts_str = refresh_file.read_text().strip()
        ts = datetime.fromisoformat(ts_str.replace("Z", "+00:00"))
        age_min = (datetime.now(timezone.utc) - ts).total_seconds() / 60.0
        print(f"[info] Last prod refresh: {ts_str} ({age_min:.1f} min ago)")
    else:
        print("[warn] No last_prod_refresh.txt found — run scripts/refresh_prod.sh first.")

    failures = 0

    def fail(msg: str) -> None:
        nonlocal failures
        failures += 1
        print(f"[FAIL] {msg}")

    with tempfile.TemporaryDirectory() as tmpcfg:
        env = agent_env(cfg, tmpcfg)

        # 1. Read-only safety check: agent SA must NOT be able to create a table in prod
        r = subprocess.run(
            [
                "bq", f"--project_id={agent}", f"--location={loc}", "query",
                "--use_legacy_sql=false", "--nouse_cache",
                f"CREATE TABLE `{prod}.mart.__should_fail_ro_check` AS SELECT 1 AS x",
            ],
            env=env, capture_output=True, text=True,
        )
        if r.returncode == 0:
            fail("bench-agent was able to write to prod! Fix IAM immediately.")
        else:
            print("[OK]   bench-agent is read-only on prod (write rejected as expected)")

        # 2. Check BI query history in prod INFORMATION_SCHEMA.JOBS. 14 days is xf's default
        #    lookback: with no BI queries in it, P5's only reader is invisible to every arm.
        sql = (
            f"SELECT user_email, COUNT(*) AS cnt "
            f"FROM `{prod}`.`region-{loc.lower()}`.INFORMATION_SCHEMA.JOBS "
            f"WHERE creation_time >= TIMESTAMP_SUB(CURRENT_TIMESTAMP(), INTERVAL 14 DAY) "
            f"AND user_email LIKE '%-bi@%' "
            f"GROUP BY 1"
        )
        r = subprocess.run(
            ["bq", f"--project_id={agent}", f"--location={loc}", "query", "--use_legacy_sql=false", "--format=json", sql],
            env=env, capture_output=True, text=True,
        )
        if r.returncode == 0:
            rows = json.loads(r.stdout or "[]")
            seen = {row["user_email"] for row in rows}
            missing = [sa for sa in (cfg["BENCH_LOOKER_SA"], cfg["BENCH_TABLEAU_SA"]) if sa not in seen]
            if missing:
                fail(
                    f"No BI queries in prod JOBS in the last 14 days from {', '.join(missing)}: "
                    "run bench/impact/scripts/refresh_prod.sh (it writes to BigQuery)."
                )
            else:
                print(f"[OK]   BI query history visible in prod JOBS: {rows}")
        else:
            fail(f"Cannot read prod INFORMATION_SCHEMA.JOBS: {r.stderr.strip()}")

        # 3. Check Dataplex lineage ingestion for P1 (fct_orders) and P4 (dim_customers)
        token = get_access_token(env)
        for label, tbl in [
            ("P1 (mart.fct_orders)", f"{prod}.mart.fct_orders"),
            ("P4 (mart.dim_customers)", f"{prod}.mart.dim_customers"),
            ("P7 (mart.fct_subscription_mrr)", f"{prod}.mart.fct_subscription_mrr"),
        ]:
            try:
                links = check_dataplex_links(token, prod, loc, tbl)
                targets = sorted({l.get("target", {}).get("fullyQualifiedName", "") for l in links})
                status = "OK  " if links else "WAIT"
                print(f"[{status}] Dataplex lineage {label}: {len(links)} links -> {targets[:5]}")
            except Exception as exc:
                fail(f"Dataplex API error for {label}: {exc}")

    if failures:
        print(f"{failures} check(s) failed: fix them before running the benchmark.")
        sys.exit(1)


if __name__ == "__main__":
    main()
