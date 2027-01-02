# Privacy Policy for xf

**Effective date:** 2027-01-02  
**Publisher:** Ashish Alex  
**Product:** `xf` (WinGet package `AshishAlex.xf`), including the `xf` CLI, `xf web` local browser UI, `xf app` macOS wrapper, `xf lsp` language server, and `xf serve` per-project background engine.

`xf` is a local developer tool for Dataform and dbt projects. It runs directly on your machine and does not send your data to the publisher. Network requests go directly from your machine to the cloud, warehouse, Git, and package services described below, or to endpoints contacted by external tools you run through `xf`.

---

## 1. Telemetry, Analytics, and Data Sharing

- **No publisher telemetry or analytics:** `xf` does not collect usage telemetry, analytics, crash reports, advertising identifiers, or diagnostics for the publisher.
- **No publisher servers:** The publisher does not operate any backend service that receives your source code, SQL queries, query results, table schemas, credentials, project paths, or command history.
- **No third-party data sharing or sale:** The publisher does not sell, rent, or share your information with third parties.
- **Embedded web UI assets:** All `xf web` UI assets (HTML, CSS, JavaScript, and icons) are bundled inside the `xf` binary; the UI itself loads no external scripts, fonts, or tracking pixels. Note that if you preview a Markdown file in `xf web` that contains remote image URLs, your browser will request those image URLs from their respective hosts.
- **External tools:** `xf` invokes locally installed tools such as `dataform`, `dbt`, `git`, `gcloud`, `databricks`, `sqlfluff`, `pyrefly`, `brew`, `go`, and any commands you run in `xf web`'s integrated terminal. When a tool a Dataform project needs is missing, `xf web` starts your login shell to read its `PATH`, and keeps nothing else from it. Those tools have their own network behavior and telemetry policies outside `xf`'s control.

---

## 2. Credentials Accessed

`xf` accesses only credentials that you have configured on your machine or in your CI environment, solely to authenticate requests to the corresponding service:

- **Google Cloud & Dataform:**
  - **Application Default Credentials (ADC):** Read via `GOOGLE_APPLICATION_CREDENTIALS`, the `gcloud` CLI ADC file (`%AppData%\gcloud\application_default_credentials.json` on Windows, `~/.config/gcloud/application_default_credentials.json` on macOS/Linux), or a cloud VM / workload identity metadata server. BigQuery API calls request the `https://www.googleapis.com/auth/bigquery` scope; Dataform API, Dataplex Data Lineage, and account diagnostics request `https://www.googleapis.com/auth/cloud-platform`.
  - **Dataform project credentials:** `.df-credentials.json` in a Dataform project root is read for default BigQuery project and location metadata, and is used by your local `dataform` CLI during local runs.
  - **`gcloud` CLI:** Invoked locally for account diagnostics (including `gcloud auth print-access-token` during account checks) when `gcloud` is installed.
- **Databricks** (for `dbt-databricks` projects and standalone Databricks scratch):
  - Credentials from `profiles.yml`, Databricks environment variables (`DATABRICKS_TOKEN`, `DATABRICKS_CLIENT_ID`, `DATABRICKS_CLIENT_SECRET`, `DATABRICKS_CONFIG_FILE`, `DATABRICKS_CONFIG_PROFILE`, `DATABRICKS_HOST`, `DATABRICKS_AUTH_TYPE`), `~/.databrickscfg`, or `databricks auth token` (personal access tokens or OAuth M2M client credentials exchanged over HTTPS with your configured Databricks workspace).
- **Snowflake** (for `dbt-snowflake` projects and standalone Snowflake scratch):
  - Credentials from `profiles.yml`, Snowflake environment variables (`SNOWFLAKE_TOKEN`, `SNOWFLAKE_OAUTH_TOKEN`, `SNOWFLAKE_PRIVATE_KEY`, `SNOWFLAKE_PRIVATE_KEY_PATH`, `SNOWFLAKE_PRIVATE_KEY_PASSPHRASE`, `SNOWFLAKE_CONNECTIONS_FILE`, `SNOWFLAKE_HOME`), or `connections.toml` / `config.toml` (`~/.snowflake/`, or `~/Library/Application Support/snowflake/` on macOS) for programmatic access tokens, OAuth tokens, or key-pair JWT authentication.
- **Git forges (GitHub / GitLab, optional):**
  - Access tokens you add in `xf web` Settings (stored in unencrypted plain text in `tokens.json`) or supply via environment variables (`XF_FORGE_TOKEN`, `GITHUB_TOKEN`, `GITLAB_TOKEN`).

**Git sign-in:** A repository downloaded with *From Google Cloud* uses the credentials your own `git` and `ssh` already have; `xf` neither reads nor stores them, and removes a user name or password that is part of the repository's `https://` address. If a host refuses an SSH sign-in, `xf web` reads the public key files in `~/.ssh` to show the one to add to your account, never the private ones.

`xf` never sends credentials to the publisher or to any host other than the identity, cloud, warehouse, or forge endpoint they authenticate.

### Credential copies on disk

- **Windows Git worktrees:** When you open a branch in a Git worktree on Windows (typically under `.xf/worktrees/`), `xf` **copies** untracked `.df-credentials.json` and `profiles.yml` files (as well as `.user.yml` and `.xf/config.json`) into the worktree directory (on macOS and Linux, `xf` creates symlinks instead). If you revoke or delete project credentials on Windows, also delete those worktree copies.
- **macOS app environment cache (`login-env.json`):** When launched as `xf.app` on macOS, `xf` caches your login-shell environment variables in `~/Library/Caches/xf/login-env.json` (mode `0600`) so Dock/Spotlight launches inherit your shell `PATH` and configuration. If you export API tokens or secrets in your shell startup files, they may be captured in this file.

---

## 3. Project, Source, Schema, Query Results, and Personal Information

When you open or run commands against a Dataform or dbt project, `xf` processes:

- **Project source and configuration files:** SQL, SQLX, JavaScript, YAML, JSON, and Python files, project manifests (`workflow_settings.yaml`, `dataform.json`, `package.json`, `dbt_project.yml`, `profiles.yml`), `.xf/config.json`, and Git repository state (branches, diffs, merge-base, commit metadata, and remote URLs).
- **Compiled SQL, schemas, and lineage:** Output produced by your locally installed `dataform` or `dbt` CLI, including compiled SQL, table/column schemas, dependency graphs, and query cost/impact metadata.
- **Scratch queries and query result rows:** Ad-hoc SQL you create or run, plus table preview rows, scratch query results, and inspector query results fetched from your configured warehouse so `xf` can display them locally.
- **Personal information from warehouse query history and account diagnostics:**
  - To detect downstream readers and past model runs during `xf impact`, `xf cost`, and `xf check` (and the corresponding views in `xf web`), `xf` can read warehouse query history, which includes **other users' email addresses or usernames, query SQL text, job labels, and last-seen timestamps**.
  - Scanning for downstream readers is **opt-in on BigQuery** (enabled only when you configure `queryHistoryProjects`) and **on by default on Snowflake and Databricks** (`queryHistoryDays: 0` turns it off; Snowflake lineage may still read `ACCESS_HISTORY` without selecting usernames). Separately, query-cost checks in dbt projects on Snowflake and Databricks (`xf cost`, `xf check`, and the cost view in `xf web`) read up to 30 days of query history—including SQL text and, on Databricks, usernames—to find each changed model's past runs. `queryHistoryDays` does not disable this; to avoid it, do not run those cost checks. Cost reports do not include usernames.
  - The JSON of `xf impact` and `xf check` includes a short excerpt of the SQL of BigQuery readers outside your project (views and past queries), with comments removed and string and number literals replaced by `?`. It is not in the comments `xf check` posts.
  - Impact reports may include downstream reader identities and, when an access-denied error occurs, the account identity that ran the check. These reports are shown locally by default; if you run `xf check --comment` in CI, the report is posted as a comment on your GitHub pull request or GitLab merge request.

---

## 4. Cloud Transmissions and Third-Party Processors

Depending on the features you use, `xf` makes outbound network requests (over HTTPS, except if you explicitly configure a custom host with `http://`) to the following destinations. Data transmitted to these services is governed by your (or your organization's) agreement and privacy policy with each provider:

| Destination / Processor | What is transmitted | When it is sent |
| --- | --- | --- |
| **Google Cloud BigQuery** (`bigquery.googleapis.com`) | Compiled SQL and scratch queries, table/dataset/project/job identifiers, proxy view DDL, and ADC tokens | Dry runs (cost/schema/column checks), query execution (scratch, previews, inspector, runs), project/dataset/table/job listing, view-definition lookups (`INFORMATION_SCHEMA.VIEWS`) for column impact, opt-in query history (`queryHistoryProjects`), and creating/deleting defer-to-prod proxy views |
| **Google Cloud Dataform API** (`dataform.googleapis.com`) | Repository/workspace/compilation settings, workflow invocation parameters, and ADC tokens | When you start or watch a Dataform API run (`xf run --api`, `xf watch`, or in `xf web`); and, read-only, when you list a project's repositories with *From Google Cloud* in `xf web` (the project you typed or chose), `xf init` looks up the project's repository and its release configurations, or `xf web` opens its prod form where `prodCompilerOptions` is unset |
| **Google Cloud Dataplex Data Lineage API** (`datalineage.googleapis.com`) | Fully qualified table/entity names and ADC tokens | Column impact / downstream consumer lineage lookups (`xf impact`, `xf check`, and lineage views), and an access check in `xf doctor` |
| **Google OAuth2 / Metadata Server** (Google token endpoints, VM metadata server, and `oauth2.googleapis.com/tokeninfo`) | OAuth refresh/token requests, and the current ADC access token for `tokeninfo` | Token refresh via `golang.org/x/oauth2/google`; `tokeninfo` is called only when the credential file does not name the account (when opening the projects page, check preflight, `xf config --auth`, `xf doctor`, `xf web` settings, or after access-denied impact checks) |
| **Databricks** (your configured `https://<workspace-host>` and presigned cloud-storage result URLs) | SQL statements, table/catalog identifiers, OAuth M2M client credentials (if used), and auth tokens; presigned storage URLs download result chunks without sending the Databricks token | Dry runs/explains, scratch/model execution, Unity Catalog schema/lineage lookups, and query history (`queryHistoryDays`) in Databricks projects |
| **Snowflake** (your configured `https://<account>.snowflakecomputing.com`) | SQL statements, table identifiers, and PAT/OAuth/JWT auth tokens | Explains, query execution, metadata, lineage, and query history (`queryHistoryDays`) in Snowflake projects |
| **GitHub / GitLab APIs** (`api.github.com`, `gitlab.com`, or your self-hosted GitHub Enterprise / GitLab host) | Repository path, branch/commit/PR identifiers, your forge token, and (only for `xf check --comment` in CI) check report markdown | When a forge token is configured for `xf web` PR/pipeline status (read-only) or when running `xf check --comment` in CI |
| **Your Git remotes** (via `git`) | Git clone/fetch/pull/push traffic using your local Git configuration and credentials; and, without credentials, a request that tells whether a host runs GitHub or GitLab | When you download a repository with *From Google Cloud*, fetch, pull, or push in `xf web`, and automatically (`git fetch origin`) when running `xf web` branch checks; the request about the host, when it refuses a download and its name doesn't say |
| **GitHub Releases** (`github.com/ashish10alex/xf/releases/latest` and release assets) | Standard HTTP `GET` request (no user ID or telemetry payload) | When you run `xf update`, open Settings in `xf web`, click "Check for updates", or install an update (subject to GitHub's privacy statement) |
| **Remote hosts in previewed Markdown** | Browser image requests | Only if you preview a local Markdown file in `xf web` that references remote image URLs |

---

## 5. Background Engines and Local Network Binding

- **Per-project background engine (`xf serve`):** To share compiled state and file watching across CLI commands, `xf web`, and `xf lsp`, `xf` runs a local background process per opened project and backend variant. An engine automatically exits about **5 seconds** after its last client disconnects, and can be stopped immediately with `xf stop`.
  - On **Windows**, it listens on a per-user named pipe (`\\.\pipe\xf-...`) secured with a Windows security descriptor granting access only to the current user's SID.
  - On **macOS and Linux**, it listens on a local Unix domain socket in `$TMPDIR` (or `/tmp` if the temp path exceeds OS socket-length limits).
- **Local `xf web` server:** Listens on loopback (`127.0.0.1`) by default and enforces browser `Origin` and `Sec-Fetch-Site` checks so other websites cannot drive local requests. Remote access is disabled unless you explicitly pass `--allow-host`, which requires a randomly generated per-server token (`xf_token` cookie or bearer header).

---

## 6. Local Persistence

All persistent state is stored locally on your machine:

- **User configuration directory** (`$XDG_CONFIG_HOME/xf`, else `%AppData%\xf` on Windows and `~/.config/xf` on macOS/Linux):
  - `config.json`: Personal `xf` settings and defaults.
  - `tokens.json`: Optional GitHub/GitLab API tokens you save in `xf web`, stored in **unencrypted plain text** (written with `0600` permissions on macOS/Linux; on Windows, access is governed by your user profile directory's permissions).
  - `tmp/`: Standalone scratch SQL files created outside a project, plus `runs.json` (SQL and job metadata for the last 5 scratch runs, without result rows) and `meta.json` (scratch tags, descriptions, and protection flags).
- **User state directory** (`$XDG_STATE_HOME/xf`, else `%AppData%\xf` on Windows and `~/.local/state/xf` on macOS/Linux):
  - `sessions/*.json`: Remembered projects list (one file per opened project, plus projects discovered by `xf search` or downloaded in `xf web`, storing local path, backend type, last-visited timestamp, last selected action/file, recent actions, Python interpreter setting, and inspector/deferral UI state).
  - `runs/*.json`: Local run history keeping up to the last **50 runs** per project (command line, tables, job IDs and URLs, costs, failure reasons, and deferred tables).
  - `commands.json`: Local command-palette usage counts and timestamps.
  - `web/*.json`: Ephemeral PID and loopback address files for currently running `xf web` instances (removed on exit).
  - `web-page.log` and `web-page.log.1` (rotates at 4 MB): Local `xf web` UI diagnostic log recording shortcuts, focus changes, errors, and project names; typed text is masked as `·`.
  - `app.log` (macOS `xf.app` only): Local startup/crash log.
- **User cache directory** (`%LocalAppData%\xf` on Windows, `~/Library/Caches/xf` on macOS, `$XDG_CACHE_HOME/xf` or `~/.cache/xf` on Linux):
  - `compiled/`: Fingerprinted compiled project graphs for faster startup.
  - `changed/`: Cached merge-base compile snapshots for branch diff/impact checks.
  - `costed/`: Cached commit compile snapshots for query-cost comparisons.
  - `dbt/`: Per-project dbt parse/build artifacts and logs kept outside your project directory.
  - `bin/` (Windows): Content-hashed copies of `xf.exe` run by `xf serve` so package upgrades can replace the installed binary cleanly.
  - `login-env.json` (macOS `xf.app` only, mode `0600`): Cached login-shell environment variables for Dock/Spotlight launches.
  - Embedded Neovim runtime files if you use Neovim inside `xf web`'s terminal.
- **OS temporary directory** (`%TEMP%` on Windows, `$TMPDIR` or `/tmp` on macOS/Linux):
  - Per-project engine sockets/lock files (macOS/Linux), engine `.log` files, and temporary Git base-branch snapshots during diff compilation.
- **Inside your project directory (when used):**
  - `.xf/config.json`: Project-level `xf` settings.
  - `.xf/tmp/`: Project-scoped scratch SQL files, `runs.json` (last 5 scratch run queries/metadata, no rows), and `meta.json`.
  - `.xf/inspector/filters.json`: Saved dependency-inspector filters.
  - `.xf/worktrees/`: Git worktrees created from `xf web` (including Windows copies of `.df-credentials.json` / `profiles.yml` if present).
- **OS trash:** Project files deleted and Git changes discarded via `xf web` are moved to your operating system's trash/recycle bin rather than permanently erased immediately. (Deleted scratch queries are removed directly, and removed worktrees use `git worktree remove`, skipping the trash.)
- **Browser storage (`xf web`):**
  - `localStorage` and `sessionStorage` on your local origin (`http://127.0.0.1:<port>`) store UI preferences (theme, layout, panel sizes, expanded folders) as well as tab handoff state, unsaved source/draft text, scratch SQL, and cached query result rows. An `xf_token` cookie is set only when remote/proxy token auth is enabled.
- **Optional user-initiated integrations:**
  - `xf skills install` writes agent skill files to your local coding-agent directories (such as `~/.claude/skills`, `~/.agents/skills`, `~/.gemini/config/skills`, or `~/.cursor/skills`).
  - `xf app install` (macOS) creates `~/Applications/xf.app`, and macOS WebKit/AppKit stores standard app data in `~/Library/WebKit/dev.xf.app`, `~/Library/Caches/dev.xf.app`, and `~/Library/Preferences/dev.xf.app.plist` (plus `~/Library/WebKit/xf` and `~/Library/Preferences/xf.plist` when `xf app` is run outside the app bundle).

---

## 7. Retention and Deletion

`xf` retains no data on publisher infrastructure. Local files remain on your machine until you delete them or `xf` removes ephemeral runtime files:

- Active `xf web` instance files (`web/*.json`) are removed when `xf web` exits; temporary Git base snapshots are removed after diff compilation; per-project `xf serve` processes exit ~5 seconds after the last client disconnects.
- Data processed by Google Cloud, Databricks, Snowflake, GitHub, or GitLab (such as BigQuery job history or CI PR comments) is retained and deleted according to your own policies and settings in those platforms.

### How to delete local data

1. **Close running clients and stop engines:** First close `xf web` windows/tabs, `xf.app`, and any editors running `xf lsp` (otherwise running clients can recreate state files), then run `xf stop` to halt all background engines.
2. **Forget a remembered project:** Press `Delete` (or click **forget**) on a project in `xf web`'s project picker, or delete its JSON file in `sessions/`. Note that **forget** removes only the project's session entry—it does not delete its run history (`runs/`) or compile caches.
3. **Clear run history:** Use the clear-history control in `xf web`'s Runs panel, or delete files in `<state>/xf/runs/`.
4. **Remove saved forge tokens:** Click **remove** next to a host in `xf web` Settings, or delete `tokens.json`.
5. **Remove all local `xf` data:** After closing clients and running `xf stop`, delete (adjusting for `$XDG_CONFIG_HOME` or `$XDG_STATE_HOME` if you set them):
   - **Windows:** `%AppData%\xf`, `%LocalAppData%\xf`, and any `xf-*.log` files in `%TEMP%`.
   - **macOS:** `~/.config/xf`, `~/.local/state/xf`, `~/Library/Caches/xf`, `~/Applications/xf.app`, `~/Library/WebKit/dev.xf.app`, `~/Library/Caches/dev.xf.app`, `~/Library/Preferences/dev.xf.app.plist`, `~/Library/WebKit/xf`, `~/Library/Preferences/xf.plist`, and any `xf-*` files in `$TMPDIR` / `/tmp`.
   - **Linux:** `${XDG_CONFIG_HOME:-~/.config}/xf`, `${XDG_STATE_HOME:-~/.local/state}/xf`, `${XDG_CACHE_HOME:-~/.cache}/xf`, and any `xf-*` files in `$TMPDIR` / `/tmp`.
   - Also remove any `.xf/` folders in your repositories (including Windows worktree credential copies under `.xf/worktrees/`), empty OS trash if desired, and clear browser site data for `127.0.0.1`.
6. **Uninstall `xf`:** Use your package manager (for example, `winget uninstall AshishAlex.xf`), then remove the directories above if you also want all local configuration and state deleted.

---

## 8. User Controls

You control what `xf` accesses and runs:

- **Credentials:** Revoke or remove credentials at any time (e.g., `gcloud auth application-default revoke`, unsetting `GOOGLE_APPLICATION_CREDENTIALS`, deleting `.df-credentials.json` and any Windows worktree copies, editing `~/.databrickscfg` or `~/.snowflake/connections.toml`, or removing entries from `tokens.json`). Local file editing, offline LSP navigation, and local Dataform compilation work without cloud credentials (`dbt compile` may still require a warehouse connection depending on your project and adapter).
- **Query-history scanning:** Disable downstream-reader query-history scanning on Snowflake and Databricks by setting `queryHistoryDays: 0` in your `xf` config; on BigQuery, omit `queryHistoryProjects` (off by default). To avoid the separate 30-day query-history lookup used by Snowflake/Databricks dbt cost checks, do not run `xf cost`, `xf check`, or the `xf web` cost view on those projects.
- **Offline diagnostics:** Run `xf doctor --no-network` to check local setup without making network requests.
- **Background processes:** Stop all running project engines at any time with `xf stop` (engines also exit automatically ~5 seconds after the last client disconnects).
- **Network exposure:** `xf web` stays bound to `127.0.0.1` unless you explicitly pass `--allow-host`.
- **Remembered projects, run history, and caches:** Forget individual projects, clear run history in `xf web`, or delete the state/cache directories at any time.
- **Opt-in integrations:** Dataform API runs, `xf init`, CI PR comments (`xf check --comment`), agent skills (`xf skills install`), and updates (`xf update`) run only when you invoke or enable them.

---

## 9. Changes and Contact

Updates to this privacy policy will be published in this file (`PRIVACY.md` in the `ashish10alex/xf` repository), with full revision history available in Git.

For privacy questions or requests, please open an issue at <https://github.com/ashish10alex/xf/issues>.
