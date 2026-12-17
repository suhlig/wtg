# ADR 0030: Interactive workspace picker

- Status: Rejected (we use tmux instead)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg status` prints every workspace, and shell completion offers names, but choosing a workspace still means reading a table and typing a name. [Worktrunk](https://worktrunk.dev)'s `wt switch` opens an interactive picker with live previews of diffs, logs, PRs, and CI status. The same friction appears in wtg once a user has more than a handful of workspaces: the names are memorable, the state behind each name is not.

## Problem

Let a user browse workspaces, see enough about each one to choose, and act on the chosen one without leaving the terminal.

## Intent

```sh
wtg pick                 # browse and switch
wtg pick --full          # include network-backed PR/CI columns
wtg switch               # no argument: open the picker on a TTY
```

## Decisions

### D1. A dedicated `wtg pick` command (proposed)

`wtg pick` is the command. `wtg switch` with no argument opens the same picker when stdin and stdout are terminals; otherwise it returns the existing usage error. Keeping the picker under its own verb makes it discoverable and leaves `wtg switch <name>` script-friendly.

### D2. Rows are workspaces, with per-repo detail in the preview (proposed)

Each row shows the workspace name, branch, repo count, dirty-repo count, ahead/behind counts against each repo's base, read-only-member count, and the marker from [ADR 0044](0044-workspace-vars-and-markers.md). The preview pane shows the equivalent of `wtg status <name> --long`: each repo, its path, clean/dirty state, ahead/behind, base, and read-only pin or drift. A workspace with an ambiguous name or a missing state file is shown as an error row, not silently omitted.

### D3. Local by default; network only with `--full` (proposed)

The picker must open quickly. By default it runs only local git reads and never calls `gh`. `--full` adds PR numbers, CI status, and LLM summaries once [ADR 0033](0033-pr-aware-workspaces.md) and [ADR 0042](0042-llm-messages.md) exist, with a visible loading state per row. A slow network call must not block the list from rendering.

### D4. Keys act through the existing commands (proposed)

`Enter` switches (via [ADR 0029](0029-shell-integration-and-switch.md)); `c` creates a workspace from the typed filter; `d` deletes the selected workspace after the same safety checks and confirmation as `wtg delete`, and never force-deletes; `r` refreshes; `/` filters; `o` opens a PR URL when one is known; `?` shows help; `q` quits. The picker does not implement its own delete, land, or branch logic.

### D5. A non-interactive fallback exists (proposed)

When not attached to a terminal, `wtg pick` prints the same rows as a plain table, or as JSON once [ADR 0031](0031-json-output.md) lands. This keeps scripts and agents from needing a pseudo-terminal.

### D6. The TUI dependency is an explicit decision (proposed)

The picker needs cursor control, filtering, and a preview pane. The repository currently has no TUI dependency; adding one (for example Bubble Tea) is a real cost in binary size, supply-chain surface, and test style. A line-based fallback using the existing prompt code is possible but does not give a live preview. This ADR does not choose a library; it records that the choice must be made before implementation and that the picker must degrade to the non-interactive fallback if the chosen library cannot initialize.

## Open questions

- Is a TUI dependency acceptable, or should `wtg pick` be a numbered prompt with a preview printed after selection? The latter is much cheaper and still useful.
- Should the picker list repos that are not in any workspace, to support “create a workspace from these repos”? That mixes two models and may be better as a second tab or a separate `wtg new` picker.
- Should the main clones (`wtg repo status`) appear as a pinned first row?
- Should previews run `wtg status` recursively, or share the rendering code directly? The latter avoids process overhead and output drift.
- How should the picker behave while another `wtg` command is mutating a workspace? A refresh should show the new state, not a cached one.

## Alternatives considered

- **Extend `wtg status` with an interactive mode.** Hides a large behavior change behind a read-only verb and makes `status` harder to script.
- **Rely on shell completion plus `wtg status`.** No new dependency, but no preview and no create/delete in one place.
- **Build a web UI.** Out of scope for a CLI and adds a server and browser dependency.

## Consequences

- Users can choose by state rather than by name, which is the main benefit once workspaces accumulate.
- The picker needs tests that do not depend on a real terminal, and a deterministic non-interactive mode.
- If a TUI library is added, it becomes part of the project's dependency and release story.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

The picker is a local UI over state that already exists. It writes nothing to repositories, remotes, or shared files. Create and delete go through the existing commands and their safety rules.

## Follow-ups

- Decide the TUI dependency, or choose the line-based fallback.
- Define the row and preview schema so [ADR 0031](0031-json-output.md) can reuse it.
- Add a golden test for a workspace with a read-only member, a symlink, and a dirty worktree.
