+++
title = "Deleting a Workspace with Leftover Files"
description = "What happens when the workspace root holds files wtg did not create?"
weight = 48

[params]
nav_title = "Leftover Files"
+++

`wtg delete` removes the worktrees, `go.work`, `always.files` copies, and `.wtg`, then removes the workspace root. Anything else in that root is a **leftover**: a scratch note, an editor directory, an empty marker file, or a symlink. wtg lists each top-level entry with its type and size and never reads its contents, because a leftover may hold secrets.

## 1. Refusing without consent

In a script or agent without a terminal, `wtg delete` refuses to remove leftovers and exits non-zero, naming the entries and the flag that grants consent. `--yes` answers safety prompts about work wtg knows about, but it does not imply `--delete-leftovers`:

{{< transcript id="workspace-root-leftovers" step="1" >}}

The workspace is untouched, so you can inspect the files or move them aside yourself.

## 2. Explicit consent

Passing `--delete-leftovers` consents to removing the listed entries, then removes the root. On a terminal, wtg asks once for the whole list with No as the default instead:

{{< transcript id="workspace-root-leftovers" step="2" >}}

`wtg land --delete --delete-leftovers` and `wtg prune --delete-leftovers` use the same rule. `--delete-leftovers` on `wtg land` requires effective workspace deletion (`--delete` or `wtg.landDelete`).

Consented leftovers are removed before the workspace state is deleted. If removing the root still fails afterwards, wtg saves the state again so a rerun can finish the deletion; leftover entries that were already removed need no second consent.
