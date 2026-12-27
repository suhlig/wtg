# Design Notes

Decisions and rationale for contributors. The code is the source of truth for signatures, schemas, and exact behaviour; this document indexes the architecture decision records (in [`adr/`](adr/)) and links to the relevant files rather than copying their contents (which only goes stale). User-facing usage lives in `README.md`.

## Architecture Decision Records

Each decision below has its own record in [`adr/`](adr/), carrying the original context, rationale, and alternatives. The records were retroactively numbered for the decisions that predate the ADR practice; new decisions continue from there. ADRs 0029–0045 record the outcome of that comparison: five were accepted (0031, 0032, 0034, 0040, 0045), nine rejected, and three postponed; the earlier records are `Accepted`. ADRs 0029–0045 came out of analyzing and comparing wtg with Worktrunk (`wt`, [worktrunk.dev](https://worktrunk.dev), source [github.com/max-sixty/worktrunk](https://github.com/max-sixty/worktrunk)), a single-repo worktree CLI for parallel AI agents; references to it in those records are background for the discussion, not a commitment to copy its design.

| ADR | Decision |
|-----|----------|
| [0001](adr/0001-library-choices.md) | Library choices, including using system `git` instead of go-git |
| [0002](adr/0002-git-abstraction-layer.md) | A single git `Runner` abstraction over system git |
| [0003](adr/0003-transactions-saga-pattern.md) | Pre-flight plus saga rollback for mutating commands |
| [0004](adr/0004-state-persistence.md) | Space state persisted outside the workspace (location amended by [ADR 0045](adr/0045-state-lives-with-the-workspace.md)) |
| [0005](adr/0005-repository-discovery.md) | Repository discovery, short names, and staged name resolution |
| [0006](adr/0006-worktree-layout.md) | Worktree layout mirrors the repo short name |
| [0007](adr/0007-branch-strategy.md) | One shared branch per space, with branch conflict rules |
| [0008](adr/0008-go-work-generation.md) | Generate `go.work` with `golang.org/x/mod/modfile` |
| [0009](adr/0009-delete-and-branch-safety.md) | Branch safety in `wtg delete` |
| [0010](adr/0010-repo-sync-scope.md) | `repo sync` operates only on main clones |
| [0011](adr/0011-config-command.md) | `wtg config` is a non-interactive command group |
| [0012](adr/0012-fork-maintenance.md) | Fork maintenance and module path |
| [0013](adr/0013-repo-archive.md) | Retiring repos with `wtg repo archive` |
| [0014](adr/0014-always-repos-are-symlinks.md) | `always.repos` are symlinks to the main clone, not worktrees |
| [0015](adr/0015-always-files-are-copied.md) | `always.files` are copied, not symlinked |
| [0016](adr/0016-always-secrets-are-repo-relative-copies.md) | `always.secrets` are repo-relative copies into each worktree |
| [0017](adr/0017-always-run-best-effort-hook.md) | `always.run` is a best-effort post-operation hook |
| [0018](adr/0018-workspace-rebase.md) | `wtg rebase` brings a workspace's branches up to date in parallel |
| [0019](adr/0019-workspace-land.md) | `wtg land` publishes a workspace by fast-forward or pull request, separate from `wtg delete` |
| [0020](adr/0020-command-summary.md) | `--summary` lists the mutating commands and effects a run executed |
| [0021](adr/0021-dry-run.md) | `--dry-run` previews a run by skipping mutations at the git, `gh`, and filesystem boundaries |
| [0022](adr/0022-no-tool-dependency.md) | Collaborators never need wtg: shared artefacts stay plain, wtg-only data stays user-local |
| [0023](adr/0023-parallelism-policy.md) | Independent per-repo work runs in parallel; sequential only for real dependencies |
| [0024](adr/0024-read-only-workspace-members.md) | Read-only workspace members: pinned detached worktrees in `go.work`, never branched; drift check in `wtg status` |
| [0025](adr/0025-dot-repo-arguments.md) | `.` and path-like arguments name the repo or workspace containing the target path, resolved to a canonical short name before name matching |
| [0026](adr/0026-network-timeout-and-slow-repo-visibility.md) | Network git and gh calls time out (`git.network_timeout`); `exec --timeout` is opt-in; slow repos are named in progress output, and Ctrl-C reports what it was waiting for |
| [0027](adr/0027-scenario-docs-site.md) | Scenario-based documentation generated from the real binary by a Ginkgo acceptance suite, a generated reference, and a Zola site on GitHub Pages; ADRs stay in `docs/` on `main` |
| [0028](adr/0028-hugo-docs-site-generator.md) | The documentation site is built with Hugo, pinned as a Go tool in `go.mod`, so that building it needs Go and nothing else; replaces Zola from ADR 0027 D13 |
| [0029](adr/0029-shell-integration-and-switch.md) | Rejected: `wtg switch` plus a generated `wtg shell init` wrapper for `wcd`; tmux is used instead |
| [0030](adr/0030-interactive-workspace-picker.md) | Rejected: an interactive picker over workspaces with local previews; tmux is used instead |
| [0031](adr/0031-json-output.md) | Accepted: stable `--format=json` schemas for status, previews, and later mutating commands |
| [0032](adr/0032-no-color-and-non-tty.md) | Accepted: honour `NO_COLOR` and `TERM=dumb`, and disable color and decoration when stdout is not a terminal |
| [0033](adr/0033-pr-aware-workspaces.md) | Rejected: reconstruct a workspace from existing pull requests; tmux is used instead |
| [0034](adr/0034-bulk-prune.md) | Accepted: `wtg prune` finds integrated workspaces with local merge checks and removes them safely |
| [0035](adr/0035-name-shortcuts.md) | Rejected: `@`, `-`, `^`, and `pr:N` shortcuts; not needed |
| [0036](adr/0036-global-chdir-and-config-overrides.md) | Rejected for now: global `-C` and repeatable `--config-set`; revisit if the need arises |
| [0037](adr/0037-terminal-width-and-minimal.md) | Postponed: terminal-width-aware column dropping, `--minimal` and `--wide`, and full output when piped |
| [0038](adr/0038-statusline.md) | Rejected: `wtg statusline` for shells and agents; not needed |
| [0039](adr/0039-reap-processes-on-delete.md) | Postponed: opt-in `delete --reap` stops processes whose cwd is inside a removed worktree |
| [0040](adr/0040-default-branch-detection.md) | Accepted: one default-branch resolver, cached in `git config --local wtg.defaultBranch`, with an explicit override |
| [0041](adr/0041-lifecycle-hooks.md) | Postponed: typed `pre-`/`post-` lifecycle hooks with named commands, templates, background post-hooks, and user-local configuration |
| [0042](adr/0042-llm-messages.md) | Rejected: optional LLM-generated commit messages, PR text, and summaries; not needed, can be done in the agent |
| [0043](adr/0043-copy-on-write-seeding.md) | Rejected: copy-on-write seeding of explicitly listed ignored files; not needed |
| [0044](adr/0044-workspace-vars-and-markers.md) | Rejected: user-local workspace variables and markers; use `gh` if needed (the state-store move lives in ADR 0045) |
| [0045](adr/0045-state-lives-with-the-workspace.md) | Accepted (high priority): move the authoritative workspace state to `<workspace>/.wtg/state.yaml`, keep a regenerable XDG index as a cache, and amend ADR 0004 |
| [0046](adr/0046-workspace-close-out-guard.md) | Accepted (implemented): report and record local branches that are neither integrated into their base nor on a remote before deleting or pruning a workspace, with `wtg kept list`/`forget` and a user-local ledger |
| [0047](adr/0047-workspace-root-leftovers.md) | Accepted (implemented): list leftover workspace-root entries and ask before deleting them; `--delete-leftovers` is explicit consent and `--yes` does not imply it |

## Open work

Work a decision deliberately left out, collected in one place instead of buried in the records. Each item links to the ADR that explains it; **the ADR is authoritative** — when an item is picked up, reshaped, or dropped, change the record first, then this list. This mirrors the `## Follow-ups` sections: ADR 0013's two follow-ups (v2 and v3), ADR 0019's three, ADR 0024's follow-ups, and ADR 0025's follow-ups (`.` completion and path arguments) are done. ADR 0026 has none. ADR 0027 is implemented; its follow-ups are listed below, together with those of ADR 0028.

- **Committed golden transcripts**, if reviewing output changes through the site artefact proves too weak ([ADR 0027](adr/0027-scenario-docs-site.md) D5).
- **Migrating the unit tests to Ginkgo**, as a separate decision ([ADR 0027](adr/0027-scenario-docs-site.md) D8).
- **Per-release versions of the site** ([ADR 0027](adr/0027-scenario-docs-site.md) D13).
- **Man pages** from the command-tree walker ([ADR 0027](adr/0027-scenario-docs-site.md) D9).
- **External link check** in the Pages workflow, which Zola's `check` used to do ([ADR 0028](adr/0028-hugo-docs-site-generator.md) D5, Follow-ups).
- **Internal anchor check** in the link render hook, if more pages link to anchors ([ADR 0028](adr/0028-hugo-docs-site-generator.md), Follow-ups).
- **Drop the `gorilla/websocket` pin** in `go.mod` once Hugo requires a fixed version ([ADR 0028](adr/0028-hugo-docs-site-generator.md) D3).
- **`--local` landing for local-only repositories**, which would fast-forward a local base branch without touching a remote; today `wtg land` reports them per repo and skips them ([ADR 0019](adr/0019-workspace-land.md) Follow-ups).

