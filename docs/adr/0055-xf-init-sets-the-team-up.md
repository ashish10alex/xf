---
status: accepted
---

# xf init sets the team up, with prod from a release configuration

`xf init` saved `dataformRepo` and `dataformLocation`, which only API runs need, and stopped when there was no `origin`.
It didn't ask for the setting the checks warn about: without `prodCompilerOptions` they may compare with dev tables.
It now works out the settings a Dataform project's team shares, shows each with where it came from, and asks before saving them to `.xf/config.json`:

- **`prodCompilerOptions`** from the repository's release configurations, read with the Dataform API.
  One in use is suggested; of several the user picks; with none, or none that can be read, it asks for the prod project.
  "default" saves `""` (the default targets are prod, ADR 0037), and "skip" leaves it unset.
- **`defaultBranch`** from `origin/HEAD`.
- **`dataformRepo` and `dataformLocation`**, as before, once GCP has a repository of the `origin` remote's name.

**A release configuration becomes flags.**
Each override of its `codeCompilationConfig` with a `dataform compile` flag is written as that flag, in the one string ADR 0037 kept.
Overrides with no flag (`pipelineConfig`, `builtinAssertionNamePrefix`, notebook options, a field the API adds later) are named to the user, not dropped quietly.
So is a var with a comma or an equals sign: the CLI splits `--vars` on both, with no escape.
Disabled configurations are left out.

**What can't be worked out is skipped, with why.**
No `origin`, no repository, no sign-in or no `dataform` CLI costs the keys that need it, and the rest are saved.
The CLI is needed only for a project with a `dataform.json`; `workflow_settings.yaml` is read.

**An existing file is kept.**
Only keys it lacks are offered, and its other keys stay as written.
A flag that contradicts the file is an error.
`--force` replaces the file, and names the keys that go.

**Nothing is asked without a terminal, in CI or with `--yes`, and no prod is guessed.**
Prod is then saved only from `--prod-compiler-options` or `--release-config`.
A release configuration found but not named by a flag is printed and left unset.
Settings left unset don't change the exit code.

**The user's own config isn't copied into the team's file.**
It applies to every project, so its `prodCompilerOptions` may be another project's prod.

**xf web's prod form offers the same release configurations.**
It asks for them once the form is open and doesn't wait.
A line under the boxes names each with its flags and a *use* button; nothing is filled in until it is clicked, and the offers go once something else is typed.
On the settings page they show only where the project's file doesn't set the key.
This amends ADR 0037, which suggested no prod project.

## Why

ADR 0037 turned down suggestions drawn from names, or from every project a login sees: both are guesses.
A release configuration is what Dataform itself compiles for scheduled runs, so it says where prod builds, flags included.
It can still be a staging one, so a person, or a flag, says it is prod.

A wrong prod is worse than none: the reports say when the setting is unset, but not when it names the wrong tables.

## Considered options

- **Saving the only release configuration in unattended runs,** with a note: one flag fewer, but a staging configuration would become the team's prod with nobody looking.
- **Compiling with the options before saving,** as the form's dialog does: catches a mistyped flag, but slows the first command a user runs and fails in a clone without `node_modules`.
- **Filling the form's boxes in by itself:** a click fewer, but it races with typing, and a value nobody picked looks like one somebody did.
- **New config keys for the overrides with no flag:** ADR 0037's reasons against a second way to say prod still hold.
- **A non-zero exit when a setting is left unset:** scripts would notice, but so would every project without release configurations.

## Consequences

- `xf init` on a project that has the file exits 0 and adds to it; it used to exit 1.
- In a terminal it asks before writing; it used to write at once.
- The release configuration's fields come from the API's public description. They haven't been read from a real one yet, so each is decoded on its own and one that isn't as described is named rather than failing the rest.
