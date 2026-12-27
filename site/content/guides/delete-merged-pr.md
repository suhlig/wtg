+++
title = "Cleaning Up after a Squash Merge"
description = "My pull requests were squash-merged on GitHub; why can wtg delete the branches?"
weight = 47

[params]
nav_title = "After a Squash Merge"
+++

Your reviewer merged the pull requests with GitHub's squash button, and GitHub deleted the branches on `origin`. This guide shows why `wtg delete -d` still removes your local branches, and when it would not.

{{< note >}}
**Note:** `gh` is simulated here; git is real. The two pull requests were opened with `wtg land`, and then squash-merged and marked merged outside wtg.
{{< /note >}}

## Why git alone would hesitate

A squash merge writes a new commit on `main`. Your feature commits are not ancestors of it, and with the branch gone from `origin`, they exist on no remote. To git, and to wtg's safety check, they look like unpushed work.

## 1. Deleting the Workspace

`-d` deletes a branch only when no commit exists on it alone. Before refusing, wtg asks `gh` about the branch's pull request. A merged pull request whose head is exactly the branch tip means the work is upstream, and the row names it:

{{< transcript id="delete-merged-pr" step="1" >}}

## 2. Nothing Left Behind

The workspace is gone, and so is the branch in the main clone:

{{< transcript id="delete-merged-pr" step="2" >}}

## When wtg keeps the branch

The lookup never makes `delete` less safe. The branch is kept, as `-d` would without it, when:

- `gh` is missing, not authenticated, or the lookup fails;
- the pull request was closed without being merged;
- you committed to the branch after the merge, so its tip is not what was merged.

In those cases `wtg delete -D` is the way out once you have looked at what would be lost.

## Local-only repositories

When the branch's commits exist on no remote and no merged PR is found, `-d` also accepts integration into the repository's local base branch, using the same six local checks as `wtg prune`: branch tip equals base, ancestry, empty diff, equal tree, clean simulated merge, or a matching patch-id. A branch merged locally into `main` in a repository with no remote at all is therefore deleted without `-D`, and the row names the matched check. If it is not integrated, the refusal says `exist only locally (no remote configured)`.

{{< transcript id="delete-local-merged" step="1" >}}

### What you have now

The workspace and its branches are gone from your machine, and the merged work is on `main`.
