+++
title = "CLI Reference"
description = "Exhaustive command and flag reference for the wtg CLI."
weight = 10
+++

# CLI Reference

manage multi-repo feature workflows using git worktrees and Go workspaces

## Global Flags

The following flags apply to `wtg` and can be passed with any command:

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--color` |  | `auto` | color output: auto, always, or never (also honours NO_COLOR, TERM=dumb, CLICOLOR_FORCE) |
| `--config` |  |  | path to config file (default: $XDG_CONFIG_HOME/wtg/config.toml) (env: `"WTG_CONFIG"`) |
| `--dry-run` |  |  | print the plan without executing anything (opt-in per command; see wtg &lt;cmd&gt; --help) |
| `--summary` |  |  | print a list of git and filesystem commands that ran, to stderr after the run |


## Commands

## `wtg config`

**show and manage the wtg config file**

```sh
wtg config
```

With no subcommand, prints the resolved config file's raw contents
(or a note if none exists). Use the subcommands to scaffold a config
file, edit it in an editor, or print its resolved path.

### Subcommands

### `wtg config init`

**write a commented config template**

```sh
wtg config init [flags]
```

Writes a commented TOML config template. Refuses if the target
already exists; pass --force to overwrite. -o sets the output path;
-o - writes to stdout (and never refuses).

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--force` |  |  | overwrite an existing config file |
| `--output` | `-o` |  | output path, or - for stdout |

### `wtg config edit`

**open the resolved config file in $EDITOR**

```sh
wtg config edit
```

### `wtg config path`

**print the resolved config file path**

```sh
wtg config path
```

## `wtg repo`

**manage repositories**

```sh
wtg repo
```

Operates on the main repo clones (not workspace worktrees). Use these
commands to inspect and update the clones that wtg discovers under
discovery.root_dir.

### Subcommands

### `wtg repo status`

**show status of main repo clones**

```sh
wtg repo status [flags] [<repo>...]
```

Shows branch, dirty status, and ahead/behind counts for each discovered
repo clone. Without arguments, all repos are shown. Pass repo names to
filter the output. Use --long (-l) to also show each repo's remote URL
and local path. A repo argument of "." means the repo containing the
current directory.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--format` |  | `table` | output format: table or json |
| `--long` | `-l` |  | also show remote URL and local path |

### `wtg repo fetch`

**fetch from origin for all repos (no fast-forward)**

```sh
wtg repo fetch [<repo>...]
```

Downloads new commits from origin for each repo without updating any
local branches (equivalent to git fetch origin). Runs in parallel.
A repo argument of "." means the repo containing the current directory.

### `wtg repo sync`

**fetch and fast-forward repos to origin's default branch**

```sh
wtg repo sync [flags] [<repo>...]
```

Fetches origin and fast-forwards each repo's default branch (main, master,
etc.) if it has no uncommitted changes. Repos with uncommitted changes or a
diverged branch are skipped with a warning. Runs in parallel.
Use --progress to watch per-repo progress; ~ means a fetch is in flight.
A repo argument of "." means the repo containing the current directory.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--progress` |  |  | show live per-repo progress indicators |

### `wtg repo default-branch`

**show, set, or refresh repos' default branch**

```sh
wtg repo default-branch [flags] [<repo>...]
```

Resolves each repo's default branch and prints its value and source
(override, remote, or local). Without repo arguments it uses the repo
containing the current directory.

The value is cached in the repo clone's git config as wtg.defaultBranch,
which is also a user override: wtg repo default-branch --set &lt;branch&gt;
writes it, and --clear removes it and re-detects. An origin/HEAD that
points elsewhere is reported, never overwritten automatically.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--clear` |  |  | remove the stored value and re-detect |
| `--format` |  | `table` | output format: table or json |
| `--offline` |  |  | do not query the remote; use the cached origin/HEAD and local branches only |
| `--refresh` |  |  | re-detect instead of using the stored value |
| `--set` |  |  | override this clone's default branch (git config wtg.defaultBranch) |

### `wtg repo archive`

**retire main repo clones by moving them to an archive directory**

```sh
wtg repo archive [flags] <repo>...
```

Moves each named main repo clone out of the discovery area into
archive.root_dir, keeping the clone intact, and records where it came from.
Nothing is deleted, and without --remote no remote is touched.
A repo argument of "." means the repo containing the current directory.

Refuses if a clone has uncommitted changes, commits not on any remote, or
stashes unless --force is given. A clone with live (or stale) worktrees, one
referenced by a space, or one listed in always.repos is never archived; --force
does not override these.

When a repo's origin is on github.com, the exact gh command to archive it
upstream is printed at the end. Pass --remote to run that command instead,
archiving each repo upstream as part of the same all-or-nothing operation; it
requires the gh CLI (2.32+) and a github.com origin, and is idempotent (a repo
that is already archived upstream is left as is). Use --dry-run to see the plan
first.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--archive-dir` |  |  | override archive.root_dir for this run |
| `--force` |  |  | proceed despite uncommitted, unpushed, or stashed work |
| `--remote` |  |  | also archive each repo on GitHub via the gh CLI |

### `wtg repo unarchive`

**restore archived repo clones to their original locations**

```sh
wtg repo unarchive [flags] <repo>...
```

Moves each named repo clone out of archive.root_dir back to the
exact path it was archived from, and forgets its provenance record.

The local restore never touches a remote. Pass --remote to also unarchive the
repo on GitHub via the gh CLI; it requires the gh CLI (2.32+) and a github.com
origin, and is idempotent (a repo that is already unarchived upstream is left
as is). Use --dry-run to see the plan first.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--archive-dir` |  |  | override archive.root_dir for this run |
| `--remote` |  |  | also unarchive each repo on GitHub via the gh CLI |

## `wtg status`

**show status of repos and workspaces**

```sh
wtg status [flags] [<workspace>...]
```

Without arguments, shows a combined view: main repo clone status at the top,
then per-repo status for every workspace. The workspace containing the current
directory is shown first.

Each workspace repo row shows whether its branch is publishable: "no remote"
when the repo has no remote configured, "not pushed" when a remote exists but
the branch has no upstream, otherwise ahead/behind counts against upstream.

Pass one or more workspace names to show those workspaces explicitly.
Use --long (-l) to expand each dirty repo with its individual file changes.
A workspace argument of "." means the workspace containing the current
directory.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--format` |  | `table` | output format: table or json |
| `--long` | `-l` |  | show individual modified files per repo |

## `wtg new`

**create a workspace**

```sh
wtg new [flags] <workspace> [<repo>...]
```

Creates a workspace: a directory containing one linked git worktree per
repo, all on the same branch. A go.work file is written automatically when
any of the included repos have a go.mod.

At least one repo must be specified. If the branch already exists in a repo
it is checked out as-is — no reset or rebase is performed.
If the branch already exists in a repo it is checked out as-is — no reset or rebase is performed.

--read-only &lt;repo&gt; adds a repo as a member that is consumed, not changed: a
detached worktree at a pinned ref, with no branch of its own (see wtg add).
Repeat the flag for several repos; the positional repos stay ordinary
members, so at least one positional repo is still required. Without --ref the
ref is the version the positional repos' go.mod files select, else
origin/&lt;default branch&gt;. --ref applies to every --read-only repo.

A repo argument of "." means the repo containing the current directory; it is
accepted as a --read-only value too.

Any always.repos are symlinked into the workspace, any always.files are copied
into its root, always.secrets are seeded into each worktree when present in
the source repo, and any always.run hook fires once the workspace is created.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--base` |  |  | commit-ish to branch from (default: HEAD); origin/&lt;branch&gt; is also recorded as the base branch for rebase and land |
| `--branch` |  |  | branch name (default: &lt;git.branch_prefix&gt;&lt;workspace&gt;) |
| `--path` |  |  | workspace root path (default: &lt;spaces.root_dir&gt;/&lt;workspace&gt;) |
| `--read-only` |  |  | add &lt;repo&gt; as a read-only member: a detached worktree at a pinned ref (repeatable) |
| `--ref` |  |  | ref the read-only members are pinned to or follow (requires --read-only) |

## `wtg delete`

**delete a workspace and optionally its branches**

```sh
wtg delete [flags] [<workspace>]
```

Removes all worktrees in the workspace. By default, branches are left
untouched — use --delete-branch (-d) to delete merged branches or
--force-delete-branch (-D) to force-delete regardless of merge state.
A read-only member has no branch of its own, so -d and -D do not apply to it.

Prompts for confirmation if any repo has uncommitted changes or commits that
exist on no remote. Pass --yes to answer the prompt in scripts; without --yes
and without a terminal, delete refuses. A declined prompt exits non-zero, so
"wtg land && wtg delete && ..." stops. -d deletes a branch when no commit
exists only on it; a merged pull request for the branch counts as upstream
too, so a squash- or rebase-merged branch can be deleted with -d.

A repo whose always.secrets copy differs from the main clone (or whose source
no longer exists) is kept, with its branch, and delete exits non-zero; resolve
the difference and run delete again.

The workspace root directory is removed after worktrees are cleaned up.

Before removing worktrees, delete reports any local branch that is neither integrated into its effective base nor on a remote, keeps and records those branches in $XDG_STATE_HOME/wtg/kept-branches.yaml unless --no-record is given, and opens an interactive keep/record prompt (--yes accepts it; without --yes and without a terminal delete refuses). An explicit -D override names the branches it will force-delete before confirmation.

Anything in the workspace root that wtg did not create is a leftover entry.
On a terminal, delete lists leftovers and asks before removing them; without a
terminal it refuses and exits non-zero unless --delete-leftovers is passed.
--yes does not imply --delete-leftovers.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically. Pass "." to name the
workspace containing the current directory.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--delete-branch` | `-d` |  | delete branch if fully merged into upstream |
| `--delete-leftovers` |  |  | delete leftover entries in the workspace root without asking (never implied by --yes) |
| `--force-delete-branch` | `-D` |  | force-delete branch regardless of merge state |
| `--format` |  | `table` | output format: table or json |
| `--no-record` |  |  | do not record kept branches in the user-local ledger |
| `--yes` | `-y` |  | answer the confirmation prompt with yes (required when stdin is not a terminal) |

## `wtg add`

**add repos to a workspace**

```sh
wtg add [flags] [<workspace>] <repo>...
```

Creates a new worktree for each specified repo inside an existing workspace,
checking out the workspace's branch. Updates go.work automatically if the
workspace already has one.

If the branch already exists in a repo (locally or on the remote) it is
checked out as-is — no reset or rebase is performed.

--base names the commit-ish a new branch is created from. When it is
origin/&lt;branch&gt;, that branch is recorded as the repo's base, so wtg rebase
and wtg land target it instead of the repo's default branch.

Paths in always.secrets are copied from each source repo into its new
worktree when present.

With --read-only, a repo is added as a member that is consumed, not changed:
a detached worktree at a pinned ref, listed in go.work if it has a go.mod,
and invisible to push and land. Without --ref the ref is the version the other
members' go.mod files select, else origin/&lt;default branch&gt;. A plain
wtg add without --read-only on a read-only member promotes it to an ordinary
worktree.

A repo argument of "." means the repo containing the current directory.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--base` |  |  | commit-ish to create the branch from (default: HEAD); origin/&lt;branch&gt; is also recorded as the base branch for rebase and land |
| `--read-only` |  |  | add repos as read-only members: a detached worktree at a pinned ref |
| `--ref` |  |  | ref a read-only member is pinned to or follows (requires --read-only) |

## `wtg remove`

**remove repos from a workspace**

```sh
wtg remove [flags] [<workspace>] <repo>...
```

Removes the specified repos' worktrees from a workspace and updates go.work.
By default, branches are left untouched — use --delete-branch (-d) or
--force-delete-branch (-D) to also delete them.

Prompts for confirmation if any repo has uncommitted changes or unpushed
commits. To remove all repos at once, use wtg delete instead. -d deletes a
branch whose work is upstream, including a merged pull request, which
git's own ancestry check cannot see after a squash or rebase merge.

A repo argument of "." means the repo containing the current directory.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--delete-branch` | `-d` |  | delete branch if fully merged into upstream |
| `--force-delete-branch` | `-D` |  | force-delete branch regardless of merge state |

## `wtg exec`

**run a command in each repo of a workspace**

```sh
wtg exec [flags] [<workspace>] -- <cmd> [<args>...]
```

Runs a command in each repo's worktree, streaming output as it goes.
A header line identifies each repo. Execution continues even if a command
fails — all repos are attempted and failures are reported at the end.

With --parallel, all commands run concurrently. A progress indicator shows
live status. Output for each repo is buffered and printed serially in repo
order once all commands complete. If a command in one repo runs long, the
progress line names it.

Use --timeout to stop a command that runs longer than a given time in any repo
(a Go duration such as 90s or 10m). That repo is reported as timed out and the
others carry on. There is no timeout by default: exec runs your own commands,
and only you know how long they should take.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically. Use -- to separate the
workspace name from the command:

   wtg exec myfeature -- git status
   wtg exec myfeature -- go test ./...
   wtg exec -- git status            # workspace inferred from CWD

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--parallel` |  |  | run the command in all repos concurrently |
| `--timeout` |  |  | stop the command in a repo after this long, e.g. 90s (default: no limit) |

## `wtg push`

**push all branches in a workspace to origin**

```sh
wtg push [<workspace>]
```

Pushes the workspace's branch from each repo's worktree to origin in
parallel. Repos that fail are reported individually; others are not affected.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically. Pass "." to name the
workspace containing the current directory.

## `wtg rebase`

**rebase all branches in a workspace onto their base branch**

```sh
wtg rebase [flags] [<workspace>]
```

Fetches origin and rebases the workspace's branch onto origin/&lt;base branch&gt; in
every repo's worktree, in parallel, with --autostash so that uncommitted
changes are carried along. The base is the branch recorded when the workspace
was created (wtg new, or wtg add --base origin/&lt;branch&gt;), else the repo's
default branch; use --onto to name one branch for all repos.

A conflict aborts that repo's rebase and restores the worktree (including
uncommitted changes); the retry command is printed. Other repos are not
affected. Nothing is ever pushed.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically.
Use --progress to watch per-repo progress; ~ means a repo is busy.
Pass "." to name the workspace containing the current directory.

A read-only member is not rebased: one that follows origin/&lt;branch&gt; is
advanced, a pinned one is left alone, and a modified one is skipped.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--onto` |  |  | rebase onto origin/&lt;branch&gt; instead of each repo's base branch |
| `--progress` |  |  | show live per-repo progress indicators |

## `wtg land`

**publish each repo's branch as a merge or pull request**

```sh
wtg land [flags] [<workspace>]
```

For every repo in the workspace that has commits beyond origin/&lt;base&gt;,
either fast-forwards the remote base branch (strategy "merge") or
pushes the branch and creates a pull request (strategy "pr"). The base is the
branch recorded at new/add time (--base origin/&lt;branch&gt;), else the repo's
default branch.

Strategy is read from git config wtg.landStrategy (per-clone or via an
includeIf rule in ~/.gitconfig) and may be "merge", "pr", or "auto". The
command-line flag overrides it. When no setting is found, "pr" is used.
"auto" uses "merge" for non-GitHub hosts and, for GitHub, asks gh which
user is authenticated: "merge" when the remote owner is that user, "pr"
otherwise or when the check is inconclusive.

After all PRs are created, each one is updated with a sibling block
listing the other PRs in the workspace (use --no-link to suppress).

--delete runs wtg delete on the workspace when nothing needs attention,
leaving every branch in place. git config wtg.landDelete true makes that the
default when every branch-carrying repo's clone resolves it true; --no-delete
keeps the workspace instead. --delete-remote-branch removes origin/&lt;branch&gt;
after a merge-landing, where the commits are on the base branch already.
--delete-leftovers applies to that delete and requires effective deletion
(--delete or wtg.landDelete); it consents to removing leftover entries in
the workspace root.

The workspace argument is optional when run from inside a workspace.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--delete` |  |  | delete the workspace once every repo landed (branches are kept) |
| `--delete-leftovers` |  |  | with --delete, delete leftover entries in the workspace root without asking (never implied by --yes) |
| `--delete-remote-branch` |  |  | after a merge-landing, delete origin/&lt;branch&gt; (merge strategy only) |
| `--draft` |  |  | create pull requests as drafts (pr strategy only) |
| `--format` |  | `table` | output format: table or json |
| `--no-delete` |  |  | keep the workspace even when wtg.landDelete is set |
| `--no-link` |  |  | skip linking sibling pull requests |
| `--strategy` |  |  | override land strategy for all repos ("merge" or "pr") |

## `wtg prune`

**remove workspaces whose work is already integrated into their base**

```sh
wtg prune [flags] [<workspace>...] --all
```

Finds workspaces whose branch members are integrated into their effective base
branch (locally, or with --check-pr via a merged pull request), whose worktrees
have no uncommitted changes, and whose branches have no commits that exist only
locally. Integrated workspaces younger than --min-age are skipped.

Name one or more workspaces, or pass --all to consider every known workspace.
A candidate is removed like "wtg delete": worktrees and the workspace state
are removed; branches are kept unless --delete-branch is given
(--no-delete-branch is the default). --offline forbids all network checks;
--yes answers the same confirmation prompts delete would ask. Removing the
minimum-age guard (--min-age below 24h or --any-age) needs --any-age; --yes
never implies it.

Before removing anything, prune reports each candidate workspace's local
branches that are neither integrated into their effective base nor on a
remote, records the branches it keeps in the kept-branch ledger (suppressed
by --no-record), and lists leftover entries in each workspace root. On a
terminal it asks once for the whole batch; without one, a workspace with
leftovers needs --delete-leftovers and a workspace with kept branches needs
--yes, otherwise it is kept with a warning and a non-zero exit.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--all` |  |  | consider every known workspace (required when no workspace is named) |
| `--any-age` |  |  | prune workspaces of any age (disables the minimum-age guard; never implied by --yes) |
| `--check-pr` |  |  | ask gh for a merged pull request when local integration checks are inconclusive |
| `--delete-branch` |  |  | also delete each workspace branch (like delete -d) |
| `--delete-leftovers` |  |  | delete leftover entries in pruned workspace roots without asking (never implied by --yes) |
| `--format` |  | `table` | output format: table or json |
| `--min-age` |  | `24h0m0s` | skip workspaces created more recently than this (at least 24h unless --any-age) |
| `--no-delete-branch` |  |  | keep workspace branches (the default) |
| `--no-record` |  |  | do not record kept branches in the user-local ledger |
| `--offline` |  |  | do not query the remote (no gh calls) |
| `--yes` | `-y` |  | answer confirmation prompts with yes (required when stdin is not a terminal) |

## `wtg path`

**print the root path of a workspace**

```sh
wtg path [flags] <workspace>
```

Prints the absolute root path of a workspace to stdout. This backs the
wcd shell helper, which uses it to cd into a workspace by name.

### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--format` |  | `table` | output format: table or json |

## `wtg state`

**inspect and manage workspace state**

```sh
wtg state
```

Workspace state lives with the workspace in &lt;workspace&gt;/.wtg/state.yaml.
A regenerable cache index at $XDG_STATE_HOME/wtg/index.yaml remembers where
workspaces are, including ones whose directory was removed outside wtg.

### Subcommands

### `wtg state show`

**show a workspace's state record**

```sh
wtg state show [<workspace>]
```

Prints the state record for a workspace and where it was loaded from.
Without an argument it uses the workspace containing the current directory.

### `wtg state migrate`

**move legacy XDG workspace state into each workspace**

```sh
wtg state migrate
```

Copies every legacy $XDG_DATA_HOME/wtg/spaces/&lt;name&gt;.yaml file into
&lt;workspace&gt;/.wtg/state.yaml and updates the index. Legacy files are left in
place for one release. A workspace whose directory is missing keeps its
legacy file and is reported.

### `wtg state reindex`

**rebuild the workspace cache index from spaces.root_dir**

```sh
wtg state reindex
```

Scans spaces.root_dir at depth 1 for .wtg/state.yaml and rewrites
$XDG_STATE_HOME/wtg/index.yaml. Reports duplicate workspace names.

### `wtg state forget`

**drop a hand-deleted workspace from the index**

```sh
wtg state forget <workspace>
```

Removes a workspace's entry from the cache index without touching
its files. Use it after removing a workspace directory outside wtg.

## `wtg kept`

**review and manage kept branches not integrated into their base**

```sh
wtg kept
```

Branches that remain after a workspace removal and are neither integrated
into their effective base nor on any remote are recorded in a user-local
ledger at $XDG_STATE_HOME/wtg/kept-branches.yaml (default
~/.local/state/wtg/kept-branches.yaml). The ledger is a reminder only; the
branches themselves stay in git.

### Subcommands

### `wtg kept list`

**list kept branches, clearing entries that are now resolved**

```sh
wtg kept list [flags]
```

Shows active kept branches with repository, branch, tip, age, last state,
and workspace, and reconciles the ledger: entries whose branch is gone,
integrated into its base, or pushed to a remote are cleared.

#### Flags

| Flag | Alias | Default | Description |
|------|-------|---------|-------------|
| `--format` |  | `table` | output format: table or json |

### `wtg kept forget`

**remove an entry from the kept-branch ledger**

```sh
wtg kept forget <repo> <branch>
```

Removes an entry matching &lt;repo&gt; (path, short name, or base name) and
&lt;branch&gt; from the ledger without touching the branch.

