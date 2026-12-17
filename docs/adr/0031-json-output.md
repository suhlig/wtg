# ADR 0031: Machine-readable output with `--format=json`

- Status: Accepted
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg status`, `wtg repo status`, and `wtg land` print human tables. There is no machine-readable form. Scripts and AI agents therefore either parse styled text, reimplement wtg's logic with git, or scrape the `--summary` output. [Worktrunk](https://worktrunk.dev) exposes `--format=json` on `list`, `switch`, `remove`, and `prune`, with documented fields and stable behavior, and its agent integrations rely on it. wtg already has a recorder at the git, `gh`, and filesystem boundaries ([ADR 0020](0020-command-summary.md), [ADR 0021](0021-dry-run.md)); the missing piece is a stable description of the result, not of the commands.

## Problem

Provide a stable, documented, machine-readable representation of the information wtg already computes, so that scripts and agents do not depend on ANSI tables or on internal file formats.

## Intent

```sh
wtg status --format=json
wtg repo status --format=json
wtg land --dry-run --format=json
wtg pick --format=json
```

```json
{
  "schema_version": 1,
  "workspaces": [
    {
      "name": "my-feature",
      "path": "/home/me/spaces/my-feature",
      "branch": "my-feature",
      "created_at": "2026-12-13T10:00:00Z",
      "go_workspace": true,
      "repos": [
        {
          "name": "github.com/org/api",
          "repo_path": "/home/me/repos/github.com/org/api",
          "worktree_path": "/home/me/spaces/my-feature/github.com/org/api",
          "kind": "worktree",
          "branch": "my-feature",
          "base": "main",
          "clean": true,
          "ahead": 2,
          "behind": 0,
          "read_only": false,
          "ref": ""
        }
      ]
    }
  ]
}
```

## Decisions

### D1. A `--format` flag on read-only and preview commands first (decided)

`--format=table|json` starts on `status`, `repo status`, `path` (where JSON is a one-field object or unnecessary), `land --dry-run`, and `pick`. Mutating commands gain it later, when their result sets are settled. `--format` is a flag on the command, not a global setting, so each command can define its own schema.

### D2. One schema per command, with a version (decided)

Each command documents its own top-level object and carries `schema_version` as an integer. Fields are stable; additions are allowed within a version, removals or meaning changes require a new version. The schema is published under `site/content/reference/` and covered by golden tests. This mirrors the way [`docs/public/schema/`](https://github.com/max-sixty/worktrunk/tree/main/docs/public/schema) publishes worktrunk's JSON schemas.

### D3. The table and the JSON encoder share one data structure (decided)

Commands already build rows from `state.Space`, `state.RepoEntry`, and per-repo results. The JSON encoder must consume the same structs, with explicit conversion functions only where the table flattens or hides fields. This prevents the “JSON says clean, table says dirty” class of bug and makes `--format=json` a view, not a second implementation.

### D4. Deterministic output (decided)

Workspaces are ordered by name; repos keep the order recorded in the space; per-repo results keep repo order. Timestamps are RFC 3339 and only included when they are part of the data (`created_at`), never as a “generated at” field by default. Absolute paths are printed as stored. No ANSI escapes, no spinners, no progress on stdout.

### D5. Machine output goes to stdout; everything else goes to stderr (decided)

Progress, warnings, and the `--summary`/`--dry-run` plan stay on stderr. A consumer can parse stdout without filtering. Commands that already write only a path to stdout (`wtg path`) keep that behavior; a JSON mode is additive.

### D6. Null and omitted fields have a rule (decided)

Optional fields (`base`, `ref`, `marker`, `pr_number`, `ci_status`) are omitted when absent, not `null`, so consumers can use presence checks. Collections are always arrays, never `null`. This is the smaller of the two schema choices and is easier to document.

### D7. Exit codes are unchanged (decided)

`--format=json` changes representation, not semantics: a run that leaves a repo needing attention still exits non-zero, and the JSON includes an `attention` array naming the reasons. A consumer that only reads stdout must also read the exit code.

## Open questions

- Should mutating commands (`new`, `add`, `remove`, `delete`, `land`) emit a result object, or is a plan plus a final status enough? Agents will want the created paths and PR URLs, so a result object is likely necessary.
- Should `land` stream JSON Lines per repo, or emit one object at the end? Streaming is better for long parallel runs but complicates error handling and ordering.
- Is a JSON Schema file wanted, and should it be generated from Go structs or hand-written and tested?
- How should `always.secrets` paths be represented? They are local paths and may reveal filenames; the existing `--summary` already prints commands, but JSON should stay minimal.
- Should there be a `--format=ndjson` for `status` with many workspaces?

## Alternatives considered

- **A single global `--json` flag.** Simple to type, but forces one schema across commands with very different results and makes future compatibility harder.
- **Document the state YAML files as the API.** They are an internal index, not a contract, and ADR 0022 D3 says losing them costs convenience only. Making them public would freeze the wrong thing.
- **Let agents parse the tables.** Brittle, color-dependent, and hostile to column-width changes ([ADR 0037](0037-terminal-width-and-minimal.md), postponed).

## Consequences

- Scripts and agents get a stable surface without reimplementing wtg.
- Each command carries a schema and golden tests, which is real maintenance.
- The table renderer and JSON encoder must be kept in sync by sharing structs.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

JSON output describes state that already exists in git and in wtg's local index. It adds no repository or remote artefact. The commands remain expressible as git and `gh`; the JSON is a convenience for tools that would otherwise scrape.

## Follow-ups

- Decide the schema for `land` and the mutating commands.
- Add `schema_version` and golden fixtures under `internal/cmd/testdata/`.
- Document the schemas in `site/content/reference/`.
