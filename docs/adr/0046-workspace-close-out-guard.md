# ADR 0046: Workspace close-out guard for unmerged and unpushed branches

- Status: Accepted (implementation pending)
- Date: 2026-12-21
- Author: Steffen Uhlig

## Context

`wtg delete` already checks dirty worktrees and commits that exist on no remote ref ([ADR 0009](0009-delete-and-branch-safety.md), amended by [ADR 0019](0019-workspace-land.md) D11). `wtg prune` classifies workspace branches with local integration checks and an optional merged-PR check ([ADR 0034](0034-bulk-prune.md)). Both protect a branch that is being deleted with its worktree. Neither leaves a durable trace of a branch that is deliberately kept when its worktree disappears.

A local branch can be neither integrated into its effective base nor present on any remote. Once its worktree is removed, the branch no longer appears in the workspace view, and nothing in wtg says it was left pending. In a recent cleanup, a local branch carrying an accepted decision record was rebased and kept while its worktree was removed. The branch was never pushed and no pull request existed; the record was absent from the default branch, and finding it later required scanning all refs and session history. The work still existed in git, but wtg had made it invisible.

## Problem

Ensure that closing or removing a workspace never silently strands a branch whose work is neither in its base nor on a remote, and give the user a durable, local list of kept branches with an obvious way to resolve them.

## Decision

### D1. Reuse the existing integration and remote checks (decided)

A close-out candidate is a local branch in a workspace repository that is not fully integrated into its effective base and also has commits on no remote ref. Integration uses the local checks from [ADR 0034](0034-bulk-prune.md), including fast-forward, squash, and rebase outcomes, plus the merged-PR fallback only where that ADR already allows it. Remote state uses [ADR 0019](0019-workspace-land.md) D11 (“commits on no remote ref”). A branch whose work is integrated or present on a remote is not a candidate: its work is recoverable from the base or the remote. No new merge heuristic is introduced.

### D2. `delete` and `prune` produce a close-out report before removal (decided)

Before either command removes worktrees or a workspace, it builds a close-out section for the repositories it touches. For each candidate it shows the repository, branch, tip commit, commits ahead of the effective base, last commit date, workspace, and whether the branch is unmerged, unpushed, or both. The same section appears in `--dry-run`, in the confirmation prompt, and in the final `--summary`. Candidates are not deleted by default: `delete` without `-d` and `prune` without `--delete-branch` already keep branches, and the report makes those kept branches explicit instead of letting them disappear from the workspace view. An explicit force-delete (`delete -D`) remains the user's override, but the report names the branches it would force-delete before confirmation.

### D3. Kept branches are recorded in a user-local ledger (decided)

Branches that remain after a workspace removal and are still candidates are written to a user-local ledger at `$XDG_STATE_HOME/wtg/kept-branches.yaml` (default `~/.local/state/wtg/kept-branches.yaml`), alongside the workspace index introduced by [ADR 0045](0045-state-lives-with-the-workspace.md), with file mode `0600`. Each entry records repository path and remote identity when present, branch, tip commit, workspace name, recorded time, and last known state. The ledger is a reminder and cache, never the source of truth: the branch itself remains in git, deleting the ledger loses only the reminder, and no entry is ever committed, pushed, or shared, in line with [ADR 0022](0022-no-tool-dependency.md). Recording the same branch again updates its tip and timestamp instead of duplicating it.

### D4. The ledger reconciles and has a small command surface (decided)

On read, entries whose branch no longer exists, is integrated into its effective base, or has no commits on a remote ref are marked resolved and removed from the active list, with a summary line reporting how many were cleared. `wtg kept list` shows active entries with repository, branch, tip, age, and last state, and supports `--format=json` per [ADR 0031](0031-json-output.md); `wtg kept forget <repo> <branch>` removes an entry without touching the branch. `wtg status` shows a compact kept-branches count or section only when the ledger is non-empty. The ledger path and command are documented, and the branch remains discoverable with plain git if the ledger is lost.

### D5. The guard suggests recovery but never publishes or merges (decided)

The report prints copyable commands for the chosen recovery (`wtg land <workspace>`, `git push -u origin <branch>`, `git branch -v`, `git log <base>..<branch>`). `delete` and `prune` never push, open pull requests, or merge branches as a side effect of cleanup. An interactive prompt lets the user keep and record the candidates (the default) or cancel to land or push first; `--yes` accepts the plan and records the entries, and `--no-record` suppresses the ledger write for scripted runs that do not want it.

### D6. Discovery is parallel, read-only, and visible to dry-run (decided)

Candidate checks for different repositories are independent and run in parallel under [ADR 0023](0023-parallelism-policy.md). Network checks follow [ADR 0026](0026-network-timeout-and-slow-repo-visibility.md) and happen only when the existing prune or PR path would already use them. Every ledger write and candidate decision goes through the recorder from [ADR 0021](0021-dry-run.md), so `--dry-run` shows what would be recorded and `--summary` shows what was recorded. Symlinked `always.repos` and read-only members ([ADR 0024](0024-read-only-workspace-members.md)) are not workspace branches and are left out.

### D7. Output and exit status stay predictable (decided)

The close-out section is informational; presence of a kept branch does not by itself fail a removal the user confirmed. A declined confirmation exits non-zero as the existing safety gates do. If recording to the ledger fails, wtg prints the candidates and their recovery commands, warns that the reminder was not saved, and still leaves the branch in git rather than blocking a removal that already passed its safety checks. The JSON form of `delete` and `prune` carries the kept-branch entries and any ledger result.

## Open questions

- Should candidates cover every local branch in the repositories touched by the workspace, or only branches recorded for the workspace or created after it? Broad coverage catches stranded work but can be noisy in repositories with many unrelated local branches.
- Is the global XDG ledger the right home, or should the reminder live in the repository's git config? The global ledger survives workspace deletion and repository moves; a per-repo record is closer to the branch but is lost when the repository is archived.
- Should `wtg status` always show kept branches, or only a count when they exist? Too many entries would overwhelm the table.
- Should the interactive prompt offer per-branch choices (keep, delete when safe, print land/push command) or one keep-all/abort decision? Start simple and see whether the mixed case occurs.
- Should resolved entries be deleted immediately or retained briefly with a resolution timestamp? Immediate removal keeps the file small; a short history helps explain what happened.

## Alternatives considered

- **Rely on the existing delete and prune warnings.** They protect a branch that is being deleted or a dirty worktree, but a branch the user chooses to keep becomes invisible as soon as its worktree disappears.
- **Rely on memory or `git branch --no-merged`.** The branch is recoverable, but there is no reminder tied to the cleanup and no list to review later.
- **Write a note in the branch description or git config.** It lives in one repository, may be lost when the repository is archived, and branch descriptions can be shared through a forge; it also does not give a cross-repo review list.
- **Track a TODO in the repository.** Pollutes a shared project, can expose private notes, and makes collaborators depend on wtg's reminder.
- **Refuse to remove a worktree while any candidate branch exists.** Blocks legitimate cleanup of experiments and abandoned branches; recording and reporting keeps cleanup possible while making the debt visible.

## Consequences

- Stranded local branches stay visible until they are merged, pushed, or explicitly forgotten.
- wtg gains a small local ledger and a `wtg kept` command, plus a close-out scan on `delete` and `prune`; the scan adds git work proportional to the repositories and branches in the workspace.
- On a repository with many unrelated local branches the report can be noisy; filtering and output limits may need tuning.
- Nothing changes for collaborators: branches and worktrees remain ordinary git, and the ledger never leaves the user's machine.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Removal is still plain `git worktree remove` and branch cleanup is still `git branch`. The kept branch remains a normal branch, a collaborator sees no new file or ref, and `git branch --no-merged` finds it if the ledger is lost. The ledger is user-local state and safe to delete.

## Follow-ups

- Implement candidate discovery by reusing the integration checks from [ADR 0034](0034-bulk-prune.md) and the remote check from [ADR 0019](0019-workspace-land.md) D11.
- Define the ledger schema, XDG path and permissions, reconciliation rules, and concurrent-write safety.
- Add `wtg kept list` and `wtg kept forget`, status visibility, and JSON output, and integrate the close-out report into `delete` and `prune` dry-run, confirmation, and summary output.
- Add tests for a candidate branch that is not checked out, an integrated and pushed branch that is ignored, `delete -D`, a missing ledger, a resolved entry, and a failed ledger write.
- Document the command, flag, and scenario in the reference and site guides, and add the user-facing change to `CHANGELOG.md` when the feature lands.
