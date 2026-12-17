# ADR 0039: Reap processes when a workspace is deleted

- Status: Postponed (maybe later)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg delete` removes worktrees, and `wtg exec` can start long-running commands in them. Neither stops a dev server, watcher, language server, or test runner that is still running with its working directory inside a worktree. The process keeps running after the directory is gone, holds ports and file descriptors, and is hard to find later. [Worktrunk](https://worktrunk.dev) addresses this with `wt remove --reap` (terminate processes whose cwd is under the worktree, leaving interactive terminals alone) and `wt step tether` (kill a process tree when its worktree is removed). wtg already runs git in its own process group and stops it on timeout and Ctrl-C ([ADR 0026](0026-network-timeout-and-slow-repo-visibility.md)), so the primitives are familiar.

## Problem

Let a user remove a workspace without leaving orphaned processes behind, without making deletion more dangerous by default.

## Intent

```sh
wtg delete --reap my-feature
wtg delete --reap --dry-run my-feature   # list what would be stopped
```

## Decisions

### D1. Reaping is opt-in on `delete` (proposed)

`--reap` is off by default. Killing processes is destructive and can hit something the user did not expect; a flag makes the intent explicit and keeps the ordinary delete path unchanged. `wtg delete --reap` performs the same safety checks as `delete`, then reaps, then removes the worktrees.

### D2. Reap processes whose working directory is inside a worktree (proposed)

For each worktree being removed, find processes whose current working directory is the worktree or below it. Do not reap processes whose cwd is merely on the same filesystem or whose command line mentions the path: cwd is the reliable signal for a server started in that directory. The implementation may use `/proc` on Linux and a platform-specific call or `lsof` on macOS; the choice is an open question.

### D3. Leave interactive processes alone (proposed)

A process with a controlling terminal is likely an interactive shell or a terminal editor; deleting its cwd would leave it in a broken state, but killing it would be worse. Such processes are reported as skipped, not killed. This matches worktrunk's rule and avoids the worst surprise.

### D4. Terminate politely, then forcefully, and report (proposed)

Send `SIGTERM` to the process group, wait a short grace period, then `SIGKILL` what remains. Print one line per process or per group with the signal outcome, and a summary count. A process the user cannot signal (permissions, another user) is reported and does not abort deletion; the worktree is still removed, and the user is told what may still be running.

### D5. `--dry-run` lists the processes and signals (proposed)

`--reap --dry-run` runs only discovery and prints the commands or PIDs, the cwd, and the signal that would be sent. It goes through the recorder from [ADR 0021](0021-dry-run.md), so the plan is testable and never stale.

### D6. Unix first, Windows explicitly best-effort (proposed)

Process discovery and signals differ across platforms. Unix is the supported case; on Windows the command reports that reaping is unavailable rather than guessing. The help text says so. A later ADR can add a Windows implementation if there is demand.

### D7. `exec` is not changed by this ADR (proposed)

`wtg exec` remains a foreground command with `--timeout` and Ctrl-C handling. A `--tether`-style mode that kills a command when a workspace disappears is a separate feature; it needs a supervisor process or a pid file and should not be smuggled into `delete`.

## Open questions

- Discovery mechanism: a new `gopsutil`-style dependency, platform files with `syscall`, or shelling out to `lsof -a +D`? Shelling out is portable but slow on large trees and adds parsing; a dependency is more code and supply chain. Pick after a spike on Linux and macOS.
- Should `--reap` also stop processes for read-only members and symlinks? Read-only worktrees are still worktrees and may host a server; symlinks point at the main clone, whose processes should not be killed. Proposed: reap read-only worktrees, never symlinks.
- What grace period? A fixed short value (for example 5 seconds) is predictable; a config key is more flexible. Start fixed.
- Should the current worktree be reaped last, as it is deleted last? Yes, to avoid killing the shell's own helper before the command finishes.
- Is a marker or pid file worth writing for commands started by `wtg exec`, so reaping can target exactly them? That would make `--tether` cheap but adds state; likely a separate ADR.

## Alternatives considered

- **Reap by default.** Convenient, but deleting a workspace should not silently kill a user's processes.
- **Only `exec --tether`.** Does not help servers started outside wtg, which is the common case.
- **Advise the user to stop servers manually.** Leaves the orphan problem and the port conflicts.
- **Kill every process with an open file under the worktree.** Too broad: editors, shells, and unrelated readers would be hit.

## Consequences

- A deleted workspace leaves no orphaned dev servers or watchers when the user asks for it.
- The feature needs platform-specific code and careful tests with real child processes.
- Reaping failure is reported but does not make deletion fail, which keeps the command's contract simple.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Reaping uses the operating system's process and signal interfaces, not repository state. It adds no file, ref, or remote artefact. Without wtg, the same effect is manual (`lsof`, `kill`), and the ADR documents that.

## Follow-ups

- Spike process discovery on Linux and macOS and decide dependency vs platform files.
- Add a test that starts a child with a worktree cwd and asserts it is gone after `--reap`.
- Document the interactive-process exception and the Unix-only limitation.
