# ADR 0045: Workspace state lives with the workspace

- Status: Accepted (high priority)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

[ADR 0004](0004-state-persistence.md) stores `state.Space` in `$XDG_DATA_HOME/wtg/spaces/<name>.yaml`. It chose a location outside the workspace so that an external `rm -rf` of the workspace could still be detected: the state file would survive and wtg could report missing worktrees. That rationale is sound, but the store has become a singleton data home for every workspace, and it makes a workspace depend on a file that is not part of it. [Worktrunk](https://worktrunk.dev) keeps its state in the thing it describes — a single repository's git config — because its unit is one repo. wtg's unit is a cross-repo workspace, so the direct analogue is not "an anchor repo's git config" but "the workspace directory".

## Problem

Keep each workspace's state with the workspace, so it is self-describing, deletable with the directory, and not dependent on a global registry, while preserving ADR 0004's ability to report a workspace that was deleted outside wtg.

## Intent

```
~/spaces/my-feature/
  .wtg/
    state.yaml          # authoritative Space record
  api/
  web/
  go.work
```

```sh
wtg state show my-feature
wtg state migrate        # one-time move from ~/.local/share/wtg/spaces
wtg state reindex        # rebuild the cache after deleting it
wtg state forget old     # drop a hand-deleted workspace from the index
```

## Decisions

### D1. The authoritative file is `<workspace>/.wtg/state.yaml` (decided)

`state.Space` moves into a private `.wtg` directory at the workspace root, mode `0750`, file mode `0600`. The schema is the existing `state.Space`, with `schema_version: 1` added; existing fields keep their names and `omitempty` rules, so a migrated file loads without a rewrite. The workspace is not a repository, so this is still user-local data under [ADR 0022](0022-no-tool-dependency.md): it is not tracked, pushed, or shared with collaborators.

`.wtg` is excluded from `go.work` generation (it has no `go.mod`), from `always.files` and `always.secrets`, from any future copy-on-write seeding ([ADR 0043](0043-copy-on-write-seeding.md), rejected), and from repo discovery ([ADR 0005](0005-repository-discovery.md)). `wtg delete` removes consented leftovers first, then the state file and the `.wtg` directory if it is empty, and then the workspace root. If removing the root fails, the workspace state (and its index entry) is saved again so a rerun can finish the deletion.

### D2. An XDG cache index preserves discovery and ADR 0004's warning (decided)

A small index at `$XDG_STATE_HOME/wtg/index.yaml` (default `~/.local/state/wtg/index.yaml`) maps a workspace name to its path and creation time:

```yaml
schema_version: 1
workspaces:
  my-feature:
    path: /home/me/spaces/my-feature
    created_at: 2026-12-13T10:00:00Z
```

The index is a cache, never the source of truth. `wtg state reindex` rebuilds it by scanning `spaces.root_dir` for `.wtg/state.yaml`; commands that resolve a workspace through the current directory or `--path` update it. If the detail file is missing, `wtg status` reports the workspace from the index as "directory missing" or "state missing", and `wtg state forget` removes the entry. This keeps ADR 0004's reason for having a record outside the workspace without making XDG authoritative. Deleting the index is safe: in-root workspaces are found by scanning, and out-of-root workspaces are found when the user is inside them or names them, then re-indexed.

### D3. Resolution order is local, index, legacy (decided)

`state.Load(name)` resolves in this order: `<indexed path>/.wtg/state.yaml`, then the index entry (to locate the directory and report a missing file), then the legacy XDG file. Local wins; a difference is reported, not silently merged.

`state.List()` scans `spaces.root_dir` at depth 1 for `.wtg/state.yaml`, adds index entries, deduplicates by canonical path, and reports duplicate names. A workspace whose directory exists but whose `.wtg/state.yaml` is missing is reported, not reconstructed silently: reconstruction from `go.work` and `git worktree list` cannot recover symlink and read-only flags. A `--path` workspace outside `spaces.root_dir` is found through the index or the current directory; if both are lost, `wtg status` from inside it still works and re-indexes it.

### D4. Migration is explicit, idempotent, and reversible for one release (decided)

`wtg state migrate [--dry-run]` reads every legacy XDG file:

- If the workspace directory exists and is writable, write `.wtg/state.yaml`, update the index, and leave the legacy file in place for one release.
- If the directory is missing, keep the legacy file, report the workspace, and suggest `wtg state forget`.
- If a local file already exists, local wins and a difference is reported.

Normal commands read the legacy file as a fallback during the compatibility window. A mutating command that touches a legacy-only workspace (`new`, `add`, `remove`, `delete`) warns and suggests `wtg state migrate` rather than writing a local file implicitly. After one release the fallback is removed; the XDG state files can then be deleted and the index remains. Every state write goes through `trace.FS`, so `--dry-run` and `--summary` show it.

### D5. Paths stay absolute in v1; deriving worktree paths is a follow-up (decided)

`Space.Path` and `RepoEntry.RepoPath` remain absolute. A moved workspace is detected when the file's directory differs from `Path`; `wtg state repair` (a follow-up) rewrites it. `RepoEntry.WorktreePath` is kept as stored for now, even though it is derivable from `Space.Path` and the layout in [ADR 0006](0006-worktree-layout.md); deriving it would make moves cheap but needs proof for symlinks, read-only members, and `--path`, so it is a separate change. This keeps the migration small and `--path`, nested short names, and `always.repos` unchanged.

### D6. Workspace names remain globally unique (decided)

A workspace is addressed by name, so two workspaces with the same name under different roots are an error. `wtg new` pre-flight checks the scan and the index, and `wtg state reindex` reports collisions. This preserves the current CLI contract. Per-root namespaces, if ever wanted, are a separate ADR.

### D7. XDG keeps user config; git config keeps per-clone facts (decided)

`~/.config/wtg/config.toml` and `$WTG_CONFIG` are unchanged: user-wide settings need one home, and XDG config is the right category. `~/.local/share/wtg` no longer holds the source of truth; it holds only legacy state during migration. The index lives in XDG state, which is the right category for a regenerable cache. Per-clone facts stay in git config ([ADR 0040](0040-default-branch-detection.md), `wtg.landStrategy` from [ADR 0019](0019-workspace-land.md)), as worktrunk does.

## Open questions

- Should the index live in XDG state (`~/.local/state/wtg`) or XDG data (`~/.local/share/wtg`)? State is semantically right for a cache; data is where the old files were. Pick one and document it.
- Should `wtg state migrate` run automatically on first use, or only explicitly? Explicit is predictable; automatic is friendlier. A warning plus an explicit command is the safer default.
- Is `.wtg` the right directory name? Check collisions with user files and editor tooling; it is short and unlikely, but a user may already have one.
- Should the local file be YAML (matching the existing schema, no rewrite) or TOML (matching `config.toml`)? YAML is the smaller migration; TOML is more consistent.
- Should `wtg state repair` be part of this ADR or a follow-up for moved workspaces? The proposal keeps it a follow-up.
- How should a workspace on a read-only filesystem behave? Falling back to legacy/XDG with a warning is friendlier than refusing to create.
- Should `status` reindex on every run, or only when entries are missing? Rebuilding every time is simple but scans the root; a TTL or the explicit `reindex` is cheaper.
- Does `wtg delete` remove `.wtg` before the root, and what if removal fails? Remove the state file, then the directory if empty; a leftover `.wtg` keeps the root non-empty and must be reported.

## Alternatives considered

- **Keep XDG (status quo).** Simplest, but the singleton remains and the workspace is not self-describing.
- **Store state in one anchor repo's git config.** There is no natural anchor; the repo can be archived; a copy in each repo diverges.
- **Store state in every repo's git config.** Duplicated, divergent, and invisible when no repo is checked out.
- **A single SQLite database.** Adds a dependency and still has a singleton home.
- **State in `go.work` comments.** `go work` may rewrite the file, and it abuses another tool's format.
- **A `.wtg` directory in each worktree.** Duplicated and tied to branches.

## Consequences

- Workspaces become self-describing and portable, and deleting the directory removes the state.
- `internal/state` gains a locator, a scan, an index, and migration; `Load`, `List`, `Save`, and `Delete` change.
- ADR 0004's rationale is preserved by the index, but the detail of a hand-deleted workspace is gone; the index still reports it and the branches remain recoverable with plain git.
- `.wtg` must be excluded from `go.work`, copy operations, and repo discovery, and needs tests.
- The CLI gains a `state` command group; `wtg status` and `wtg delete` gain missing-state handling.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The state file lives in the workspace directory, which is not a repository and is never pushed. It adds no branch, ref, note, or tracked file. If it is lost, `git worktree list` still knows every worktree and the branches remain ordinary; `go.work` is derived. The index is a user-local cache and is safe to delete. A collaborator without wtg sees nothing different.

## Follow-ups

- Implement `state.Locator`, the scan, the index, and `wtg state migrate`.
- Add tests for local > index > legacy precedence, duplicate names, missing state, a read-only workspace, and `--dry-run`/`--summary`.
- Update the docs: state location, migration, `.wtg` exclusion, and the `wtg state` commands.
- Decide the index location and file format.
- Write the follow-up for derived worktree paths and `wtg state repair`.
