# Troubleshooting

- **Something is missing, and you don't know what**: run `xf doctor` in the project.
  `xf cost` and `xf impact` print the same checklist when the setup stops them.
  In a Dataform project `xf web` lists the steps left, with a button that runs each one.
- **`xf: not a Dataform or dbt project: …`**: run xf in the project, or in a folder inside it such as `definitions/` or `models/`, or pass `--dir` with the project's root.
  xf looks in the folders above up to the top of the Git repository; outside Git, run it in the project's root.
- **`… is both a Dataform and a dbt project`**: pass `--backend dataform` or `--backend dbt`.
- **A dbt project shows `not compiled`**: you're on dbt v2 and the project has `on-run-start` or `on-run-end` hooks; see [dbt projects](dbt.md#dbt-projects).
- **A property graph is missing, and `graph.yaml` has a warning**: your Dataform CLI is older than 3.0.65, which skips `graph.yaml` without an error; upgrade it (`npm i -g @dataform/cli@latest`). Property graphs also need `dataformCoreVersion` 3.1.4 or later, and an older core says so with a compile error.
- **Dry runs say to log in**: run `gcloud auth application-default login` ([Log in to GCP](install.md#log-in-to-gcp)).
- **`xf impact` in CI says `neither origin/main nor main exists`, or finds no common ancestor**: the job fetched too little history; fetch the default branch (`fetch-depth: 0`).
- **xf compares with `main`, and your default branch is another**: `git remote set-head origin --auto` has Git ask origin which it is, and xf follows it. Or set `defaultBranch` in `.xf/config.json`, which always wins; once `origin/HEAD` is set, `xf init` adds it there for your team if the file has none.
- **Column impact says "no access to Data Lineage"**: enable the Data Lineage API in the tables' project and ask for `roles/datalineage.viewer`; xf web's Checks page has a button that copies the request.
  With user credentials, the quota project in your ADC file (`gcloud auth application-default set-quota-project`) needs the API enabled too.
- **No `xf` client in `:checkhealth vim.lsp`**: check that `xf` is on the `PATH` neovim sees (`:!which xf`; on Windows, `Get-Command xf` in PowerShell), and that the buffer is inside a directory with `workflow_settings.yaml` (or `dbt_project.yml`).
- **"the xf on PATH is older than this plugin"**: update xf as you installed it ([Update](install.md#update)), then run `:lsp restart`.
- ***From Google Cloud* finds no repositories, or can't list them**: check the project's ID, which is not always its name, and ask an admin of that project for *Dataform Viewer* (`roles/dataform.viewer`).
  If it says the Dataform API isn't enabled, follow its link to enable it.
- **A download says the Git host wants you to sign in**: Google Cloud's connection to Git is its own, and your computer needs one too.
  Follow the steps it shows for that host, then *Try again*; for an organization with single sign-on, the token or key may need to be authorized for it.
- **Copying (`y`) does nothing on Linux**: install `xclip`, `xsel` or `wl-clipboard`.
- **The engine misbehaves**: it logs to `xf-<hash>-<tool>-<variant>-v<n>.log` in `$TMPDIR` (or `/tmp`), next to its socket; on Windows, in `%TEMP%` (`Get-ChildItem $env:TEMP\xf-*.log`).
  `xf stop` stops every engine you run, and the next `xf` starts a fresh one.
- **Windows: upgrading fails with "Access is denied"**, or `just install` can't remove an old `xf.exe.old-…`: an xf is still running.
  Run `xf stop` and close what it lists ([Upgrading](windows.md#upgrading)).
- **Windows: `xf` isn't recognised**: its folder isn't on your `PATH` (`$env:Path -split ';'` lists it), or the terminal was opened before you added it.
- **Windows: `xf.exe` vanished**: Windows Defender may have quarantined it ([Running a downloaded `xf.exe`](windows.md#running-a-downloaded-xfexe)).
