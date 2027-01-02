# xf

**Ship reliable data pipelines.**
Catch breaking column changes and runaway query costs before you merge, for [Dataform](https://github.com/dataform-co/dataform) and [dbt](https://www.getdbt.com/) on BigQuery, Databricks and Snowflake.

[Website](https://xf.dataformtools.com) · [Live demo](https://xf.dataformtools.com/#web) · [Docs](#docs)

<a href="https://youtu.be/Fail1Eszch8"><img src="docs/images/launch-video.webp" width="560" alt="Watch the xf launch video (0:57)"></a>

## Install

```bash
brew install --cask ashish10alex/tap/xf                  # macOS
curl -fsSL https://xf.dataformtools.com/install.sh | sh  # macOS, Linux
irm https://xf.dataformtools.com/install.ps1 | iex       # Windows
go install github.com/ashish10alex/xf/cmd/xf@latest      # Go
```

Then, in your Dataform or dbt project:

```bash
xf web     # open the project in your browser
xf doctor  # check your setup, and how to fix what is missing
```

If you have only used Dataform in the Google Cloud console, run `xf web` and choose *From Google Cloud*: it sets up what is missing and downloads your repository.
[Installing xf](docs/install.md) has the requirements and other options.

## Use

In a project, on the branch to check:

```bash
git fetch origin main  # xf compares with the merge-base, and never fetches
xf impact              # who still reads the columns your branch drops or retypes
xf cost                # what the changed actions scan, and cost
xf check               # both, as a pull request comment and CI gate
xf web                 # the project in your browser
```

The checks never run your models: they dry run your SQL and read metadata.
On BigQuery, dry runs are free, but when a branch drops, retypes or deletes something, `xf impact` and `xf check` also run a small billed query on `INFORMATION_SCHEMA.VIEWS` to find the views that read it.
On Databricks and Snowflake, column impact uses your SQL warehouse, which bills while it runs.

## Docs

- [Checking a branch](docs/checks.md): `xf impact`, `xf cost`, `xf check`, CI and the agent skill
- [Running and branches](docs/running.md)
- [xf web](docs/xf-web.md)
- [dbt projects](docs/dbt.md)
- [Settings and API runs](docs/settings.md)
- [neovim](docs/neovim.md) · [Rex](contrib/rex/README.md) · [Windows](docs/windows.md) · [Troubleshooting](docs/troubleshooting.md)
- [Development](docs/development.md) · [Privacy](PRIVACY.md)

MIT [License](LICENSE).
