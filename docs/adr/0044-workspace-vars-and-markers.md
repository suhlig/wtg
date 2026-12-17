# ADR 0044: Per-workspace variables and markers

- Status: Rejected (use gh if needed)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

A workspace's state file records its name, path, branch, repos, base, and read-only pins (`internal/state/state.go`). `wtg status` shows git facts but nothing user-defined. There is nowhere to attach a ticket key, a short note, or a symbol such as “blocked” or “reviewing”. [Worktrunk](https://worktrunk.dev) stores per-branch variables and a marker in git config and renders them in `wt list` custom columns. wtg's users run several workspaces at once and already use external notes to remember what each one is for; the tool could carry that context.

## Problem

Let a user attach small, user-local facts to a workspace and show them where the workspace is listed, without writing to repositories and without turning the state file into a second source of truth.

## Intent

```sh
wtg var set ticket=ABC-123
wtg var set reviewer=alice --repo api
wtg var list
wtg var unset ticket
wtg mark 🚧
wtg mark --clear
```

```console
$ wtg status
SPACES
  my-feature   🚧  my-feature  api+ web  ↑2↓1   ticket=ABC-123
```

## Decisions

### D1. Variables are workspace-scoped by default, repo-scoped with `--repo` (proposed)

`wtg var set <key>=<value>` writes a workspace-level variable; `--repo <repo>` writes a repo-level one. Keys match `[a-z0-9_.-]+` and are case-sensitive; values are strings with a documented length cap. `wtg var list` shows both scopes with their source, and `wtg var get <key>` prints one value. `unset` removes it. These operations mutate only the state file and go through `trace.FS`, so `--dry-run` and `--summary` apply.

### D2. The marker is a short display string (proposed)

`wtg mark <text>` sets a workspace marker; `wtg mark --clear` removes it. The marker is capped at a small display width (for example 16 cells) and is shown in `wtg status`, `wtg statusline`, and the picker. It is not a state machine: it does not change exit codes, block deletion, or imply “merged”. A marker such as `🚧` is a note to the user, not an assertion the tool acts on.

### D3. Storage is split by what the data describes (proposed)

Workspace and repo variables live in `state.Space.Vars` and `state.RepoEntry.Vars`, because they describe a workspace that spans repos. Per-clone facts that must be visible to plain git (the default-branch override in [ADR 0040](0040-default-branch-detection.md), the land strategy in [ADR 0019](0019-workspace-land.md)) stay in git config. This keeps a single owner for each kind of data and avoids a git-config key for every note.

### D4. Variables are available to output, not to behaviour (proposed)

`--format=json` ([ADR 0031](0031-json-output.md)), `statusline` ([ADR 0038](0038-statusline.md)), and the picker ([ADR 0030](0030-interactive-workspace-picker.md)) include variables and the marker. Hooks ([ADR 0041](0041-lifecycle-hooks.md)) may read them as `{{vars.<key>}}`. No command changes its safety or landing behavior based on a variable; a `keep` marker that changes `prune` is explicitly out of scope.

### D5. Values are visible to anyone who can read the state (proposed)

Variables are stored in plain text and shown by `status`. They are not a secret store; the documentation says so and points to `always.secrets` for files. A value is never sent to a remote or a PR, and never written into a repository.

### D6. Lifecycle follows the workspace (proposed)

Variables survive `add` and `remove` of repos. Removing the last reference to a repo removes its repo-scoped variables. `delete` removes the workspace's variables with the state file; a confirmation that already lists what will be deleted may show the marker as context. There is no global variable namespace.

## Open question: where workspace state lives

The current store is `$XDG_DATA_HOME/wtg/spaces` (default `~/.local/share/wtg/spaces`), a singleton data home for every workspace (`internal/state/state.go`). This ADR's variables make that store more valuable and therefore make the singleton more visible. Three options, to be decided separately:

1. **Keep XDG.** One index, fast `wtg status`, no discovery scan. The cost is the global data home, stale entries when a workspace is removed by hand, and a workspace that is not self-describing.
2. **Workspace-local state.** Store the file at `<workspace>/.wtg/state.yaml` (or `state.toml`), discover workspaces by scanning `spaces.root_dir` and by walking up from the current directory, and keep the XDG file only as a cache that can be rebuilt. This makes a workspace portable and self-describing, removes stale entries, and deletes state with the directory. It needs path repair for moved workspaces and a hidden directory in the workspace. This is the proposal most consistent with the objection to a singleton data home, and [ADR 0045](0045-state-lives-with-the-workspace.md) specifies it and is accepted.
3. **An anchor repo's git config.** Rejected: a workspace spans repos, there is no natural anchor, and a repo can be archived or deleted while the workspace remains.

The direction suggested for discussion is to separate three stores: user configuration stays in XDG (it is genuinely user-wide), workspace state becomes workspace-local, and per-clone facts stay in git config. That preserves [ADR 0022](0022-no-tool-dependency.md) D3 (state loss is recoverable from `git worktree list`) and makes the global store optional.

## Open questions

- Workspace-level versus repo-level variables: is the repo scope worth the extra syntax, or should variables always be workspace-wide?
- Should the marker be free text or a constrained symbol set? A constrained set is consistent but less expressive; free text needs a width cap and sanitization.
- Should variables be exposed to hooks in v1, or after the hook framework stabilizes?
- Should `wtg status` show all variables by default, or only with `--vars`? Too much text defeats the table.
- If workspace state moves local (above), what happens to existing XDG state? A one-time migration that writes workspace files and keeps the XDG store as a cache is the least surprising path.
- Are custom columns (a later feature) needed, or is a fixed `ticket` column plus JSON enough?

## Alternatives considered

- **Store variables in git config under `wtg.space.<name>.*`.** Spreads workspace data across clones and makes it invisible when no repo is present.
- **Store them in the branch description or git notes.** Writes shared artefacts and couples notes to a forge; violates [ADR 0022](0022-no-tool-dependency.md).
- **Only JSON output, no persisted variables.** The user can keep notes elsewhere, but `status` cannot show them.
- **A separate database.** Adds a dependency and still needs a home; it does not solve the singleton question.

## Consequences

- Workspaces can carry the context users already keep in their heads or in external notes.
- The state file gains fields with `omitempty`, so existing files load unchanged.
- [ADR 0045](0045-state-lives-with-the-workspace.md) is accepted and records the migration and the new discovery rules.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Variables and markers are user-local notes. They are never written to a repository, a remote, or a PR, and losing them costs convenience only. The underlying workspace remains fully usable with plain git.

## Follow-ups

- The state-store question is settled by [ADR 0045](0045-state-lives-with-the-workspace.md), which is accepted; implement its migration and discovery rules.
- Define the variable key/value validation and the marker width cap.
- Add `var` and `mark` to the CLI reference and show the marker in `wtg status`.
