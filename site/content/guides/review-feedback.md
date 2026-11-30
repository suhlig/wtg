+++
title = "Review Feedback after the Workspace Is Gone"
description = "The pull requests are open and I cleaned up; now the reviewer asks for a change."
weight = 45

[params]
nav_title = "Review Feedback"
+++

You opened the pull requests with `wtg land`, deleted the workspace to keep your disk tidy, and now a reviewer asks for a change. The workspace is gone, but the branch is on `origin`, and that is all you need.

{{< note >}}
**Note:** `gh` is simulated here; git is real. The pull request URL comes from a stand-in for the GitHub CLI.
{{< /note >}}

## 1. The Workspace Is Gone

`delete -d` removes the worktrees and deletes the branches whose work is not lost:

{{< transcript id="review-feedback" step="1" >}}

The local branch was deleted because every commit on it also exists on `origin`.

## 2. Creating the Workspace Again

Use the same workspace name and repo. The branch does not exist locally any more, so wtg creates it from `origin/my-feature` and sets up tracking:

{{< transcript id="review-feedback" step="2" >}}

The commit the reviewer saw is there:

{{< transcript id="review-feedback" step="3" >}}

## 3. Pushing the Follow-up

Make the change and commit it. `push` sends it to the same branch, so the pull request updates:

{{< transcript id="review-feedback" step="4" >}}

`land` is safe to run again; it finds the open pull request instead of creating a second one:

{{< transcript id="review-feedback" step="5" >}}

### What you have now

The pull request has your follow-up commit, and nothing was recreated or lost. A workspace costs little to make and little to throw away, because the branch on `origin` is the thing that lasts.
