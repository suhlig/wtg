# ADR 0034: Bulk prune with local merge detection

- Status: Accepted
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg delete` operates on one workspace. Its `-d` branch safety uses “commits that exist on no remote ref” and, when that is non-zero, asks `gh` whether the branch's PR was merged ([ADR 0009](0009-delete-and-branch-safety.md), [ADR 0019](0019-workspace-land.md) D12). That is safe but manual: after a busy week a user may have a dozen workspaces whose work has landed, and no command finds them. [Worktrunk](https://worktrunk.dev)'s `wt step prune` removes worktrees and branches that are integrated into the default branch, with six local content checks that cover fast-forward, squash, and rebase merges, a `--min-age` guard, and `--dry-run`.

## Problem

Find and remove workspaces whose work is already in their base branches, safely, offline where possible, and without requiring the user to name each workspace.

## Intent

```sh
wtg prune --all --dry-run
wtg prune --all --min-age 24h
wtg prune my-feature other-feature
wtg prune --all --delete-branch
```

## Decisions

### D1. A candidate is a workspace whose every branch member is integrated (decided)

Workspaces are selected explicitly: one or more names, or `--all` for every known workspace. Running with neither is an error, and `--all` cannot be combined with names. Bulk removal is therefore always a named decision, never a side effect of forgetting the arguments.

A workspace is a prune candidate when every repo that carries a workspace branch is integrated into its effective base, the worktrees are clean, and no branch has commits that exist only locally. Symlinks (`always.repos`) and read-only members ([ADR 0024](0024-read-only-workspace-members.md)) are ignored: they have no workspace branch to integrate. A repo with a changed `always.secrets` copy is kept, exactly as `wtg delete` keeps it.

### D2. Integration is decided locally first, with `gh` as a fallback (decided)

The local checks, in order, mirror worktrunk's model and are all read-only git commands:

1. The branch tip equals the base tip.
2. The branch is an ancestor of the base.
3. The three-dot diff `base...branch` is empty.
4. The branch tree equals the base tree.
5. A simulated merge produces the base tree.
6. The branch's whole diff matches one commit on the base by patch-id, which covers a squash merge after the base advanced.

Only when all six are inconclusive does wtg consult `gh` for a merged PR, and only with `--check-pr`; `--offline` forbids the network entirely. The merged-PR check already exists in `internal/cmd/delete.go`; this ADR reuses it rather than duplicating the logic.

### D3. `--min-age` defaults to 24 hours and lowering it needs `--any-age` (decided)

A workspace created from the default branch and immediately landed can look “integrated” because its branch points at the same commit. Prune skips workspaces younger than `--min-age` (default `24h`). Age is taken from `Space.CreatedAt`, which state already records. Unlike worktrunk, a branch without a worktree is not a candidate: wtg prunes workspaces, not arbitrary branches.

The guard is a separate consent, never waived by `--yes`: `--min-age` may be raised freely, but a value below the 24 h default (including `0`, which is rejected in favour of the flag) requires `--any-age`, which disables the guard for the run. Without `--any-age`, young workspaces are simply skipped (`kept — younger than 24h`) and the exit status stays zero, as D7 already says. An agent must not pass `--any-age` without the owner's explicit request (`skills/wtg/SKILL.md`).

### D4. Nothing destructive happens without the existing safety gates (decided)

`prune` calls the same per-repo warning and confirmation code as `delete`, and honours `--yes` only where `delete` does. It never force-deletes a branch (`-D` is not exposed). `--delete-branch` and `--no-delete-branch` map to `delete -d` and the default. A declined prompt exits non-zero, so `wtg prune && …` stops. `--all` selects every workspace; `--any-age` is the only way to lower or disable the age guard, and `--yes` never implies it.

### D5. `--dry-run` is the first implementation (decided)

The command is added to `dryRunCommands` in `main.go` and goes through the recorder from [ADR 0021](0021-dry-run.md). The dry run prints the candidate, the reason it qualifies (which check matched), the effective base, and what would be deleted. This is also the acceptance-test oracle: the test asserts the plan and then that the live run performs exactly that plan.

### D6. Per-workspace work runs in parallel (decided)

The read-only checks for different workspaces are independent, so they follow [ADR 0023](0023-parallelism-policy.md). Deletions run in parallel with indexed results, and output is rendered in workspace order. The current worktree, if the user is inside a workspace being pruned, is deleted last and the command warns that the shell is left in a removed directory, as `delete` does today.

### D7. Output and exit status are explicit (decided)

The table has one row per workspace: `pruned`, `kept — <reason>`, or `would prune — <reason>`. The exit code is non-zero if any candidate was kept because of a warning (dirty, unpushed, changed secret), so a user can fix and rerun. Clean workspaces that were simply younger than `--min-age` are not errors and do not change the exit code.

## Open questions

- Is 24 hours the right default? A workspace can be legitimately short-lived, and a user who runs `prune` deliberately may expect `0`. The worktrunk default is one day; wtg's workspaces are more expensive, which argues for the conservative default.
- Should `prune` also remove *branches* that have no workspace and are integrated? That turns it into a branch cleaner, which wtg has never been; keep it workspace-scoped.
- Should `--check-pr` be the default when `gh` is available? It is a network call per unresolved workspace; local checks should resolve almost everything.
- How should a workspace with a mix of integrated and unintegrated repos be reported? It is not a candidate; the row names the repos still ahead.
- Should `prune` respect a marker such as `wtg mark … keep`? Workspace markers were rejected ([ADR 0044](0044-workspace-vars-and-markers.md)), so this is unnecessary in v1.

## Alternatives considered

- **Extend `delete` with `--all`.** Blurs “remove this workspace” with “find work that is done” and makes the destructive path harder to review.
- **Only use the merged-PR check.** Requires network and `gh`, fails for direct fast-forward landings, and cannot see a squash merge whose branch was never pushed as a PR.
- **Only use ancestry.** Misses squash and rebase merges, which is the common GitHub outcome.
- **Shell out to `wt step prune` when installed.** Adds a dependency on another tool and splits ownership of wtg's state.

## Consequences

- Fleet cleanup becomes one command, which matters once workspaces accumulate.
- The integration checks are a non-trivial piece of git logic and need a dedicated test matrix (fast-forward, squash, rebase, advanced base, conflicting later changes).
- `prune` becomes a second destructive command whose safety must stay aligned with `delete`; sharing the code is a requirement, not an optimization.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The checks are plain git (`merge-base`, `rev-list`, `diff-tree`, `merge-tree`, `patch-id`) and the deletion is `git worktree remove` plus `git branch -d`. `--dry-run` prints those commands. No repository or remote artefact is added.

## Follow-ups

- Build the integration-check test matrix before writing command code.
- Decide whether the merged-PR fallback is on by default.
- Add `prune` to the CLI reference and a scenario guide once accepted.
