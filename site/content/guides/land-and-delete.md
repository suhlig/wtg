+++
title = "Landing Changes and Cleaning Up"
description = "I am done; how do I get it into main, and which strategy?"
weight = 40

[params]
nav_title = "Land & Clean Up"
+++

Your feature is finished and tested. This guide explains how to preview and land your changes using the `merge` or `pr` strategy, and safely clean up the workspace.

## Choosing a Landing Strategy

| Strategy | When to use | Action taken |
|---|---|---|
| **`pr`** (default) | Shared or protected branches, or when pull requests need review | Pushes branch and opens a PR on GitHub; links sibling PRs |
| **`merge`** | Repositories you push to directly with fast-forward permissions | Fast-forwards remote `origin/main` to your branch tip |
| **`auto`** | Mixed personal and shared repositories | `merge` when the authenticated `gh` user owns the remote (or the host is not GitHub), `pr` otherwise or when the check is inconclusive; it says so when it falls back |

Set per-repository strategies using git config `git config wtg.landStrategy merge` (or `auto`) or pass `--strategy <merge|pr>` on the command line.

Before landing, check whether each repo's branch can be published at all. In the workspace status, the third column says how: `no remote` means the repo has no remote configured, so `wtg land` cannot publish it; `not pushed` means the branch was never pushed to its remote; otherwise the column shows the ahead/behind counts against upstream. When a workspace mixes repos with and without remotes, `wtg land` reports the local-only repos per repo (`skipped — no remote configured; wtg land cannot publish it`), still lands the others, and exits non-zero so you notice.

{{< transcript id="local-only-repo" step="1" >}}

A workspace may also mix remote-backed and local-only repos. `wtg land` reports the local-only ones per repo instead of failing on a raw git error, still lands the others, and exits non-zero so you notice:

{{< transcript id="land-local-only" step="1" >}}

{{< transcript id="land-local-only" step="2" >}}

## 1. Previewing with `--dry-run`

Preview the landing plan without making any remote mutations:

{{< transcript id="land-and-delete" step="1" >}}

## 2. Landing the Workspace

Publish the feature branch to `main`:

{{< transcript id="land-and-delete" step="2" >}}

## Landing through pull requests

With the default `pr` strategy, `wtg land` pushes each branch and opens a pull request per repo. Running it again finds the existing pull requests instead of creating new ones. Because the repos belong together, wtg also adds a block to each PR description that links its siblings; pass `--no-link` to suppress it.

{{< note >}}
**Note:** `gh` is simulated here; git is real. The pull request URLs below come from a stand-in for the GitHub CLI, so no pull request was actually opened.
{{< /note >}}

{{< transcript id="land-with-pr" step="1" >}}

Run it again and the same pull requests are found:

{{< transcript id="land-with-pr" step="2" >}}

If `land` says a branch is not a fast-forward, run `wtg rebase` first (see [Sync & Rebase](sync-and-rebase.md)).

## 3. Deleting the Workspace

Once changes are landed, delete the workspace and remove the feature branches:

{{< transcript id="land-and-delete" step="3" >}}

`wtg delete` checks for uncommitted changes, unpushed commits, and modified secrets before removing anything.

After a clean land, `land` prints the next step: remove the workspace with `--delete` and collect the branch with `wtg prune --delete-branch` (for a PR, the branch survives until the merge, then `wtg prune --check-pr --delete-branch` collects both). Setting `git config wtg.landDelete true` makes removal the default for a workspace whose branch-carrying repos all opt in — plain `wtg land` then publishes and removes the workspace in one command; `--no-delete` keeps it.

{{< transcript id="land-delete-config" step="1" >}}

### When a worktree directory is already gone

If a worktree directory was removed outside wtg — by hand, or by a tool that cleaned up — `wtg delete` does not fail: it reports the missing directory, prunes the stale worktree metadata in the main clone, and removes the workspace as usual.

{{< transcript id="delete-missing-worktree" step="1" >}}

### Batch cleanup with `wtg prune`

`wtg prune` finds workspaces whose branches are already integrated and removes them. Name the workspaces to consider or pass `--all`; running it without either is an error. The age guard defaults to 24 hours, and lowering it (including `--min-age 0`) requires `--any-age` — `--yes` never implies it. `--delete-branch` also deletes the integrated branches.

{{< transcript id="prune-scope" step="1" >}}

{{< transcript id="prune-scope" step="2" >}}

{{< transcript id="prune-scope" step="3" >}}

### What you have now

Your feature changes are safely integrated upstream and your workspace directories and worktrees have been cleaned up.
