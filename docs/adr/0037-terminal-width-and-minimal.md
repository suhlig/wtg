# ADR 0037: Terminal-width-aware output and `--minimal`

- Status: Postponed (good idea, maybe later)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg status` and `wtg repo status` render tables through `internal/ui.Table` (lipgloss). The tables grow with the number of repos and with fields such as branch, base, ahead/behind, and read-only pins. `repo.go` and `exec.go` each carry a private `termWidthFn` used for progress output, which shows that width awareness exists but is not shared. [Worktrunk](https://worktrunk.dev) sizes its list to the terminal, drops the least important columns first, and names the hidden ones in a footer; `--minimal` goes further and shows only identity and state.

## Problem

Keep tables readable on narrow terminals and in wide ones, without hiding information silently and without making piped output depend on the terminal.

## Intent

```sh
wtg status                 # fits the terminal; footer names hidden columns
wtg status --minimal       # name, state, path only
wtg status --wide          # all columns, no dropping
wtg status | cat           # full, stable output (no width-based dropping)
```

## Decisions

### D1. One width source in `internal/ui` (proposed)

`ui.Width()` returns the terminal column count from `term.GetSize` on stdout, falls back to `$COLUMNS` when it is a positive integer, and returns `0` meaning “unknown”. Tests override one variable, replacing the two private `termWidthFn`s in `repo.go` and `exec.go`. Width is read once per render, not per row.

### D2. Columns have priorities, and dropping is announced (proposed)

Each command declares its columns in priority order. When the table does not fit, the renderer drops from the lowest priority upward until it fits; a footer line names the dropped columns, for example `hidden: Base, Ahead/Behind`. A dropped column is never silently omitted. The highest-priority columns (workspace/repo name, state, branch) are never dropped; if they do not fit, the name is truncated with `…` and the full value remains available in `--wide` and `--long`.

### D3. `--minimal` and `--wide` are explicit escape hatches (proposed)

`--minimal` selects a fixed, small column set (name, state, path) and skips expensive fields such as ahead/behind and read-only drift. `--wide` disables dropping and truncation, even if the terminal is narrow; it is the mode to use in a wide terminal, a pager, or a bug report. `--long` keeps its existing meaning (individual dirty files per repo) and implies `--wide`.

### D4. Piped output is full and stable (proposed)

When stdout is not a terminal, width is treated as unknown and no columns are dropped or truncated. This is the same rule as [ADR 0032](0032-no-color-and-non-tty.md): scripts and golden tests see the complete data, and the interactive view adapts. `--format=json` ([ADR 0031](0031-json-output.md)) always carries every field regardless of width.

### D5. Truncation is display-only and measured in display cells (proposed)

lipgloss already measures visual width. Truncation appends `…` and applies to names, messages, and paths; it never cuts in the middle of an ANSI escape or a multi-byte rune. A truncated cell's full value is recoverable with `--wide` or `--long`, and the documentation says so.

### D6. The footer is not a status message (proposed)

The “hidden: …” footer is part of the table output, written to stdout, so a reader of a saved log knows what was omitted. It is suppressed by `--minimal`, `--wide`, and machine formats. Progress and warnings remain on stderr.

## Open questions

- What is the default when `$COLUMNS` is set but stdout is a pipe? D4 says full output; scripts sometimes set `COLUMNS` anyway. Prefer the TTY check first.
- Should `status` default to `--wide` when the terminal is very wide, or keep a maximum? A maximum keeps lines scannable; no maximum uses the space.
- Should column priorities be configurable? Probably not in v1; a fixed order per command is easier to document.
- How should `--minimal` interact with [ADR 0034](0034-bulk-prune.md)'s plan output and [ADR 0038](0038-statusline.md)? Both should reuse the same renderer where possible.
- Does `wtg exec`'s progress line need the same width logic, or is its own truncation sufficient? Share the helper.

## Alternatives considered

- **Always print all columns and let the terminal wrap.** Wrapping destroys row alignment and is worse than dropping.
- **Hard-code an 80-column layout.** Wastes wide terminals and still breaks on long repo paths.
- **Only support `--wide`/`--minimal` with no automatic dropping.** Simpler, but the default becomes unreadable on narrow terminals.
- **Put the hidden-column notice on stderr.** A saved stdout log would then claim more than it contains.

## Consequences

- Tables stay readable across terminal sizes, and the reader always knows what was omitted.
- The two private width helpers disappear, and tests can simulate a narrow terminal in one place.
- Column priority becomes part of each command's output contract and needs golden tests at several widths.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Presentation only. No file, ref, or remote state changes.

## Follow-ups

- Replace `termWidthFn` and `execTermWidthFn` with `ui.Width()`.
- Add width-parametrized golden tests for `status`, `repo status`, and `land`.
- Document `--minimal`, `--wide`, and the hidden-column footer in the CLI reference.
