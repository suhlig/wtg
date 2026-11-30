+++
title = "Carrying on without wtg"
description = "I stopped using wtg, or lost its state; is my work still there?"
weight = 110

[params]
nav_title = "Without wtg"
+++

wtg is a convenience, not a home for your work. Everything it creates is plain git: ordinary branches and linked worktrees. Nothing is stored in your repositories that only wtg can read, and your collaborators never need it. This guide shows that by losing wtg's state on purpose and carrying on with git alone.

Here a workspace `my-feature` holds one commit in `api`, and wtg's data directory has been deleted.

## 1. wtg No Longer Knows the Workspace

wtg keeps a small index of your workspaces outside the repositories. With the index gone, the workspace is unknown to it:

{{< transcript id="without-wtg" step="1" >}}

## 2. git Still Knows Everything

The worktree is registered in the main clone, and git lists it:

{{< transcript id="without-wtg" step="2" >}}

The commit is on an ordinary branch:

{{< transcript id="without-wtg" step="3" >}}

## 3. Finishing with git

Push the branch the usual way. The remote sees a normal branch, as it would from anyone:

{{< transcript id="without-wtg" step="4" >}}

Remove the worktree and the branch when you are done:

{{< transcript id="without-wtg" step="5" >}}

{{< transcript id="without-wtg" step="6" >}}

If you delete a workspace directory by hand instead, `git worktree prune` removes the stale entry (see the [FAQ](../faq/rm-rf.md)). The branch stays.

### What you have now

Your work is on a branch in your repository and on `origin`. Losing wtg's state cost you the convenience of its commands, nothing more.
