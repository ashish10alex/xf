# Plain recipes run in PowerShell on Windows, which has no sh of its own
set windows-shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]

golangci_lint := "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0"
# Run with go run, as CI's goreleaser-action pins the same version
goreleaser := "github.com/goreleaser/goreleaser/v2@v2.18.2"
# A real Dataform project for the local smoke test; kept out of the repo.
local_project := env_var_or_default("XF_LOCAL_PROJECT", "")

# Build the xf binary into bin/
build:
    go build -o bin/xf ./cmd/xf

# Install xf into $GOBIN (or ~/go/bin) and ~/.local/bin (when present) so CLI and editors stay in sync;
# on a Mac with the launchd agent (scripts/launchd/xf-web-agent.sh) it restarts xf web on the new binary.
[unix]
install:
    #!/usr/bin/env bash
    set -euo pipefail
    go install ./cmd/xf
    gobin=$(go env GOBIN)
    bin="${gobin:-$HOME/go/bin}/xf"
    if [ -d "$HOME/.local/bin" ] && [ ! "$bin" -ef "$HOME/.local/bin/xf" ]; then
        # rm first: a cp over the old file leaves a binary macOS kills on launch.
        rm -f "$HOME/.local/bin/xf"
        cp "$bin" "$HOME/.local/bin/xf"
        "$HOME/.local/bin/xf" cost --help >/dev/null 2>&1 || { echo "install: the new ~/.local/bin/xf doesn't run" >&2; exit 1; }
    fi
    if [ "$(uname)" = Darwin ] && [ -x "$HOME/Applications/xf.app/Contents/MacOS/xf" ]; then
        "$bin" app refresh
    fi
    if [ "$(uname)" = Darwin ] && launchctl print "gui/$(id -u)/dev.xf.web" >/dev/null 2>&1; then
        bash scripts/launchd/xf-web-agent.sh restart
        echo "restarted xf web (dev.xf.web) on the new xf"
    fi

# Install xf into $GOBIN (or ~/go/bin), moving a running xf.exe aside first
[windows]
install:
    powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-install.ps1

# Run xf from the current directory, passing any flags through
run *args:
    go run ./cmd/xf {{args}}

test:
    go test ./...

# Run Go tests with the race detector (defaults to all packages)
test-race *pkgs="./...":
    go test -race {{pkgs}}

# Run xf web's node:test suite (all files, or named files under internal/web/jstest/)
[unix]
jstest *files:
    #!/usr/bin/env bash
    set -euo pipefail
    if [ -z "{{files}}" ]; then
        exec node --import ./internal/web/jstest/setup.js --test internal/web/jstest/*.test.js
    fi
    args=()
    for f in {{files}}; do
        if [ -e "$f" ]; then
            args+=("$f")
        elif [ -e "internal/web/jstest/$f" ]; then
            args+=("internal/web/jstest/$f")
        else
            args+=("$f")
        fi
    done
    exec node --import ./internal/web/jstest/setup.js --test "${args[@]}"

# gofmt + go vet + Windows cross-compile + go test; what pushing main runs (see .githooks/pre-push)
[unix]
check:
    #!/usr/bin/env bash
    set -euo pipefail
    unformatted=$(gofmt -l .)
    if [ -n "$unformatted" ]; then
        echo "gofmt needed:" >&2
        echo "$unformatted" >&2
        exit 1
    fi
    # At once, each into a log of its own, printed whole and in this order:
    # every step runs and reports, even when another fails.
    logs=$(mktemp -d "${TMPDIR:-/tmp}/xf-check.XXXXXX")
    trap 'rm -rf "$logs"' EXIT
    go vet ./... >"$logs/vet" 2>&1 & vet=$!
    GOOS=windows go build ./... >"$logs/windows" 2>&1 & windows=$!
    go test ./... >"$logs/test" 2>&1 & test=$!
    failed=
    wait $vet || failed="$failed vet"
    cat "$logs/vet"
    wait $windows || failed="$failed windows-build"
    cat "$logs/windows"
    wait $test || failed="$failed test"
    cat "$logs/test"
    if [ -n "$failed" ]; then
        echo "check failed:$failed" >&2
        exit 1
    fi

[windows]
check:
    $unformatted = gofmt -l .; if ($unformatted) { Write-Error "gofmt needed:`n$unformatted"; exit 1 }
    go vet ./...
    go test ./...

# Ship committed work: rebase on origin/main, check that commit in a clean copy, push main,
# fast-forward main, install xf, and remove the branch's worktree when run from main (see scripts/ship.sh)
[unix]
ship branch="":
    sh scripts/ship.sh {{branch}}

# Go image `just check-linux` runs in; matches go.mod's go line
linux_image := "golang:1.26"

# go vet + go test in a Linux container, for changes that may behave differently there
check-linux:
    #!/usr/bin/env bash
    set -euo pipefail
    if ! docker info >/dev/null 2>&1; then
        echo "check-linux: Docker isn't running; start Docker Desktop and try again." >&2
        exit 1
    fi
    echo "== linux (in {{linux_image}}): go vet + go test"
    # -buildvcs=false: a git worktree's .git points outside the mount
    docker run --rm -v "$PWD":/src -w /src -e GOFLAGS=-buildvcs=false \
        -v xf-check-gomod:/go/pkg/mod -v xf-check-gocache:/root/.cache/go-build \
        {{linux_image}} sh -c 'git config --global --add safe.directory /src && go vet ./... && go test ./...'

# Use the repo's git hooks (.githooks), so pushing main runs `just check`
install-hooks:
    git config core.hooksPath .githooks

# Build every OS and arch into dist/ with GoReleaser, as CI does, publishing nothing
release-snapshot:
    go run {{goreleaser}} release --snapshot --clean

# Check .goreleaser.yaml
release-check:
    go run {{goreleaser}} check

# Run release pre-checks on a clean copy of HEAD: release-check, release-snapshot, Windows CI, XF_SKIP_WINGET
[unix]
release-preflight ref="HEAD":
    sh scripts/release-preflight.sh {{ref}}

# Pack the VS Code test extension for a VS Code target (win32-x64, win32-arm64, darwin-arm64, ...) with xf built for it
vsix target="win32-x64":
    #!/usr/bin/env bash
    set -euo pipefail
    target="{{target}}"
    target="${target#target=}" # just vsix target=win32-arm64 works too
    case "$target" in
        win32-x64) os=windows arch=amd64 ;;
        win32-arm64) os=windows arch=arm64 ;;
        darwin-x64) os=darwin arch=amd64 ;;
        darwin-arm64) os=darwin arch=arm64 ;;
        linux-x64) os=linux arch=amd64 ;;
        linux-arm64) os=linux arch=arm64 ;;
        *) echo "vsix: unknown target $target" >&2; exit 1 ;;
    esac
    exe=xf
    if [ "$os" = windows ]; then exe=xf.exe; fi
    rm -rf editors/vscode/bin
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "editors/vscode/bin/$exe" ./cmd/xf
    cd editors/vscode
    npm ci --no-audit --no-fund
    npx --yes @vscode/vsce@4.0.0 package --target "$target" --skip-license -o "xf-$target.vsix"

# go vet plus golangci-lint v2 (via go run, so it matches the module's Go version)
lint:
    go vet ./...
    go run {{golangci_lint}} run ./...

# Regenerate committed compile fixtures from the tiny projects in testdata/projects
fixtures:
    #!/usr/bin/env bash
    set -euo pipefail
    for p in testdata/projects/*/; do
        name=$(basename "$p")
        (cd "$p" && dataform compile --json) > "testdata/${name}.json" || true
        echo "wrote testdata/compile_${name}.json"
    done

# Regenerate the compile fixtures of the example projects: Dataform's JSON, and
# trimmed dbt manifests from dbt on PATH (v2) and $XF_DBT_CORE_BIN (dbt-core 1.x)
fixtures-examples:
    #!/usr/bin/env bash
    set -euo pipefail
    (cd examples/dataform && dataform compile --json) > testdata/examples/dataform.json
    (cd examples/dataform-broken && dataform compile --json) > testdata/examples/dataform-broken.json || true
    go test ./internal/backend/dbt -run TestUpdateFixtures -update -v

# Load the example projects' raw tables into BigQuery (raw dataset, EU) with the bq CLI
load-examples project="alex-personal-dev-01":
    examples/data/load.sh {{project}}

# Save a real project's compile output (gitignored) for the local smoke test; set $XF_LOCAL_PROJECT to its root
fixtures-local:
    #!/usr/bin/env bash
    set -euo pipefail
    if [ -z "{{local_project}}" ]; then
        echo 'set XF_LOCAL_PROJECT to the root of a real Dataform project' >&2
        exit 1
    fi
    mkdir -p testdata/local
    cd "{{local_project}}" && dataform compile --json > "{{justfile_directory()}}/testdata/local/project.json"

# Copy BigQuery's functions (the catalog and the borrowed snippets) from vscode-dataform-tools
[unix]
bigquery-functions from="~/vscode-dataform-tools":
    cp {{from}}/snippets/bigquery-functions.json {{from}}/snippets/bigquery.code-snippets.json internal/bqfuncs/
    go test ./internal/bqfuncs/

# Write Databricks' functions from Apache Spark's built-in function reference (a release's)
spark-functions version="4.3.0":
    go run ./internal/sparkfuncs/gen -version {{version}}
    go test ./internal/sparkfuncs/...

# Copy dbt's YAML schemas from dbt-labs/dbt-jsonschema at a commit (change the default to the one you take)
[unix]
dbt-schemas commit="6a401244651d3b5e0fd2f7cfcfb120187118edb4":
    #!/usr/bin/env bash
    set -euo pipefail
    from=https://raw.githubusercontent.com/dbt-labs/dbt-jsonschema/{{commit}}
    to=internal/yamlschema/schemas/dbt
    for f in dbt_project dbt_yml_files packages dependencies selectors; do
        curl -fsSL "$from/schemas/latest/$f-latest.json" -o "$to/$f-latest.json"
        curl -fsSL "$from/schemas/latest_fusion/$f-latest-fusion.json" -o "$to/$f-latest-fusion.json"
    done
    curl -fsSL "$from/License.md" -o "$to/LICENSE.md"
    go test ./internal/yamlschema/

# Verify GCP projects, Dataplex lineage, and BI query history for the xf impact benchmark
[unix]
bench-verify:
    python3 bench/impact/verify_env.py

# Run deterministic xf impact CLI baseline (arm0_xf) across all 15 scenarios and score it
[unix]
bench-xf *args:
    python3 bench/impact/runner.py --arms arm0_xf --modes mode1 --trials 1 --score {{args}}

# Run the xf impact Mode 1 benchmark for a model and score into bench/impact/.work/results_<model>_<effort>/
# Examples: just bench claude-opus-5-6 high | just bench gemini-4-neon high 1 --workers 1
[unix]
bench model="claude-sonnet-5-6" effort="high" trials="1" *args:
    #!/usr/bin/env bash
    set -euo pipefail
    model="{{model}}"; model="${model#model=}"
    effort="{{effort}}"; effort="${effort#effort=}"
    trials="{{trials}}"; trials="${trials#trials=}"
    exec python3 bench/impact/runner.py \
        --arms armA_control,armC_xf_skill \
        --modes mode1 \
        --model "$model" \
        --effort "$effort" \
        --trials "$trials" \
        --score {{args}}

# Score any benchmark results directory (contains trials/; writes summary.json and report.md)
[unix]
bench-score dir="bench/impact/.work/results":
    #!/usr/bin/env bash
    set -euo pipefail
    dir="{{dir}}"; dir="${dir#dir=}"
    exec python3 bench/impact/score.py --results-dir "$dir"

# Stage isolated trial repos, env.sh, and prompt.txt files for T3 delegate_task parallel runs
[unix]
bench-stage name *args:
    #!/usr/bin/env bash
    set -euo pipefail
    name="{{name}}"; name="${name#name=}"
    exec python3 bench/impact/stage_delegates.py stage --name "$name" {{args}}

# Query bench-agent BigQuery billing between two UTC ISO timestamps (for parallel delegate arm windows)
[unix]
bench-bq start end="" trials="15":
    #!/usr/bin/env bash
    set -euo pipefail
    start="{{start}}"; start="${start#start=}"
    end="{{end}}"; end="${end#end=}"
    trials="{{trials}}"; trials="${trials#trials=}"
    if [ -n "$end" ]; then
        exec python3 bench/impact/stage_delegates.py bq-window --start "$start" --end "$end" --trials "$trials"
    else
        exec python3 bench/impact/stage_delegates.py bq-window --start "$start" --trials "$trials"
    fi
