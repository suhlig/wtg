# ADR 0035: Name shortcuts `@`, `^`, `-`, and `pr:N`

- Status: Rejected (not needed)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

wtg accepts `.` wherever a repo or workspace is expected, resolving it to the repo or workspace containing the current directory ([ADR 0025](0025-dot-repo-arguments.md)). That is the only shortcut. [Worktrunk](https://worktrunk.dev) accepts `^` (default branch), `@` (current worktree), `-` (previous worktree), `pr:{N}`, and `mr:{N}` across all commands that name a branch. The same typing friction exists in wtg, especially for `wtg rebase`, `wtg land`, and `wtg delete`, which usually act on the workspace you are already in.

## Problem

Let common targets be named with one character, consistently across commands, without making scripts ambiguous or breaking existing `.` handling.

## Intent

```sh
wtg status @                 # the workspace containing the current directory
wtg rebase -                 # the workspace used before this one
wtg new hotfix --base ^      # each repo's default branch
wtg new --pr my-feature api#123
```

## Decisions

### D1. `@` means the current workspace (proposed)

`@` is accepted wherever a `<workspace>` argument is, and resolves exactly as `.` does today: the workspace containing the current directory. `.` remains a *path-like* argument that can also name a repo ([ADR 0025](0025-dot-repo-arguments.md)); `@` is unambiguously a workspace. When both would resolve, the result is the same. Shell completion offers both.

### D2. `-` means the previous workspace (proposed)

`-` resolves to the workspace named by the last successful `wtg switch`/`wcd` (or, if no switch has happened, the last workspace a command inferred from the current directory). The pointer is stored in `$XDG_STATE_HOME/wtg/previous` (falling back to `~/.local/state/wtg/previous`), not in a repository and not in the workspace state. It is a convenience for the user's shell session sequence; losing it is harmless. This mirrors `cd -` and worktrunk's `wt switch -`.

### D3. `^` means the default branch, and only where a base is expected (proposed)

wtg has no single default branch across repos, so `^` is not a workspace name. It is accepted where a base or target ref is expected: `wtg new --base ^`, `wtg rebase --onto ^`, and the repo-level commands. In each repo, `^` expands to that repo's default branch, detected as in [ADR 0040](0040-default-branch-detection.md). Using `^` as a `<workspace>` argument is an error with a message that suggests `@` or `-`. This avoids inventing a “default workspace” concept that wtg does not have.

### D4. `pr:N` and PR URLs are accepted as workspace members (proposed)

Once [ADR 0033](0033-pr-aware-workspaces.md) lands, `pr:N` is shorthand for a PR in the current repo; full URLs are accepted too. This ADR only records the shortcut syntax and its completion; the PR behavior belongs to ADR 0033.

### D5. Shortcuts are resolved before name matching, and completion knows them (proposed)

Resolution order is: shortcuts (`@`, `-`, `^`, `pr:`), then exact short name, then path-like resolution ([ADR 0025](0025-dot-repo-arguments.md)). A real workspace named `@` or `-` remains reachable by its path or by quoting, but the shortcut wins; the ADR documents this trade-off. Completion offers the shortcuts with a description, and `wtg status` prints a one-line hint when a shortcut was used.

### D6. Quoting is the user's responsibility, and documented (proposed)

`^` is special in zsh's `EXTENDED_GLOB`, and `@` is special in some shells' parameter expansion contexts. The documentation shows `wtg rebase --onto '^'` and recommends quoting any shortcut that the shell would otherwise interpret. wtg does not try to defeat shell parsing; it only interprets the argument it receives.

## Open questions

- Is `@` redundant with `.`, or does the distinction (workspace vs path-like) earn its place? Redundancy is cheap if it makes intent clear.
- Should `-` also work for repos (`wtg add -`), or only for workspaces? The previous *repo* is a different pointer and probably not worth it.
- Should `^` be accepted in `wtg status` to mean “all main clones”? That overloads the symbol; `wtg repo status` already does this.
- Where should the previous-workspace pointer live if [ADR 0044](0044-workspace-vars-and-markers.md) moves workspace state out of XDG? A user-level navigation pointer is not workspace state, so XDG state is still a reasonable home.
- Should `pr:N` require a repo, or infer the repo from the current directory? A bare number can match many repos and should be rejected.

## Alternatives considered

- **Only `.`.** Cheapest, but `@` and `-` are well-known shell conveniences and cost little.
- **A `--previous` flag instead of `-`.** More explicit, but longer and not composable in the same way.
- **Make `^` a workspace alias for “the main clone's branch”.** Ambiguous across repos and conflicts with [ADR 0007](0007-branch-strategy.md).
- **Use `..` or `-1` for previous.** Less conventional.

## Consequences

- Commands that infer the workspace from cwd can also be given the previous one, which is useful after a `delete`.
- Shortcuts add a small resolution layer that every `<workspace>` argument must use; a shared resolver prevents drift.
- Shell-special characters require documentation and tests for each supported shell.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Shortcuts are argument parsing only; they add no file, ref, or remote state. The previous-workspace pointer is a user-local convenience file.

## Follow-ups

- Centralize shortcut resolution next to `resolveSpaceArg` and `resolveRepo`.
- Add completion descriptions for `@`, `-`, `^`, and `pr:`.
- Acceptance tests: `@` from a nested directory, `-` after delete, `^` with repos whose default branches differ.
