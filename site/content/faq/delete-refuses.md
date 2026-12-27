+++
title = "Why won't wtg delete my workspace?"
description = "Delete refuses when work could be lost, or when it cannot ask you."
weight = 30
+++

`wtg delete` prioritizes safety and will refuse or prompt for confirmation if:

1. There are **uncommitted changes** in any worktree.
2. There are **unpushed commits** that exist on no remote branch.
3. A local copy of an **`always.secrets`** file was edited and differs from the source clone.
4. It is running in a non-interactive script / pipeline without `--yes`.
5. The workspace root holds **leftover entries** wtg did not create, and `--delete-leftovers` was not passed (`--yes` does not imply it).

Here the workspace has one commit that exists on no remote, and the command runs without a terminal:

{{< transcript id="refusals" step="2" >}}

`--dry-run` shows what would be removed without asking or changing anything:

{{< transcript id="refusals" step="3" >}}

To force-delete branches and ignore unmerged commits, use `wtg delete -D` (or `--yes` in scripts).

If the pull requests were squash-merged on GitHub, `wtg delete -d` recognises that; see [Cleaning Up after a Squash Merge](../guides/delete-merged-pr.md). For a repository with no remote at all, a branch whose work is integrated into its local base branch is accepted too.

For leftovers in the workspace root, see [Deleting a Workspace with Leftover Files](../guides/leftovers.md). If a branch was kept because its work is neither in its base nor on a remote, `wtg kept list` shows it and `wtg kept forget <repo> <branch>` drops the reminder.
