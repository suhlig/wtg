# ADR 0040: Default-branch detection with a cached, overridable value

- Status: Proposed
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

Several commands need a repo's default branch: `new` and `add` choose a base, `rebase` targets `origin/<base>` when no base was recorded ([ADR 0018](0018-workspace-rebase.md)), and `land` targets the PR's base or the default. Today the resolution is spread across the git runner and call sites, it may query the remote (`ls-remote`, `remote set-head`) more often than necessary, and there is no way for a user to say “this clone's integration branch is `develop`, not `main`”. [Worktrunk](https://worktrunk.dev) detects the default branch once, caches it in git config, exposes `wt config state default-branch` for scripts, and flags a cache that no longer matches `origin/HEAD`.

## Problem

Resolve each repo's default branch once, cache it where it is local to the clone, let the user override it, and make the value available to scripts without hard-coding `main` or `master`.

## Intent

```sh
wtg repo default-branch                 # print for the current repo
wtg repo default-branch api web         # one line per repo
wtg repo default-branch --set develop   # override this clone
wtg repo default-branch --clear         # forget the override and re-detect
wtg new hotfix --base '^'               # each repo's default branch
```

## Decisions

### D1. Detection order is explicit (proposed)

For each repo, in order: the local override; `refs/remotes/origin/HEAD`; `git symbolic-ref refs/remotes/origin/HEAD`; `git ls-remote --symref origin HEAD` under the existing `git.network_timeout` ([ADR 0026](0026-network-timeout-and-slow-repo-visibility.md)); then local inference (a single local branch, `init.defaultBranch`, or the first of `main`, `master`, `develop`, `trunk` that exists). If none succeeds, the command reports that the branch is unknown and how to set it. A value inferred after a network query was abandoned is not cached, so an outage cannot make a guess permanent.

### D2. The cache lives in the clone's git config (proposed)

Store the value as `git config --local wtg.defaultBranch <branch>`. It is user-local, not transferred by `git clone`, not visible to collaborators, and readable by plain git. This follows the rule in [ADR 0022](0022-no-tool-dependency.md) D4 that per-repo wtg settings live in git config rather than in a new store. `--set` writes it; `--clear` removes it and re-detects. There is no global default in wtg's config file, because the default branch is a property of the clone.

### D3. The command lives under `wtg repo` (proposed)

`wtg repo default-branch` fits the existing command group that already operates on main clones. It accepts one or more repos, defaults to the repo containing the current directory, and supports `--set`, `--clear`, `--refresh`, and `--offline`. `--format=json` ([ADR 0031](0031-json-output.md)) returns one object per repo with the value and its source (`override`, `remote`, `local`, `unknown`), which is what scripts and [ADR 0042](0042-llm-messages.md) need.

### D4. Commands consume the value through one resolver (proposed)

`new`, `add`, `rebase`, and `land` call one `DefaultBranch(repo)` function, with an explicit `--base` or `--onto` taking precedence. No command calls `ls-remote` or `remote set-head` directly. The resolver records whether it used the network, so `--summary` and slow-repo reporting ([ADR 0026](0026-network-timeout-and-slow-repo-visibility.md)) can name it.

### D5. A stale cache is visible, not silently wrong (proposed)

If `origin/HEAD` points at a branch different from the cached value, `wtg repo default-branch` reports the mismatch and the two values. It does not overwrite the cache automatically: an override may be deliberate. `--refresh` re-detects and offers to update; `--clear` clears. This mirrors worktrunk's behavior and keeps a repo whose integration branch intentionally differs from the remote's `HEAD` working.

### D6. Bare repos and missing remotes are supported (proposed)

A bare repo has no working tree but can have `HEAD` and remote refs; detection uses `symbolic-ref HEAD` and `refs/remotes/origin/HEAD`. A repo with no `origin` falls back to local inference. If there is no remote and no local convention, the command fails with an actionable message rather than guessing.

## Open questions

- Is `wtg repo default-branch` the right home, or should it be `wtg config default-branch`? The value is per repo, not user config, which argues for `repo`.
- Should the cache have a TTL, or only a mismatch warning? A TTL would re-query the network on a schedule nobody asked for; a mismatch warning is cheaper and clearer.
- Should `--set` accept a full ref (`origin/develop`) as well as a branch name? Store the branch name and resolve the ref at use time.
- How does the override interact with `includeIf` in the user's global git config? The local setting wins; `includeIf` can set defaults for many clones, which is useful and should be documented.
- Should `wtg new --base '^'` apply the same branch across repos, or each repo's own default (which may differ)? [ADR 0035](0035-name-shortcuts.md) proposes per repo; this ADR should confirm.

## Alternatives considered

- **Query the remote every time.** Correct but slow and fragile; every command pays for a network call.
- **Hard-code `main` with a `master` fallback.** Breaks on `develop`, `trunk`, and custom integration branches; the user has no override.
- **Store the cache in the XDG state file.** Separates the value from the clone it describes and makes it stale when the clone is copied or moved.
- **Use `git remote show origin` and parse its output.** Slower, localization-sensitive, and a network call even when cached.

## Consequences

- Default-branch logic becomes one tested resolver with a visible source.
- Commands stop paying for repeated remote queries, and scripts get a stable value.
- The git config key becomes part of wtg's user-local surface and needs documentation and a migration note if it ever changes.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The value is ordinary git information, and the override is a git config key. The command prints it; no repository or remote artefact is added. A collaborator without wtg sees only the branches and the remote's `HEAD`.

## Follow-ups

- Consolidate the existing default-branch calls in `internal/git` behind the resolver.
- Add the mismatch report to `wtg status` or `wtg repo status`.
- Document the override in the configuration reference and show it in `wtg repo status`.
