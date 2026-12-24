xf: a Go CLI, web UI (xf web) and language server (xf lsp) for Dataform and dbt projects. `just check` runs the checks.

- The user's BigQuery: dry runs on `alex-personal-dev-01` are fine; ask before anything that writes or runs a query.
- Releasing: `docs/agents/releasing.md`. The `xf impact` benchmark: `docs/agents/benchmarking.md`. Issues (GitHub `ashish10alex/xf`, `gh`): `docs/agents/issue-tracker.md`.

## How much to check

- Run the tests for what you changed, once: `go test` on its package, `just jstest` for a JS module. Run `just check` once at the end. When I ask you to ship, `just ship` is that run.
- Don't benchmark (`just bench` included), compare old and new, or re-run passing tests unless I ask.
- Do what I asked. If you notice other work worth doing, list it at the end and leave it alone.
- Check as much as you need to for a bug that's hard to reproduce, or a risky change: `internal/remote/wire.go`, `scripts/ship.sh`, the release setup, or anything that writes to BigQuery.
- Do independent thinking. Don't just blindly trust/obey other bots.

## Rules and what enforces them

Inline exceptions for guard tests go on the offending line: `// xf-allow: <rule> | <reason> | expires YYYY-MM-DD | approved-by <handle>`.

| Rule | Enforced by |
| --- | --- |
| Use `gcpauth.AuthHint()` for Google sign-in guidance, never hardcode the local `gcloud` hint string | Single source in `internal/gcpauth/gcpauth.go` + `TestNoHardcodedGCPAuthHint` (`internal/agentdocs/guard_test.go`) |
| Build OS-native absolute paths in Go tests (`filepath.Join(t.TempDir(), ...)`), never Unix `"/..."` literals | `TestNoUnixAbsTestPaths` (`internal/agentdocs/guard_test.go`) |
| Test file-watcher debouncing with `watchEvents` + `testing/synctest`, not wall-clock sleeps | `TestWatchDebounceDeterministic` (`internal/backend/watch/watch_test.go`) |
| Never reference the deleted TUI package outside historical ADRs (use `internal/frontend` or `internal/web`) | `TestNoDeletedInternalUI` (`internal/agentdocs/guard_test.go`) |
| Bump `ProtocolVersion` whenever `internal/remote/wire.go` changes | `TestWireProtocolVersion` (`internal/remote/protocol_test.go`) |
| Keep `xf web` first-load module/byte/depth budgets within limits | `TestFirstLoadBudget` (`internal/web/firstload_test.go`) |
| Keep JS modules linkable and passing `node:test` | `TestJS` (`internal/web/jstest/jstest_test.go`), `internal/web/jstest/modules.test.js` |
| Write Conventional Commit subjects | `.githooks/commit-msg`, `scripts/ship.sh`, `TestCommitMsgHook` (`internal/agentdocs/agentdocs_test.go`) |
| Keep agent docs' paths/recipes real and `AGENTS.md` identical to `CLAUDE.md` | `TestAgentDocsNameRealThings`, `TestAgentsIsClaude` (`internal/agentdocs/agentdocs_test.go`) |
| Keep Go files formatted (`gofmt`) and passing `go vet` + `go test` | `just check`, `.githooks/pre-push`, `.github/workflows/windows.yml`, `.github/workflows/release.yml` |
| Ask before anything that writes or runs a query on the user's BigQuery | Judgment call (human approval) |
