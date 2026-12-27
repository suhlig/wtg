---
name: wtg
description: Use for wtg commands, workspace creation or management, adding or removing repos, and coordinated multi-repo workspace operations. Do not use merely because the current directory is an existing wtg workspace; ordinary code edits, tests, and Git commands inside existing worktrees do not require this skill.
---

# wtg Workspace

A wtg space is a directory with one git worktree per repo, all sharing one branch
(`<prefix><space-name>`, e.g. `alice/my-feature`).

**Symlinked subdirectories are read-only context repos** (pulled in via `always.repos`).
Don't commit to or modify them unless the repo was added to the space with `wtg add`.

**Edit inside the space, never in `~/repos`.** Each repo subdirectory here is a git
worktree, and the same repo usually also has an ordinary checkout at `~/repos/<repo>` on a
different branch. Read `~/repos` freely (e.g. to inspect a repo the space doesn't include),
but make every edit — and run every git command — in the space's copy
(`<space>/<repo>/`). Editing `~/repos/<repo>` silently lands your work on the wrong branch,
in a worktree the space never sees. If you need to change a repo that isn't in the space
yet, add it with `wtg add` first; do not reach into `~/repos` to edit it.

All repos share the branch name, but each is pushed and PR'd independently: one PR per
repo, coordinate the merges. wtg auto-writes a `go.work` at the space root when any repo
has a `go.mod`.

## Commands

wtg is actively developed — get current docs from the tool, don't trust stale memory:

```bash
wtg --help                  # command list
wtg <subcommand> --help     # flags and details for one command
```

`wcd <space>` (a shell function from setup) jumps into a space.

Read-only commands (`status`, `repo status`, `repo default-branch`, `land`, `path`) accept `--format=json` for versioned, script-friendly output; prefer it over parsing the table in scripts. Workspace state lives in `<space>/.wtg/state.yaml`; leave it to wtg, use `wtg state show` to inspect it, and `wtg state migrate` when `wtg status` reports legacy workspaces.

To clean up finished workspaces, use `wtg prune` rather than deleting spaces by hand: it removes workspaces whose branches are already integrated into their base branch (local checks; `--dry-run` previews the plan), keeps branches unless `--delete-branch` is given, and keeps any workspace with uncommitted changes, unpushed commits, changed `always.secrets` files, or a branch younger than `--min-age` (24h), exiting non-zero so you notice. Name the workspaces to consider, or pass `--all` explicitly; never run `prune` unscoped. Lowering the age guard needs `--any-age` (never implied by `--yes`), which is the owner's decision: never pass `--any-age` without their explicit request. `--check-pr` asks `gh` about merged PRs when local checks are inconclusive, while `--offline` forbids that.

Before `wtg delete` or `wtg prune` removes a workspace, it reports any local branch that is neither integrated into its effective base nor on a remote, and records branches kept by the cleanup in a user-local ledger (`$XDG_STATE_HOME/wtg/kept-branches.yaml`). Present those branches to the owner and ask whether to land or push them; `wtg kept list` shows active entries, `wtg kept forget <repo> <branch>` drops a reminder without touching the branch, and `--no-record` skips the ledger for a scripted run.

Anything in a workspace root that wtg did not create is a leftover entry. If wtg lists leftovers and refuses to remove the root, present the list to the owner and ask whether to delete them. Never move, rename, or delete files outside the repositories, and never remove the workspace root with your own tools. Only after the owner agrees, rerun with `--delete-leftovers`; `--yes` does not imply it.

## Lifecycle

The workspace is disposable; the branch is the durable unit. Treat landing as terminal for the workspace: when the owner says "land it", run `wtg land --delete` without asking — do not keep a landed workspace around unless the owner says work is continuing. If nothing needs landing, the space and any leftover integrated branches are still cleaned up: `wtg land --delete` handles that in one step. When `git config wtg.landDelete true` is set for every branch-carrying repo (or globally via `includeIf`), plain `wtg land` removes the workspace after a clean run; `--no-delete` keeps it. `wtg.landStrategy=auto` uses `merge` for repos the authenticated `gh` user owns and for non-GitHub hosts, and `pr` otherwise or when the check is inconclusive. A repo with no remote is skipped per repo (`no remote configured; wtg land cannot publish it`) and does not stop the others.

After landing, `land` prints the next step: remove the workspace with `--delete` and collect branches with `wtg prune --delete-branch` (or `--check-pr --delete-branch` after PRs merge). For a local-only repo whose work was merged into its local base, `wtg delete -d` deletes the branch without `-D`.

Branch fate is prune's decision, not land's: `wtg prune --check-pr --delete-branch` removes workspaces whose branches are integrated (locally, or via a merged PR) and deletes their branches, refusing unmerged, unpushed, or unclean workspaces. Never delete branches by hand or with `-D`.

Review feedback after a land: open a new workspace on the same branch with `wtg new <space> --branch <branch>` — an existing branch is checked out as-is, no reset or rebase.

Repo upkeep runs against your main clones, not worktrees: `wtg repo status` and `wtg repo sync` inspect and update them, `wtg repo default-branch [<repo>...]` shows each clone's base branch and stores an override with `--set <branch>` (or clears it with `--clear`), and `wtg repo archive <repo> [--remote]` retires a finished repo by moving its clone into `archive.root_dir` — adding `--remote` also archives it on GitHub via the `gh` CLI. `wtg repo unarchive <repo> [--remote]` reverses it, restoring the clone to its original location.
