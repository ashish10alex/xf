---
status: accepted
---

# xf impact falls back to the SQL SELECT list on BigQuery access-denied dry runs (escalate-only)

When a developer runs `xf impact` locally, their Google credentials often have read access to their own team's production target tables (so `xf` can read the target table's schema) while lacking `roles/bigquery.dataViewer` on restricted upstream source tables that only the production Dataform/dbt service account can query. Previously, a BigQuery `403 Access Denied` on an upstream table caused `check()` to return early into `Unchecked`, skipping dropped-column detection, incremental `BreaksRun` checks, and downstream reader lookups — and `BuildLedger` then printed `Nothing to fix.` with the unchecked model still counted in `N models compared`.

## Decision

**Escalate-only rule: static evidence read from SQL may raise a model to `AtRisk`, and must never mark a model `Safe` or clean.** Even when a static `AtRisk` row has only `Low` drops (nothing reads the dropped column), its column types were never checked, so it still counts as partly unchecked (`PartiallyChecked`) — preventing `"Nothing to fix."` summaries, green `ok` web verdicts, and silent `--fail-on-unchecked` passes.

1. **Narrow static `SELECT`-list fallback on BigQuery access denials (`internal/impact/selectlist.go`, `internal/impact/run.go`):**
   - Triggers **only** when the prod table schema was already read, the warehouse is BigQuery, and the dry run failed with a permission denial (HTTP `403` / `Access Denied`). Never triggers on `400` syntax/column/missing-table errors (which indicate broken SQL) or on Databricks/Snowflake.
   - Parses the action's outermost `SELECT` projection list strictly with a projection-aware tokenizer that preserves operators and literals. Any ambiguity fails the entire parse (wildcards `*`/`x.*`, `SELECT AS STRUCT`/`VALUE`, pipe syntax `|>`, parenthesized or `FROM`-first queries, `CORRESPONDING` or set-op `BY NAME`, multi-statement scripts, unaliased expressions/literals, invalid or reserved-keyword aliases, duplicate names, or zero column-name overlap with the prod table).
   - Compares top-level column names only (`diffStaticDrops`), producing `Dropped` changes (never `TypeChanged`, never nested `STRUCT` fields) and tagging the table `SchemaFrom: "sql"` (additive JSON `schemaFrom`). Existing `breaksRun` logic (for incremental tables) and lineage/static reader lookups run unchanged. Merge-base comparison for `OnBase` also parses statically when head used the fallback.
   - If the static diff finds **no** dropped columns, the model stays in `Unchecked` (never `Safe`) with a richer reason (`dry run denied on ...; by name its SQL keeps every prod column; types not checked`) and continues to count in `UncheckedFailures`.

2. **`SELECT * EXCEPT(...)` stub retry in `checkDroppedReader` (`internal/impact/verify.go`):**
   - When dry-running an in-repo downstream reader with the changed model's branch query swapped in hits the same BigQuery permission denial, `checkDroppedReader` retries once by substituting ``(SELECT * EXCEPT(`<column>`) FROM `<prod table>`)`` for the changed model (using `RenamedFrom`'s prod target when `FromOld` is set). This requires no access to restricted upstream sources and proves `CheckedReads` or `CheckedClear` for each top-level dropped column independently.

3. **Honest unchecked ledger summary, context, and access-denied hint (`internal/impact/ledger.go`, `internal/impact/web.go`):**
   - `BuildLedger` checks `len(UncheckedFailures(r)) > 0` before falling through to `"Nothing to fix."`, reporting `"Couldn't check N changed model(s)."` when nothing could be checked or `"Nothing to fix in M checked model(s); N couldn't be checked."` when some models were checked. Permanent structural reasons (operations/scripts, tables not yet built) keep `"Nothing to fix."`.
   - The context count excludes unchecked rows from `"N model(s) compared"`.
   - When any model hit a BigQuery access denial, a single report note names the denied upstream table(s) and active Google account (`Report.DeniedTables`, `Report.AuthAccount`) and points to `gcloud auth application-default login --impersonate-service-account=...` or running `xf check` in CI.
   - Default CLI exit code is unchanged (`--fail-on-unchecked` already gates CI on unchecked failures).

## Non-goals

- Do not add a service-account impersonation flag to `xf`: ADC already supports `--impersonate-service-account` and `internal/gcpauth` already recognises impersonated credentials.
- Do not infer column types or mark models `Safe` from static SQL.
- Do not trigger the static fallback on non-permission dry-run errors.

## Consequences

- `Table.SchemaFrom`, `Report.AuthAccount`, and `Report.DeniedTables` are additive `omitempty` JSON fields under `JSONVersion = 1`.
- `Coverage.NotChecked` notes when column types were skipped for a `schemaFrom: "sql"` model.
- `skills/xf-checks/SKILL.md` documents `schemaFrom: "sql"` and clarifies that unchecked failures are not clean.
