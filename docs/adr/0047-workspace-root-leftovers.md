# ADR 0047: Consent before deleting leftover files in a workspace root

- Status: Accepted (implemented)
- Date: 2026-12-23
- Author: Steffen Uhlig

## Context

`wtg delete` removes worktrees, `go.work`, `always.files` copies, and `.wtg`, then removes the workspace root with a plain `f.Remove(sp.Path)` ([ADR 0045](0045-state-lives-with-the-workspace.md) D1). Removal succeeds only when the root is empty. If the user placed anything else there — a scratch note, editor state, a marker file, or an empty placeholder — the root stays behind and wtg prints a warning, but the command still exits 0. `wtg land --delete` ([ADR 0019](0019-workspace-land.md) D13) and `wtg prune` ([ADR 0034](0034-bulk-prune.md)) call the same path.

A warning with a zero exit status is easy to miss in a script. An AI agent reading it sees an incomplete cleanup with no supported way to finish, so it may improvise: move the leftover file aside and remove the directory with its own tools. The workspace appears gone, but the owner never consented to deleting or relocating the file — even when the file is empty. Emptiness does not say whether the file was a disposable scratch note or an intentional marker.

## Problem

Removing a workspace must not delete, move, or rename files wtg did not create without the owner's explicit consent, while still allowing cleanup to finish when the owner does want leftover files removed — interactively, in scripts, and for agents. The current warning and zero exit status leave scripts and agents no safe next step.

## Intent

```sh
wtg delete my-feature                    # lists leftovers and asks before removing them
wtg delete my-feature --delete-leftovers # explicit consent, usable in scripts
wtg land --delete --delete-leftovers
wtg prune --delete-leftovers
```

## Decisions

### D1. Leftover entries are user data; wtg never removes or moves them without consent (decided)

Anything in the workspace root that wtg did not create is a leftover: files (including zero-byte files), directories, and symlinks. Entries wtg owns are the worktrees and the parent directories of the worktree layout, `.wtg`, `go.work`, `go.work.sum`, `always.files` copies, and `always.repos` symlinks. Emptiness is not consent: an empty file or empty directory is reported and asked about like any other entry. wtg never moves, renames, or copies leftovers aside; without consent they stay where they are.

### D2. Leftovers are listed before asking, without reading their contents (decided)

The list names each top-level entry, its type (file, directory, or symlink), and its size; zero-byte files and empty directories are marked `(empty)`. File contents are never printed or recorded, because a leftover may hold secrets. The same list appears in `--dry-run`, in the interactive prompt, and in the non-interactive refusal.

### D3. The decision happens before anything is removed (decided)

The leftover check and any prompt or refusal happen before worktrees and workspace state are removed, like the existing dirty-worktree checks ([ADR 0009](0009-delete-and-branch-safety.md)). A declined or refused prompt changes nothing: no worktree, branch, state file, or leftover is touched, so the owner can clean up and run the command again or pass the flag. This also keeps the workspace resumable; deleting `.wtg` first would leave a root that wtg can no longer identify. Implementation must classify wtg-owned entries correctly, including parents of nested worktree paths and `always.repos` symlinks, so they are not listed as leftovers.

### D4. Interactive runs ask once for the whole list, with No as the default (decided)

On a terminal, wtg shows the list and asks `Delete these N entries and remove <root>? [y/N]:` (singular for one entry). Only `y` or `Y` consents. On yes, wtg removes exactly the listed entries and then the root. On no, it leaves everything as described in D3 and exits non-zero. One batch decision is enough for v1; per-entry choices can be added if mixed leftovers turn out to be common.

### D5. Non-interactive runs refuse unless `--delete-leftovers` is given; `--yes` does not imply it (decided)

Without a terminal, cleanup refuses to remove leftovers unless `--delete-leftovers` is passed, and exits non-zero naming the entries and the flag. `--yes` does not imply `--delete-leftovers`. `--yes` answers safety prompts about work wtg knows about (dirty worktrees, unpushed commits, changed secrets), while leftovers are arbitrary files wtg never created. Letting a generic `--yes` delete them would allow a script or agent to wipe user files without a specific decision. `--delete-leftovers` means the user has seen the list and consents to deleting those entries; with it, no prompt is needed and `--yes` is irrelevant to this check.

### D6. Every command that removes a workspace root shares the rule (decided)

`delete`, `land --delete`, and `prune` use the same check and the same flag. `land` accepts `--delete-leftovers` only together with `--delete`. `prune` removes workspaces in parallel ([ADR 0034](0034-bulk-prune.md) D6), so it does not prompt from a parallel worker: on a terminal it collects roots with leftovers and asks once for the whole batch before removing anything; without a terminal it keeps each such workspace with a warning and a non-zero exit unless `--delete-leftovers` is given.

### D7. Exit status and output make refusal unambiguous (decided)

When leftovers stop a cleanup, `delete`, `land --delete`, and `prune` exit non-zero and never report success while the root remains. The output names the paths and says how to proceed: delete them manually, or pass `--delete-leftovers`. `--dry-run` lists the leftovers and says it would ask or would delete them with the flag; it never prompts and never removes anything ([ADR 0021](0021-dry-run.md)). Removal goes through `trace.FS`, so `--summary` records it ([ADR 0020](0020-command-summary.md)). Consented leftover removal happens before the workspace state is deleted, and if removing the root still fails afterwards (a leftover appeared, or the filesystem refused), the workspace state and index entry are saved again, so a rerun finishes the deletion instead of answering `space not found`; leftovers that were already removed need no second consent.

### D8. Agent guidance is part of the change (decided)

When wtg reports leftover entries and leaves a root behind, an agent presents the list to the owner and asks whether to delete them. It never moves, renames, or deletes files outside the repositories, and never removes the workspace root with its own tools. Only after the owner agrees does it rerun with `--delete-leftovers`. `skills/wtg/SKILL.md` records this rule. The rule is guidance; wtg's own refusal in D5 still protects the files when an agent ignores it.

## Open questions

- Should symlinks to directories be reported as symlinks and removed as links only? Yes for safety; make sure tests prove the target is untouched.
- Should known noise files such as `.DS_Store` be removed without asking? A pattern list would silently shrink the consent boundary, which this ADR avoids; start by asking for everything.
- Should `--delete-leftovers` accept paths for selective deletion? A single all-entries flag is simpler; selective cleanup can be done by hand before running wtg.
- Should the interactive prompt offer `all`/per-entry choices? Start with one batch decision and revisit if mixed cases matter.
- Does `prune` need an interactive batch prompt, or is requiring `--delete-leftovers` for prune enough? Keep the batch prompt if it stays simple; otherwise refuse non-interactively only.

## Alternatives considered

- **Auto-delete empty leftovers.** Rejected: zero bytes says nothing about intent, and an empty marker file is still a file the user created. Asking costs one keystroke.
- **Let `--yes` imply `--delete-leftovers`.** Rejected in D5: conflates routine safety prompts with deleting arbitrary user files.
- **Move leftovers aside automatically, as the agent did.** Rejected: relocating a file without being asked can lose track of it, put secrets in an unexpected place, and makes the root look empty when cleanup was not complete.
- **Remove the workspace root recursively by default.** Rejected: deletes arbitrary untracked content without consent.
- **Keep the warning-only behavior.** Rejected: exit 0 tells scripts and agents cleanup succeeded, and the agent has no supported way to proceed.
- **Never offer a flag; require manual cleanup.** Rejected: forces the user or agent to touch files outside wtg and makes scripted cleanup impossible.

## Consequences

- Workspace removal either completes fully or stops before changing anything when leftovers need a decision; there is no half-deleted workspace with stale worktrees.
- `delete`, `prune`, and `land --delete` need a pre-flight directory listing and a way to classify wtg-owned entries; recursive removal must not follow symlinks.
- CLI flags, help text, reference docs, site guides, and tests change when implemented.
- Scripts that ran `delete --yes` and tolerated a leftover root now get a non-zero exit and must remove the entries or pass `--delete-leftovers`.
- Agents get an explicit instruction and a safe consent path instead of an incentive to improvise.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

A user can inspect and remove leftover files with ordinary `ls` and `rm`, and remove the root with `rmdir` or `rm`. The behavior changes only wtg's own cleanup and exit status; nothing is written into repositories, and collaborators need neither wtg nor the flag.

## Follow-ups

None. Implemented: pre-flight leftover detection (wtg-owned entries versus user entries), metadata listing, the interactive prompt, `--delete-leftovers` on `delete`, `land`, and `prune`, and non-zero exit on refusal, with all removals through `trace.FS`; `prune` collects roots with leftovers and asks once before a batch; tests cover leftover files (empty and non-empty), directories, symlinks not followed, nested worktree parents not reported, interactive yes and no, non-terminal refusal, `--yes` without the flag still refusing, the flag deleting, dry-run, and summary recording; `skills/wtg/SKILL.md`, the site guides, the CLI reference, `CHANGELOG.md`, and an acceptance scenario are updated.
