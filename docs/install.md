# Installing xf

xf is a single executable.

## What you need

- For Dataform, the `dataform` CLI (`npm i -g @dataform/cli`).
  For dbt, dbt-core 1.x with the BigQuery adapter (`pip install dbt-core dbt-bigquery`) or dbt v2 (`brew install dbt-labs/dbt/dbt`).
- `gcloud`, logged in for Application Default Credentials ([below](#log-in-to-gcp)).
- macOS, Linux or Windows 10 22H2 / 11 (x64 or ARM64; see [Windows](windows.md)).

## Install

On Windows, with PowerShell (no admin rights needed; Scoop and release zips are in [Windows](windows.md#xf-on-windows)):

```powershell
irm https://xf.dataformtools.com/install.ps1 | iex
```

> **Note:** `winget install AshishAlex.xf --scope user` is pending approval on [`microsoft/winget-pkgs#471827`](https://github.com/microsoft/winget-pkgs/pull/471827) and won't work until that PR merges.

On macOS, with [Homebrew](https://brew.sh):

```bash
brew install --cask ashish10alex/tap/xf
```

On macOS or Linux without Homebrew, the install script puts the latest release in `~/.local/bin` (`XF_INSTALL_DIR` picks another folder) after checking it against the release's checksums, and adds that folder to your shell profile (`XF_NO_MODIFY_PATH=1` skips that):

```bash
curl -fsSL https://raw.githubusercontent.com/ashish10alex/xf/main/scripts/install.sh | sh
```

With Go 1.26+ (Go 1.21+ downloads the 1.26 toolchain itself), into `$GOBIN` (by default `~/go/bin`):

```bash
go install github.com/ashish10alex/xf/cmd/xf@latest
```

Or download an archive for your OS and architecture from the [releases](https://github.com/ashish10alex/xf/releases) and put `xf` on your `PATH`.

Make sure the folder xf is in is on your `PATH`, since neovim starts `xf lsp` from it.

## Next step

If you have only used Dataform in the Google Cloud console, run `xf web` anywhere and choose *From Google Cloud*: it sets up what is missing, downloads your repository and opens it ([more](xf-web.md)).

With a Dataform or dbt project on your computer, go to it and run either:

```bash
xf web     # open the project in your browser
xf doctor  # check your setup
```

`xf doctor` lists what is ready and what is missing, with the command that fixes it.
In a Dataform project it makes the same checks as `xf check`: the Dataform CLI, `@dataform/core`, the base branch, the prod project, your Google sign-in, BigQuery and Data Lineage.
`xf web` opens a Dataform project before anything else is installed, and [lists what is missing](xf-web.md), from Git to the Dataform CLI, with a button that runs each command.
`xf` alone prints the main commands, and `xf help` all of them.

## Build from source

Clone the repo and run `go install ./cmd/xf` (or `just install`, with [`just`](https://github.com/casey/just)).

## Update

Run `xf update` (or `xf --update`).
It updates xf the way it was installed: `brew upgrade --cask` for Homebrew, `go install …@latest` for Go, and otherwise replaces `xf` with the latest release after checking it against the release's checksums.
A build from source says to pull and rebuild instead.
Then the new xf updates the [agent skills](checks.md#agent-skill-for-cost-and-impact) xf installed.
The neovim plugin warns you if the `xf` on your `PATH` is older than the plugin.

## Log in to GCP

Dry runs, table hovers and API runs call GCP as you, through Application Default Credentials, which are separate from your `gcloud` login:

```bash
gcloud auth application-default login
```

xf picks up a new login without a restart.
`dataform run` uses the Dataform CLI's own credentials, so a Dataform project also needs a `.df-credentials.json` (`dataform init-creds`).
