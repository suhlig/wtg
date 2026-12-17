# ADR 0033: PR-aware workspace reconstruction

- Status: Rejected (we use tmux instead)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg land --strategy pr` creates one pull request per repo and links them as siblings ([ADR 0019](0019-workspace-land.md)). `wtg delete` removes the local workspace while the PRs stay open, and `wtg new` can re-attach a branch that already exists ([ADR 0007](0007-branch-strategy.md)). That covers the common review loop only if the user remembers every repo's branch name. [Worktrunk](https://worktrunk.dev) makes the same loop a one-liner with `wt switch pr:123`, which resolves the PR's head branch and checks it out. wtg has no equivalent, and a multi-repo feature has N PRs, not one.

## Problem

Recreate a workspace from the pull requests that already carry its work, so that review feedback can be addressed locally without remembering branch names or PR numbers per repo.

## Intent

```sh
wtg new --pr my-feature api#123 web#456
wtg new --pr my-feature https://github.com/org/api/pull/123 https://github.com/org/web/pull/456
wtg add --pr my-feature api#123
```

Each `--pr` value names a repo and a PR; the PR's head branch becomes that repo's checkout. The workspace name is still the local handle; the branch names come from the forge.

## Decisions

### D1. `--pr` on `new` and `add`, with `repo#number` or a URL (proposed)

`--pr` is repeatable. A value is either `<repo>#<number>` (the repo resolved by short name, as elsewhere) or a full GitHub PR URL. A bare `#123` is ambiguous across repos and is rejected. The positional repo list may be omitted when every member is named by `--pr`; mixing positional repos and `--pr` is allowed, but a repo named twice is an error. `--dry-run` and `--summary` apply as for `new`.

### D2. Resolve the PR, then use its head branch (proposed)

For each PR, wtg runs `gh pr view <number> --repo <owner/repo> --json number,url,state,headRefName,headRefOid,baseRefName,isCrossRepository`. It creates or attaches a worktree at `headRefName`, fetches the head from `origin` if the local branch is missing, and records the PR's base as the repo's `Base` when it is not the default branch. It never resets an existing local branch; the existing branch-conflict rules from [ADR 0007](0007-branch-strategy.md) apply unchanged.

### D3. Closed and merged PRs need an explicit flag (proposed)

An open PR is the default. A merged PR is refused, because the branch may be gone and the work is already in the base. A closed PR is refused, because checking out abandoned work is rarely intended. `--allow-closed` permits both, for archaeology. A fork PR (`isCrossRepository`) is refused unless `--allow-fork` is given, because pushing to a fork is not a simple branch operation; with `--allow-fork`, the worktree is created detached or on a local tracking branch, and the ADR documents that `land` cannot push it.

### D4. Per-repo branch names are the central design question (proposed)

wtg's model is one shared branch per workspace ([ADR 0007](0007-branch-strategy.md)). Real multi-repo PRs often have different branch names (`alice/login-api`, `alice/login-web`), especially when each repo's PR was opened separately. Reconstructing those workspaces therefore needs either a refusal or per-repo branch overrides.

This ADR proposes the override, because without it the feature fails in the case it is meant to serve:

- `state.RepoEntry` gains an optional `Branch` field, empty meaning “use the workspace branch”.
- Every command that currently uses `sp.Branch` for a repo uses `entry.BranchOr(sp.Branch)`.
- `Space.Branch` remains the workspace's preferred name and the default for new members. The existing one-branch rule becomes the default, not an invariant.
- `wtg status`, `rebase`, `push`, `land`, and `delete` must report the effective branch per repo, so a workspace with overrides is legible.
- `go.work` is unaffected: it lists paths, not branches.

This is a material amendment to ADR 0007 and should be accepted or rejected explicitly before implementation.

### D5. Existing PRs are reused by `land` (proposed)

If a repo's branch already has an open PR, `land --strategy pr` updates that PR (title/body, sibling links) instead of failing on `gh pr create`. The PR number is found by branch, not stored as the source of truth; a cached number in state is an optimization only, consistent with [ADR 0022](0022-no-tool-dependency.md) D3. This makes the loop “reconstruct from PRs, fix, land again” work without duplicate PRs.

### D6. State records the PR link, not just the branch (proposed)

`RepoEntry` may record `PR` (number and URL) when the workspace was built from a PR. It is user-local, recoverable from `gh` by branch, and omitted when unknown. This lets `status` show `#123` without a network call once populated, and lets `land` link siblings before querying the forge.

### D7. Only GitHub for now (proposed)

The implementation uses `gh`, like `land` ([ADR 0019](0019-workspace-land.md)). GitLab support would need a provider abstraction and `glab`; it is out of scope until a user asks for it. The CLI shape leaves room for `mr#123` later.

## Open questions

- Accept per-repo branch overrides (D4), or restrict `--pr` to PRs that share a head branch name? The former is more useful and more invasive; the latter keeps ADR 0007 intact.
- Should `wtg new --pr` imply `land --strategy pr` for the workspace, or leave the strategy to git config as today?
- What should happen when a PR's head branch is already checked out in another workspace on this machine? [ADR 0007](0007-branch-strategy.md) errors; a read-only detached checkout is an alternative.
- Should the workspace be named after the PR's branch, the user's chosen name, or the common prefix of the head branches?
- How should a PR whose head branch was deleted after merge be represented? `--allow-closed` plus a detached checkout at `headRefOid` is one option.
- Does `wtg add --pr` promote a read-only member, or is that a different operation?

## Alternatives considered

- **Only `wtg switch` for one repo, repeated by hand.** Does not produce a coordinated workspace or `go.work`.
- **Require identical branch names and refuse otherwise.** Simplest, but makes the feature useless for the common case where PRs were opened independently.
- **Use the PR URL only as a label and ask the user for branch names.** Pushes the lookup back onto the user.
- **Store PR numbers as the primary state and derive branches later.** Couples the workspace to the forge; [ADR 0022](0022-no-tool-dependency.md) D3 prefers git as the source of truth.

## Consequences

- Review feedback becomes a local workflow: reconstruct, edit, land, delete.
- If D4 is accepted, every command that resolves a branch must be audited, and ADR 0007 needs an amendment.
- The feature depends on `gh` authentication and network access; `--dry-run` and clear errors matter.
- Fork PRs remain a documented limitation.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The mechanism is ordinary: `gh pr view`, `git fetch`, `git worktree add`, and ordinary branches. wtg adds no file, ref, or note to a repository or PR. The PR body's sibling block remains the only shared artefact, and `--no-link` still disables it.

## Follow-ups

- Decide D4 and, if accepted, write the ADR 0007 amendment.
- Define the JSON shape for PR fields together with [ADR 0031](0031-json-output.md).
- Acceptance test: two repos with different PR head branches, reconstruct, fix both, `land`, `delete`.
