# Development

`just test`, `just lint` and `just build` do what they say.
GitHub CI runs only on Windows, on pushes to `main`, pull requests and `v*` tags, so `just check` runs `go vet` and `go test` on your machine, and `just check-linux` runs the same in a Linux container (it needs Docker running) for changes that may behave differently there.
Run `just install-hooks` once per clone and pushing `main` runs `just check` for you; `git push --no-verify` skips it.

The tests read committed compile fixtures, so they need neither CLI; `just fixtures-examples` regenerates the ones in `testdata/examples` from the [example projects](../examples), using `dataform`, the `dbt` on your `PATH` (dbt v2) and `$XF_DBT_CORE_BIN` (a dbt-core 1.x).
`XF_E2E=1 go test ./...` also compiles the examples with the real CLIs.

`just release-snapshot` builds the release archives for every OS and architecture into `dist/` with GoReleaser, as CI does, and `just vsix target=<target>` packs the [VS Code test extension](../editors/vscode).
