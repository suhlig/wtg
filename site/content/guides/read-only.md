+++
title = "Consuming Read-Only Dependencies"
description = "I only consume a library; keep it pinned and separate from the feature branch."
weight = 60

[params]
nav_title = "Read-Only Members"
+++

When a workspace only consumes a library or schema repository rather than modifying it, you can add it as a read-only member.

## 1. Adding a Read-Only Member

Add a repository as a detached, read-only worktree:

{{< transcript id="read-only-member" step="1" >}}

Read-only members are included in `go.work` so that the local build resolves against them, but they are not put on the feature branch.

## 2. Checking Status

Inspect the workspace status:

{{< transcript id="read-only-member" step="2" >}}

`wtg status` displays the pinned ref (`◇ read-only @ <ref>`) and will warn if the version required by consuming modules differs from the checked-out commit.
