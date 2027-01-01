---
name: xf-checks
description: Check a Dataform or dbt branch before it merges, with the xf CLI. `xf cost` gives what its changed actions would scan and cost (BigQuery dry runs, or a Databricks or Snowflake model's last run); `xf impact` gives the columns and tables it drops or retypes that something downstream still reads, from Dataplex, Unity Catalog or Snowflake column-level lineage. Use when asked what a branch or pull request will cost, how much a query or model scans, whether a change breaks downstream tables (a dropped, renamed or retyped column), or to review a Dataform or dbt change on BigQuery, Databricks or Snowflake before merging. Also use after editing a Dataform or dbt model in a way that drops, renames or retypes an output column, or deletes or renames a model, before reporting the task done. Also use when the user points at the model highlighted in the xf block in Rex.
---

# xf checks

Both commands compare the checked-out branch (uncommitted files included) with its merge-base on `origin/<default branch>`, and only **dry run** and read metadata: they run nothing in BigQuery and cost nothing. Flags and settings are in `xf cost --help`, `xf impact --help` and `xf config`.

## Steps

1. **Ready the project.** From the project's root (or pass `--dir`):
   - When `command -v xf` finds nothing, xf isn't installed. Show the user one way to install it before running any check: `brew install --cask ashish10alex/tap/xf`, `curl -fsSL https://xf.dataformtools.com/install.sh | sh`, `winget install AshishAlex.xf --scope user` on Windows, or `go install github.com/ashish10alex/xf/cmd/xf@latest`.
   - `xf config` shows the settings it will use. Note `defaultBranch`, the base the checks compare with. Note `prodCompilerOptions` (Dataform) or `dbtProdTarget` (dbt): without one, the checks read the default targets, which may be dev tables, and their figures describe dev. Its value is the user's to give: never guess it from a project's name, and never save it yourself. In a Dataform project, run `xf impact` first, as it may name the project (`likelyProd`, step 2); otherwise ask the user for it.
   - When `git branch --show-current` is the default branch itself, the checks compare it with itself and find nothing. Ask the user what to check before running anything, with 2 to 4 options and your recommendation first, as [Settling critical risks](#settling-critical-risks) says to ask:
     - another branch to check out, from `git branch --sort=-committerdate`;
     - another base to compare with, such as `main` when the default branch is `develop`: pass `--default-branch <base>` to every `xf` command after this;
     - this branch as it is, which shows only its unpushed commits and uncommitted files.

     With no one to answer, write that the branch is the default branch in the report and stop.
   - `git fetch origin <base>`, the default branch or the base the user chose: xf never fetches, and needs the merge-base.
   - A `403` or `Access Denied` later is usually the wrong Google account: `xf config --auth` names the one xf signs in with.

2. **Run** only the check(s) the question asks for, JSON on stdout and progress on stderr (`xf impact --json` for downstream impact or merge safety; add `xf cost --json` when query cost/bytes are asked for or in a full pre-merge review):

   ```bash
   xf cost --json 2>cost.err >cost.json; echo $?
   xf impact --json 2>impact.err >impact.json; echo $?
   ```

   Each compiles the project and its merge-base, and can take minutes. Exit `0` is a report; `2` is a failed check, with the reason in the `.err` file. Exit `1` comes only with a `--fail-…` flag (`--fail-on`, `--fail-over` and the like), which are for CI gates. If `xf cost` fails, report its error rather than redoing its dry runs manually.

   When `impact.json` has `unset`, look at `likelyProd`, the projects that hold tables of the same names as the changed ones:
   - **One project:** run the same check(s) again with `--prod-compiler-options=--default-database=<project>`, and report on that run as tentative: say which project it compared with, that it is a suggestion to confirm, and that `prodCompilerOptions` is to be set. Until the user confirms it, don't call the branch safe against prod. If that run fails, or leaves tables `unchecked` that the first one checked, go back to the first run and ask.
   - **Several, or none:** ask the user. With no one to answer, report that the default targets were compared, and list `likelyProd`.

3. **Read** the JSON with the fields below. Done when every `critical`, `warning` and `unknown` in `impact.json`, every `unchecked` and `warnings` entry, every `redefined` column (on `atRisk`, `safe` or `new`), and (when `xf cost` was run) every `error` and total in `cost.json` are accounted for.

   **Do not repeat checks `coverage` already proved.** `impact.json` includes a `coverage` object showing which channels ran (`lineage`, `projectReaders`, `views`, `queryHistory`), run-specific gaps (`notChecked`), and structural boundaries (`limits`).
   - Do **not** manually re-query Dataplex (`searchLinks`) unless a table or column has `readersError` (`severity: "unknown"`).
   - Do **not** manually query `INFORMATION_SCHEMA.VIEWS` for projects listed in `coverage.views.projects` when `coverage.views.status` is `"ok"`.
   - Do **not** manually query `INFORMATION_SCHEMA.JOBS` for projects listed in `coverage.queryHistory.projects` when `status` is `"ok"` and `warnings` is empty (note: `queryHistory` covers only those listed projects and the table's own region).
   - Do **not** fetch a reader's view definition (`bq show`) or its job (`bq show -j`) when its `excerpt` already shows how it uses the column. Fetch the whole SQL only when a `…` cut off what you need to judge a retype or a `SELECT *`.
   - Do **not** run whole-repo `git grep` or `dataform compile` sweeps just to re-verify a clean `xf impact` report.
   - Check manually **only** what `coverage.notChecked`, `unknown`, `readersError`, `unset`, `unchecked`, or `warnings` name — and only for the changed table(s).
   - When you do run `bq`, write `"${P}:dataset.table"`, with the braces: in zsh, macOS's default shell, `$P:raw.orders` applies `:r` to the variable, even in double quotes, and asks for `my-projectaw.orders`.
   - Quote `coverage.limits` as caveats in the report; do **not** run manual queries just to check `coverage.limits` on an otherwise clean report. For everything else, inspect `git diff` on the changed file(s) and each flagged reader's `filePath`, then report directly.

4. **Settle** each `critical` risk (and each `breaksConsumer` reader, and each deleted table a `consumer` still queries), as [Settling critical risks](#settling-critical-risks) says: fix the ones that are yours to fix, and grill the user on the rest. Done when every one of them is fixed on the branch, has a decision the user gave, or, with no one to answer, is in the report as an open decision.

5. **Report** to the user: the totals and what the branch adds, each reader you fixed and how, each open risk with the file to change, each step prod needs at deploy, and anything left unchecked. Carry out the decisions from step 4, then run the check again until each risk reads `low` or is gone. A `consumer` stays in the report for as long as its past queries do, also after its dashboard is fixed: there the user's decision is what settles it.

## Settling critical risks

A `critical` risk breaks a reader on merge. Find the facts first, yourself: why the branch removes it (`git diff $(git merge-base HEAD origin/<default branch>)` on the changed action's file) and how each reader uses it (its `filePath`, else its `excerpt`, else its `table`).

**Yours to fix, without asking**, when the user gave you the change to make (a ticket, "remove this column"), so the removal is intended:

- **A reader in this project** (`filePath`) that can keep its own output columns and values: update it on this branch, such as reading the column from the model upstream that still has it. Make the smallest edit that does so, run the check again, and tell the user what you changed beyond the request.
- **The table's own incremental run** (`change.breaksRun`): take the column out of its `uniqueKey` and the like. The deployed table may still need a rebuild or an `ALTER TABLE` before its next run: say so in the report with the one you recommend, as a deploy step for the user to run.
- **A request that sets its own condition** ("remove it if nothing uses it"): when something does use it, keep the column and report who reads it and how.

**Grill the user** on everything else: a reader outside this project, a fix that changes what a reader outputs, and every risk when you were asked to review a branch rather than change it. Ask in **rounds**, each round holding every question whose earlier answers are in:

1. Per critical column or table, unless the user's request already says: is the removal intended, or a mistake to put back?
2. Per reader of an intended removal:
   - in this project (`filePath`): update the reader on this branch, keep the column until the reader moves, or merge and let the reader break.
   - outside it: who owns it, and whether to keep the column until they move or merge and tell them.

Give each question 2 to 4 options with your recommendation first, drawn from the facts, and a line on each option's trade-off. Use the harness's question tool when it has one (Claude Code's `AskUserQuestion`, Codex's `request_user_input` in plan mode), in batches if it takes only a few questions at a time; otherwise write the round as a numbered list of questions with lettered options, end your reply there, and wait for the answers. When no one is there to answer (a CI job, a headless run), put each question in the report as an open decision with your recommendation, and leave that risk as it is.

## The model highlighted in Rex

Rex is a terminal app that can show these checks in a block beside your pane. When the user means the model they highlighted there, ask every open xf block:

```bash
rex block ls --json | jq -r '.. | objects | select(.flavor? == "dev.xf.checks") | .block_id' |
  while read -r b; do echo "$b"; rex block call -b "$b" selected; done
```

- `model` is the highlighted one, with its `path`, `reasons`, `column_changes`, `downstream` and `cost`. A field that is left out wasn't checked. `show` says what the block checks: `impact`, `cost` or `all`. When blocks highlight different models, ask the user which one they mean.
- It stands in for step 2 for that model while `phase` is `ready` and nothing changed since `checked_at`. A `critical` reason goes through step 4 all the same.
- After an edit, run `rex block call -b <block ID> refresh`, then `selected` every few seconds until `phase` is `ready` or `error`. The user sees the new result in the block.
- With no `rex` command or no xf block, ask which model they mean and go on from step 1.

## Reading `xf cost --json`

- `totalBytes`, `totalUsd`: one run of every changed action. `totalBound` `upper` means the real figure is that much or less (clustered tables); `lower`, that much or more.
- `deltaTotalBytes`: how many more bytes the branch scans than the merge-base, both read against today's tables. `null` when the merge-base couldn't be estimated (`baseError` says why).
- `unsetSetting`: the dry runs read default targets (step 1).
- `dryRunIn` / `billedIn`: `dryRunIn` is the project whose tables were dry run; `billedIn` (when present) is the separate billing project the dry-run jobs fell back to (e.g. read-only prod IAM).
- Per action in `actions`:
  - `bytes`, `usd`: one run. `null` (never 0) means no estimate, and `error` says why; it is left out of the totals.
  - `deltaBytes`: the change against the merge-base; `new: true` when the merge-base has no such action.
  - `warnings` of kind `missing_partition_filter`: the query reads `table` without filtering on its partition `column`, so it scans every partition. The fix is a `WHERE` on that column. Kind `partition_filter_not_checked`: the partitioning of `table` couldn't be read (`error` says why), so don't report that the query has its filter.
  - An incremental table counts its incremental run, with `fullRefresh` beside it. `firstBuild: true` means its table isn't built yet, so the first run is a full build; `laterBytes` at the top level is each run after that.
  - `dryRunAs`: the table the dry run read for it, prod's under `prodCompilerOptions`. `fromDev`: tables the branch adds that were read from dev, so their sizes are dev's. `leftOutDML`: it was dry run without the DML in its pre_operations, as BigQuery wouldn't plan a write to that `table` without the `permission`; its bytes are the query's alone, a lower bound. `leftOutStatements`: how many statements of its script aren't in its bytes, also a lower bound.
- Sizes are binary units, as BigQuery bills: 1 GiB is 2³⁰ bytes, priced per TiB at `usdPerTib`.

## Reading `xf impact --json`

- `worst`: the most urgent severity found; absent when nothing is at risk.
- `atRisk`: each table with a dropped or retyped column (`columns[].change.kind` is `dropped` or `typeChanged`, the latter with `from` and `to`) or deleted on the branch (`deleted: true`). `schemaFrom: "sql"` means BigQuery denied the dry run on an upstream table, so top-level dropped columns were read statically from the outermost `SELECT` list; column types were not checked (see `coverage.notChecked`), so a `schemaFrom: "sql"` table is **not clean** even when its severity is `low`. Every table and column has a `severity`:

  | `severity` | Means | Act |
  |---|---|---|
  | `critical` | a dropped column or deleted table that something still reads, or a retype proven to break an in-repo reader (`checked: "breaks"`) | settle it (step 4) |
  | `warning` | a retyped column that something still reads (or propagates output type changes via `propagates`), or a drop/deletion read only by external query-history consumers | check each reader. Treat one with `breaksConsumer: true` as a `critical` in step 4 and in your verdict. With `change.lossless` (such as `INT64` → `NUMERIC`) every value is kept and BigQuery casts by itself: a reader `checked` as `propagates` still runs, so what is left to say is which output types change |
  | `unknown` | its readers couldn't be looked up (`readersError`) | report it as unchecked: it is not safe |
  | `low` | nothing still reads it, widening within a type family (`change.widening`), or the base branch made the change (`change.onBase`) | nothing |

- `openReaders`: how many tables and consumers are still to look at for the column. Count with it, not with `readers`, where a table has one entry per output column of its own that reads the change.
- `readers[]`: who reads the column, from Dataplex/Unity Catalog/Snowflake lineage, `INFORMATION_SCHEMA.VIEWS`, compile-graph verification, and (when configured) external `SELECT`-only query history. `filePath` is the reader's file when it is in this project; a reader without one is outside the project, so name its `table` (or `consumer.tool` / `consumer.asset` / `consumer.user` when `consumer` is present) to the user. `excerpt` (BigQuery views and query history outside the project) is the part of that reader's SQL around the column, or around the table when it doesn't name the column or xf found the reader by its table alone, with comments removed and literals shown as `?`: quote it rather than fetching the view or the job again. `breaksConsumer: true` marks an external consumer whose recent query likely fails on merge: its SQL names the dropped column. Without it a consumer may still break (on Snowflake xf can't tell a named column from a `SELECT *`). A consumer of a deleted table isn't marked: Dataform and dbt leave the old table in the warehouse, so its queries run on, on rows nothing updates. `probablyUpdated` means the branch changed the reader and it no longer names the column; `stillNamed` means it changed it and still does; `changedOnBranch` with neither means it may take the column without naming it (a `SELECT *`, or the whole `STRUCT` of a dropped field), so its own output may lose it; `gone: true` means the warehouse confirmed the external reader table no longer exists (404, excluded from severity); `passThrough: true` marks a pure `SELECT *` hop (changes output schema rather than failing directly), and `via: [...]` lists one shortest path of intermediate `SELECT *` hops leading to a downstream reader. `checked` records in-repo dry-run verification: `"clear"` (passes with unchanged output types), `"reads"` (fails on dropped column), `"breaks"` (retype fails dry run or changes an incremental table's output type), or `"propagates"` (passes on retype, with `propagates: [{column, from, to}]` listing output columns whose types change).
- `redefined` (on a table in `atRisk`, `safe` or `new`; BigQuery): columns that keep their name but that the branch computes from other columns (`from` at the merge-base, `to` now). Empty means no column: a constant, or `COUNT(*)`. It has no severity, as no reader breaks, but the values may differ. Report it as something for the author to confirm; it is not a reason to call the branch unsafe. It covers the outermost `SELECT` list only, so its absence proves nothing about CTEs, joins or filters.
- `warnings`: report-level notes from optional query-history or view-definition lookups (e.g. missing `roles/bigquery.resourceViewer`, `roles/bigquery.metadataViewer`, scan cap or row cap). On Databricks, non-admin principals need `CAN MONITOR` or `CAN MANAGE` on BI SQL warehouses to see other users' queries.
- `unchecked`: changed tables the check couldn't compare, each with its `reason`. Non-permanent `unchecked` failures (dry-run errors, schema read errors) — and any report whose summary says `"couldn't be checked"` — are **not clean**: never report a branch as safe when changed models failed to check. When BigQuery denies a dry run on an upstream table, `deniedTables` and `authAccount` name the denied table(s) and active Google account.
- `coverage`: machine-readable summary of what ran:
  - `lineage` (`source`, `projects`, `status`), `views` (`projects`, `billedIn`, `status`), `queryHistory` (`projects`, `days`, `billedIn`, `status`): `status` is `"ok"` (ran cleanly), `"partial"` (some projects/lookups failed), `"failed"` (could not run), `"skipped"` (nothing was at risk, so nothing needed to run), or `"off"` (not configured). `status` decides whether a channel ran; `views.projects` and `queryHistory.projects` list only the projects actually scanned.
  - `projectReaders`: how the readers in this project were settled, each counted once per change it reads. `fromLineage` is the open ones that lineage or the compile graph gave as reading a dropped column or deleted table: they are in `readers` and were not dry run, so `candidates: 0` beside it doesn't mean nobody looked. Take them as readers, but confirm in the `filePath` of one that has `via`, or when the column is a nested field, as those links can be to a neighbour. `candidates` and `verified` are the ones with room for doubt that a dry run was to settle, and did (capped at 50 per run; when capped or inconclusive, `notChecked` names the skipped or inconclusive checks).
  - `notChecked`: run-specific gaps to check manually or flag (e.g. unset prod targets, query history off/failed/partial, inconclusive reader dry runs).
  - `limits`: structural limits xf never covers (e.g. views without Dataplex lineage, non-BigQuery consumers, other regions/projects) — quote as caveats rather than re-querying.
- `billedIn`: when present, the separate billing project dry-run jobs fell back to after a `bigquery.jobs.create` 403 on `dryRunIn`.
- `unset`: the comparison was with default targets (step 1), and `likelyProd` the projects that may be prod. It is spelled `unsetSetting` in `xf cost`.
