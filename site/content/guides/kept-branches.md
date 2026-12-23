+++
title = "Keeping Track of Stranded Branches"
description = "What happens to a local branch whose work is neither in main nor on a remote?"
weight = 49

[params]
nav_title = "Kept Branches"
+++

Removing a workspace does not delete its branches unless you pass `-d` or `-D`. If a local branch in one of the workspace's repositories is neither integrated into its effective base nor present on any remote, wtg reports it before removing anything and records it in a user-local ledger at `$XDG_STATE_HOME/wtg/kept-branches.yaml`, so the work stays visible after its worktree disappears.

## 1. Deleting the workspace

The close-out report names the repository, branch, tip, commits ahead of the base, last commit date, workspace, and copyable recovery commands. `--yes` accepts keeping and recording the branch; on a terminal wtg asks first with keep as the default.

{{< transcript id="kept-branches" step="1" >}}

## 2. Reviewing the ledger

`wtg kept list` reconciles the ledger on read, clearing entries whose branch is gone, integrated, or pushed, and shows the active reminders with repository, branch, tip, age, and last state. `wtg status` also shows a compact section while the ledger is non-empty.

{{< transcript id="kept-branches" step="2" >}}

## 3. Dropping a reminder

`wtg kept forget <repo> <branch>` removes the reminder without touching the branch. The branch stays ordinary git, so `git branch -v` finds it even if the ledger is lost.

{{< transcript id="kept-branches" step="3" >}}

{{< transcript id="kept-branches" step="4" >}}
