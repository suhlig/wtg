# ADR 0038: A `wtg statusline` for shells and agents

- Status: Rejected (not needed)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

wtg has a rich `status` table but no compact, single-line summary. Shell statuslines, tmux bars, and agent UIs want one line that answers “where am I, is anything dirty, am I ahead or behind, is a read-only member drifting?” [Worktrunk](https://worktrunk.dev) ships `wt list statusline` with `table`, `json`, and a Claude Code mode that reads context from stdin, and its agent plugins display branch activity. wtg ships skills for agents but no statusline surface.

## Problem

Expose the state of the current workspace in one line, cheaply enough to run on every prompt or status refresh, without requiring a table parser.

## Intent

```sh
wtg statusline
# my-feature  api+ web  ↑2↓1  ◇1  🚧

wtg statusline --format=json
wtg statusline --full          # include PR/CI once available
wtg statusline other-feature
```

## Decisions

### D1. A dedicated `wtg statusline` command (proposed)

The command takes an optional workspace (default: infer from cwd, as other commands do) and writes exactly one line to stdout. It accepts `@` and `-` once [ADR 0035](0035-name-shortcuts.md) lands. It does not print a trailing blank line or a section header. `--format=table|json` starts here; a `claude-code` mode can follow [ADR 0031](0031-json-output.md).

### D2. The default line is local and cheap (proposed)

The default fields are: workspace name, effective branch, a compact per-repo state (`api+` for dirty, `web` for clean, `◇` for read-only), ahead/behind against the base, and the marker from [ADR 0044](0044-workspace-vars-and-markers.md) when set. It reads only local git state and wtg's state file. It never calls `gh` and never fetches.

### D3. `--full` adds network-backed fields with a visible fallback (proposed)

`--full` adds PR numbers and CI status once [ADR 0033](0033-pr-aware-workspaces.md) exists. The network result is cached with a short TTL (as worktrunk caches CI status) so a prompt does not block on the forge; a stale or unavailable value is shown as `…` or omitted, never as a false “clean”. `--offline` forces the local view.

### D4. Exit status does not break the host (proposed)

`wtg statusline` exits `0` for any valid workspace, including a dirty or diverged one, because statuslines and prompts often treat non-zero as a rendering failure. An unknown workspace, an unreadable state file, or invalid arguments exit non-zero. Errors are written to stderr, never to the one-line stdout.

### D5. Formatting follows the global color and width rules (proposed)

Color follows [ADR 0032](0032-no-color-and-non-tty.md); `NO_COLOR=1` and a piped stdout produce plain text. Width follows [ADR 0037](0037-terminal-width-and-minimal.md): the line is truncated with `…` to the terminal width, and `--format=json` is never truncated. A `--minimal` variant may omit the per-repo detail.

### D6. The JSON form is the same data as the table (proposed)

`--format=json` emits the fields the table uses, with stable names and the same omission rules as [ADR 0031](0031-json-output.md). This is what an agent integration should consume; the table is for humans. A future `claude-code` mode can accept the host's JSON context on stdin, as worktrunk does, but that is a separate decision.

## Open questions

- Should the default line include the workspace *path*? It is long and usually inferable; omit it and offer it in JSON.
- Should the statusline show the main clone's branch when the current directory is not in a workspace? A separate `wtg repo statusline` or a `--repo` mode may be cleaner.
- What TTL should network fields use, and should the last value survive an offline run? Prefer showing the cached value with a dim marker over dropping it.
- Should agents get a machine-readable “attention” list (dirty, unpushed, drift) rather than parsing symbols? Yes; include it in JSON.
- How does this compose with the existing skills in `skills/wtg`? The skill can call `wtg statusline --format=json` instead of `wtg status`.

## Alternatives considered

- **Make `wtg status` print one line with a flag.** Conflates a detailed audit with a prompt primitive and makes width behavior harder to reason about.
- **A shell prompt function that calls `git status` per repo.** Reimplements wtg's workspace model and gets read-only members and drift wrong.
- **Only JSON, no human line.** Cheap for agents but useless in a prompt without a formatter.

## Consequences

- Users and agents get a fast, stable summary without parsing the status table.
- The command must stay fast: no network by default, a bounded number of git calls, and a cache for `--full`.
- The output becomes a public surface and needs golden tests for dirty, ahead/behind, read-only, and marker cases.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The statusline reads state that already exists and writes nothing. It adds no repository or remote artefact, and the underlying facts remain available with plain git.

## Follow-ups

- Define the exact table and JSON fields with golden tests.
- Add a `wtg statusline` recipe to the skills and the docs.
- Decide whether a `claude-code` format that reads stdin is in scope.
