# ADR 0041: A lifecycle hook framework

- Status: Postponed (maybe later)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

wtg currently has one lifecycle hook: `always.run`, an executable started after a workspace is created, changed, or deleted, which receives the event type and path through environment variables ([ADR 0017](0017-always-run-best-effort-hook.md)). Everything else in `always` (`repos`, `files`, `secrets`) covers setup, not automation. [Worktrunk](https://worktrunk.dev) has ten hooks across five events, each with a blocking `pre-` and a background `post-` variant, named commands that run concurrently, ordered pipeline blocks, template variables (`{{ branch }}`, `{{ worktree_path }}`, `{{ vars.x }}`), and an approval gate for project-supplied commands. Users coming from worktrunk will expect more than one script.

## Problem

Let users automate per-event work (fetch, install, build, start a server, notify, lint) without writing one dispatcher script that branches on an event string, and without making every post-step block workspace creation.

## Intent

```toml
# ~/.config/wtg/config.toml
[hooks.post-create]
install = "go mod download"
server  = "go run ./cmd/server"     # background, logged

[hooks.pre-delete]
save-artifacts = "cp -r ./testdata /tmp/wtg-{{workspace}}"

[hooks.post-land]
notify = "curl -fsS https://example.invalid/hook"
```

```sh
wtg new my-feature api web
wtg hook post-create my-feature     # run on demand
wtg hook --list
```

## Decisions

### D1. A small, explicit event set (proposed)

Start with `pre-create`, `post-create`, `pre-remove`, `post-remove`, `pre-delete`, `post-delete`, `post-rebase`, `post-push`, `pre-land`, and `post-land`. Each event has a defined point in the command: `pre-*` before the mutation, `post-*` after it succeeded. Events that would run inside a parallel per-repo loop (`push`, `rebase`, `land`, `remove`) are emitted per repo and carry the repo variables; `create` and `delete` are workspace-level. This is smaller than worktrunk's set on purpose: commit and merge are not wtg operations ([ADR 0019](0019-workspace-land.md) keeps landing separate from committing).

### D2. Named commands, with an optional ordered pipeline (proposed)

An event is a table of named commands. Named commands in one event run concurrently by default, because setup steps are usually independent. A dependency chain uses an array of tables, run in order, with the named commands inside a block concurrent:

```toml
[[hooks.post-create]]
install = "go mod download"

[[hooks.post-create]]
build = "go build ./..."
test  = "go test ./..."
```

A single string is shorthand for one command. A failing `pre-*` command aborts the operation; a failing `post-*` command is reported but does not undo the operation unless `--strict` is given. This follows worktrunk's model closely because it is already understood.

### D3. Template variables are small and shell-safe (proposed)

Commands expand `{{workspace}}`, `{{branch}}`, `{{workspace_path}}`, `{{repo}}`, `{{repo_path}}`, `{{worktree_path}}`, `{{event}}`, `{{args}}`, and later `{{vars.<key>}}` ([ADR 0044](0044-workspace-vars-and-markers.md)). Expansion is a deliberate small parser, not a general template language: unknown names are an error, and a value used inside a shell command is quoted for the platform unless the author writes `{{raw.branch}}`. A `sanitize` filter mirrors worktrunk's path-safe branch form. The exact syntax (`{{branch}}` vs `{{ .Branch }}`) is an open question; user-facing brevity argues for the former.

### D4. Blocking and background are distinct (proposed)

`pre-*` commands run in the foreground and block; their output goes to the terminal. `post-*` commands run in the background by default, with output written to a log under `~/.local/state/wtg/logs/<workspace>/<event>-<timestamp>.log`; the command prints the path. `wtg hook <event> --foreground` runs a post hook inline for debugging. `--no-hooks` skips hooks on the commands that run them, and `--timeout` bounds each hook. Background hooks must not outlive a failed operation in a way that mutates a workspace that is being rolled back; post hooks run only after the saga commits.

### D5. Hooks are user-local in v1 (proposed)

wtg's [ADR 0022](0022-no-tool-dependency.md) forbids shared artefacts, so this ADR does not add a committed project hook file. Hooks live in `~/.config/wtg/config.toml`. A future project-hook feature would need an explicit opt-in and the approval UX worktrunk uses (show the exact commands, save per project, re-approve on change, `--yes`), and it should be a separate ADR. This is the deliberate divergence from worktrunk: shareable team hooks are useful, but they cross wtg's no-footprint line.

### D6. `always.run` keeps working (proposed)

`always.run` remains supported and is documented as the single-script form of the post hooks. It receives the same environment variables as before, so existing users do not have to migrate. The docs mark it as the compatibility path; new automation should use typed hooks. Runtime behavior does not change until a deprecation ADR says so.

### D7. Execution context and environment are documented (proposed)

For workspace-level hooks, the working directory is the workspace root; for per-repo hooks, it is that repo's worktree. Every hook receives `WTG_EVENT`, `WTG_WORKSPACE`, `WTG_WORKSPACE_PATH`, `WTG_BRANCH`, and, per repo, `WTG_REPO`, `WTG_REPO_PATH`, and `WTG_WORKTREE_PATH`. The environment is inherited otherwise. Hooks do not run for read-only members or symlinks unless the event explicitly concerns them; a read-only member has no branch to install or build for in the same way.

### D8. Failures have explicit consequences (proposed)

A `pre-*` failure stops the command before mutation and exits non-zero, with the failing command named. A `post-*` failure is reported, the log path is printed, and the command exits non-zero only with `--strict`; otherwise a broken dev server should not make a successful workspace creation look failed. A timeout is a failure. A hook that cannot start (missing executable, permission) is reported the same way.

## Open questions

- Template syntax: `{{branch}}` is friendly but needs a custom parser; `{{ .Branch }}` reuses Go templates but is noisier in TOML. Which is worth the code?
- Concurrency: concurrent named commands can race on the same files. Worktrunk documents this and relies on ordered blocks. Should wtg default to sequential for safety and offer `parallel = true`, the inverse of the proposal?
- Should project hooks ever be supported? If yes, they need the approval model and a way to keep them out of repositories that do not want them; if no, say so in ADR 0022's terms.
- Where do logs live and how are they pruned? A log per event per workspace grows without bound; a retention setting or `wtg config logs clear` is needed.
- Should hooks run inside the saga (with an undo step) or strictly before/after it? Running arbitrary user code as a rollback step is risky; before/after is simpler and should be the default.
- How do hooks compose with `--dry-run`? They should print the expanded commands, never execute, and be visible in `--summary`.

## Alternatives considered

- **Keep only `always.run`.** One script can dispatch on the event, but it cannot distinguish blocking from background work and cannot express per-repo steps cleanly.
- **A general plugin system.** Far more surface than the problem needs; hooks are enough.
- **Project hooks from day one.** Useful for teams, but conflicts with ADR 0022 and needs approvals, a file format, and trust decisions.
- **A single event with a `phase` variable.** Pushes the dispatch back into user scripts and loses the pre/post failure semantics.

## Consequences

- Automation becomes composable and per-event, and background work no longer blocks workspace creation.
- wtg gains a configuration surface that must be validated, documented, and tested for quoting and failure behavior.
- The divergence from worktrunk (no project hooks) is explicit and can be revisited with an approval design.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Hooks run user-local commands configured in the user's own file. Nothing is written to a repository or remote. A collaborator who does not use wtg sees only the ordinary effects of the commands the user chose to run.

## Follow-ups

- Decide the template syntax and concurrency default with a small prototype.
- Define the event-to-command-point table and test each event with `--dry-run`.
- Decide whether `always.run` gets a deprecation timeline or stays permanently.
