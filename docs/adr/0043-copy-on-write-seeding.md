# ADR 0043: Copy-on-write seeding of ignored files

- Status: Rejected (not needed)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`go.work` lets every workspace build against the same source checkouts, but it does not share build caches or installed dependencies. A new workspace for a polyglot repo still starts with no `node_modules`, `target`, `.venv`, or `.next`, and the first build can take minutes. `always.files` copies a few named files into the workspace root ([ADR 0015](0015-always-files-are-copied.md)); `always.secrets` copies repo-relative files into each worktree ([ADR 0016](0016-always-secrets-are-repo-relative-copies.md)). Neither is meant for large ignored trees. [Worktrunk](https://worktrunk.dev)'s `wt step copy-ignored` copies gitignored files from the primary worktree into a new one, using reflinks where the filesystem supports them, with include/exclude patterns and a `--reflink-only` mode.

## Problem

Give a new workspace warm build caches and installed dependencies without a full copy, without overwriting work, and without copying secrets by accident.

## Intent

```toml
# ~/.config/wtg/config.toml
[always]
copy = ["node_modules/", "target/", ".venv/"]
```

```sh
wtg new my-feature api web --copy-ignored
wtg new my-feature api web --copy-ignored --reflink-only
wtg new ... --copy-ignored --dry-run
```

## Decisions

### D1. An explicit include list, never “all ignored files” (proposed)

The source of truth is `always.copy`, a user-local list of gitignore-style patterns, optionally narrowed per repo with `git config --local wtg.copyInclude` (user-local, per [ADR 0022](0022-no-tool-dependency.md) D4). A file is copied only if it is gitignored **and** matches an include pattern. This avoids the two failure modes of copying every ignored file: accidentally copying `.env` and other secrets, and copying enormous caches nobody wanted. A checked-in `.wtginclude` is deliberately not used, because it would add a shared artefact that ADR 0022 forbids.

### D2. The source is the main clone; the destination is the worktree (proposed)

For each repo, copy from the main clone (`RepoPath`) into that repo's worktree (`WorktreePath`). The copy is per repo, in parallel ([ADR 0023](0023-parallelism-policy.md)). Existing destination files are skipped unless `--force` is given, so a re-run is safe. Tracked files are never touched: the include must match a gitignored path, and the implementation checks `git check-ignore` before copying.

### D3. Use copy-on-write where available, and say which happened (proposed)

On APFS (macOS), btrfs and XFS (Linux), and ReFS (Windows), copy with reflink/clone semantics: `clonefile`/`cp -c` on macOS, the `FICLONE` ioctl on Linux, `FSCTL_DUPLICATE_EXTENTS_TO_FILE` on Windows. Where reflinks are unavailable or fail per file (cross-device, unsupported filesystem), fall back to a full copy unless `--reflink-only` is set, in which case the file is skipped. The summary reports `(reflinked, no extra disk)` or `(full copy)`, and the dry run names the method.

### D4. Built-in excludes are always applied (proposed)

Never copy `.git`, `.wtg`, nested worktrees, or the tool-state directories that would confuse a checkout. User excludes (`[copy] exclude` or `git config --local wtg.copyExclude`) add to the built-ins. The built-in list is documented so a user can explain why a file was not copied.

### D5. Secrets and copy order are explicit (proposed)

`always.secrets` runs after `always.copy`, so a secret file that also matches a copy pattern wins with its repo-specific content. A source file that is missing is skipped, as `always.secrets` does. `always.copy` never copies from a worktree into another worktree; the main clone is the canonical source.

### D6. Progress and failure are per repo (proposed)

Copying can take seconds to minutes. Each repo reports bytes copied, files copied, method, and duration; a slow repo is named using the existing slow-repo reporting ([ADR 0026](0026-network-timeout-and-slow-repo-visibility.md)). A failed copy fails that repo, reports the path, and does not abort the others; the workspace still exists and the user can retry. `--dry-run` lists the plan without copying.

## Open questions

- Is `always.copy` enough, or is a per-repo include needed often enough to justify the extra git-config key? A monorepo with several package managers may want different patterns per repo.
- Should the source ever be a “template workspace” instead of the main clone? A template could be warmer, but managing its lifecycle is a new concept.
- How should hardlinks and symlinks inside a copied tree be handled? Reflinking a symlink is wrong; copy the link target or the link itself, and document the choice.
- What happens on a cross-device copy when `--reflink-only` is set? Skip and report, or fail the repo? Prefer skip with a clear summary so a shared hook does not break on one repo.
- Should the command be `wtg new --copy-ignored`, a `wtg copy-ignored` subcommand, or a post-create hook? A subcommand is composable with hooks; a `new` flag is convenient. Likely both, with the flag as sugar.
- How does this interact with `go.work` and Go's global build cache? For pure Go the benefit is small; document that the feature is aimed at per-repo caches in polyglot workspaces.

## Alternatives considered

- **Copy everything ignored.** Simple, but copies secrets and huge irrelevant trees; unacceptable.
- **A checked-in include file.** Familiar from worktrunk's `.worktreeinclude`, but violates ADR 0022.
- **Share caches via symlinks.** Writes from one workspace leak into another and tools that assume a real directory break; worktrunk's reflink approach is safer.
- **Do nothing; let the first build warm the cache.** Correct but slow, which is the problem this ADR addresses.

## Consequences

- New workspaces can start with warm caches without duplicating disk blocks on supported filesystems.
- The feature needs platform-specific copy code and tests for reflink success and fallback.
- The include list is user-local, so teams cannot share a cache policy; that is the price of ADR 0022.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The copied files are untracked, ignored artifacts in a worktree. Nothing is written to a repository's tracked files or a remote. A collaborator without wtg sees no difference; a user can reproduce the copy with `cp -c` or `cp -R`.

## Follow-ups

- Spike reflink support on macOS, Linux, and Windows and measure the fallback behavior.
- Decide the command surface (`new` flag, standalone command, or both).
- Add a test with a large ignored directory and assert that the destination is warm and the source is unchanged.
