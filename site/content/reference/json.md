+++
title = "JSON Output"
description = "Machine-readable schemas for commands with --format=json."
weight = 40
+++

# JSON Output

Read-only and preview commands accept `--format=json` (ADR 0031). The flag is per command, not global, and every document carries an integer `schema_version` (currently `1`). Fields are only added within a version; removing or changing a field's meaning requires a new version.

Machine output goes to stdout and nothing else does: progress, warnings, `--summary`, and `--dry-run` plans stay off stdout. Exit codes are unchanged; a command that needs attention still exits non-zero, and the JSON document names the reasons in its `attention` array.

Optional fields (`base`, `ref`, `stored`, `remote_head`, `pr_number`, `pr_url`, `upstream`, `remote_url`, `error`, `created_at`, `branch` where noted) are omitted when absent rather than emitted as `null`. Collections are always arrays. Workspaces are ordered by name, repos keep the order recorded in the workspace, and main clones keep discovery order. Absolute paths are printed as stored; no ANSI escapes appear.

## `wtg status --format=json`

`wtg status --format=json` returns the main repo clones and every discovered workspace, including indexed workspaces whose directory or state file is missing. `wtg status <workspace>... --format=json` returns only those workspaces and an empty `repos` array.

| Field | Type | Notes |
|---|---|---|
| `schema_version` | integer | `1` |
| `repos` | array | main clone entries, same object shape as `wtg repo status` |
| `workspaces` | array | workspace entries |
| `attention` | array of strings | reasons needing attention, e.g. dirty repo, branch mismatch, missing state |

Workspace object:

| Field | Type | Notes |
|---|---|---|
| `name` | string | workspace name |
| `path` | string | workspace root path |
| `branch` | string | omitted when the workspace is only known from a missing index entry |
| `created_at` | string | RFC 3339; omitted when unknown |
| `go_workspace` | boolean | whether wtg wrote a `go.work` |
| `missing` | string | `directory missing` or `state missing`; omitted for a loaded workspace |
| `repos` | array | workspace repo entries; empty array for a missing workspace |
| `drift` | array of strings | go.work version drift notes; omitted when none |

Workspace repo object:

| Field | Type | Notes |
|---|---|---|
| `name` | string | repo short name |
| `repo_path` | string | main clone path |
| `worktree_path` | string | worktree or symlink path |
| `kind` | string | `worktree`, `symlink`, or `read_only` |
| `branch` | string | checked-out branch (`""` for detached HEAD or a symlink) |
| `base` | string | recorded base branch; omitted when absent |
| `clean` | boolean | omitted for symlinks or when status failed |
| `modified` | integer | non-untracked changes |
| `untracked` | integer | untracked files |
| `ahead` | integer | commits ahead of upstream |
| `behind` | integer | commits behind upstream |
| `read_only` | boolean | true for a read-only member |
| `ref` | string | pinned/followed ref for a read-only member; omitted when absent |
| `error` | string | status failure message; omitted on success |

## `wtg repo status --format=json`

Returns `{ "schema_version": 1, "repos": [...], "attention": [...] }`. Each repo object has `name`, `path`, `branch`, `default_branch` (omitted if unknown), `clean` (omitted on status error), `modified`, `untracked`, `ahead`, `behind`, `upstream` (omitted when absent), `remote_url` (omitted when unavailable), and `error` (omitted on success).

## `wtg repo default-branch --format=json`

Returns `{ "schema_version": 1, "repos": [...], "attention": [...] }`. Each repo object has `name`, `path`, `source` (`override`, `remote`, `local`, or `unknown`), `branch` (omitted when unknown), `stored` (configured value, omitted when absent), `stale` (true when `origin/HEAD` disagrees with the stored value), `remote_head` (the branch `origin/HEAD` points at, omitted when not stale), and `error` (omitted on success).

## `wtg land --format=json`

Returns `{ "schema_version": 1, "workspace": "...", "branch": "...", "dry_run": true|false, "repos": [...], "attention": [...] }`. Each repo object has `name`, `outcome` (`ok`, `planned`, `skipped`, `attention`, or `failed`), `message`, `pr_number` (omitted when none), and `pr_url` (omitted when none). `--dry-run --format=json` reports planned actions with `dry_run: true`.

## `wtg path --format=json`

Returns `{ "schema_version": 1, "path": "/absolute/workspace/path" }`.
