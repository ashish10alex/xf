---
status: accepted
---

# xf web completes and checks a project's YAML from JSON Schemas, with an engine of its own

The source pane completes, explains and checks `workflow_settings.yaml` and dbt's YAML files as they are typed.
What each file takes is data, in JSON Schemas under `internal/yamlschema/schemas`; `internal/yamlschema` reads them, and the page asks it as it asks for SQL's completions.

- **dbt's schemas are dbt-labs/dbt-jsonschema's**, copied unchanged (Apache-2.0, its licence beside them), from the commit the `dbt-schemas` recipe in the `justfile` names.
  They are what dbt Studio checks these files with.
- **Dataform's is ours**, as there is none to copy: written from `@dataform/core`'s protos and checked by compiling with the CLI.
  Where core does something surprising (`disableAssertions: no` counts as true) the key's description says so.
- **A dbt file is marked only where both of dbt's schemas bear it out** (`latest`, dbt v1, and `latest-fusion`, dbt v2).
  Over 436 YAML files of 14 public dbt projects, each schema alone gave hundreds of false alarms; together, and with a few places they are known to be silent about (a test's arguments, a key missing), they give one mark, a real typo.
  So what v2 alone refuses (a custom config key) isn't marked.
  The marks are warnings: dbt v1 warns about most of them and goes on.
- **Where the cursor is comes from the indentation of the lines**, not from a parse: a file being typed is rarely whole YAML.
  The check does parse it (`go.yaml.in/yaml/v3`, for its line and column numbers).
- **It is in Go, on the server.** The page gets only the calls to it, and `xf lsp` can use the same package later.

## Considered options

- **A JavaScript validator and YAML parser in the page** (ajv, or Monaco's yaml-language-server): far past the first-load budget, and the LSP would need a second one.
- **A Go JSON Schema library**: it says valid or not, with errors by schema path. Completion and hover need to walk the schema by the file's path anyway, and a useful message for an `anyOf` (most of dbt's keys) needs the closest branch, which is most of the work.
- **dbt's own parse** for the errors: it takes seconds and needs a saved file and a profile. xf still shows its errors after a save.
