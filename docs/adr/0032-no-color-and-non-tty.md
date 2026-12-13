# ADR 0032: Honour `NO_COLOR`, `TERM=dumb`, and non-TTY output

- Status: Proposed
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

[ADR 0027](0027-scenario-docs-site.md) D6 measured that `wtg status` prints ANSI escapes through `| cat`, and that `NO_COLOR=1` and `TERM=dumb` change nothing. The styles live in `internal/ui/ui.go` (lipgloss). This leaks escape codes into logs, CI output, editor buffers, and agent transcripts, and it makes golden output tests depend on the environment. [Worktrunk](https://worktrunk.dev) honours the [no-color.org](https://no-color.org/) convention and detects a non-TTY, with an explicit color override for tests and demos.

## Problem

Make color and interactive decoration depend on the output destination and the standard environment variables, without changing the default interactive experience.

## Intent

```sh
wtg status | cat                 # plain text
NO_COLOR=1 wtg status            # plain text
TERM=dumb wtg status             # plain text
wtg status --color=always        # color even when piped (demos, transcripts)
```

## Decisions

### D1. One decision point in `internal/ui` (proposed)

`ui` computes a package-level `Color` policy once at startup, from: an explicit `--color=auto|always|never` flag, then `CLICOLOR_FORCE`, then `NO_COLOR` (present and non-empty), then `TERM=dumb`, then whether the writer is a terminal. `auto` is the default. All styles and symbols consult this policy; no command decides for itself.

### D2. Decoration follows the same policy (proposed)

Progress bars, spinners, the `~` busy marker, section rules, and any future hyperlinks are disabled by the same policy. A non-TTY run prints stable lines, one result per line, with no carriage returns. This is what makes `wtg status | grep` and transcript capture work.

### D3. `--color` is a global flag (proposed)

`--color=auto|always|never` is accepted before or after the subcommand, like `--summary` and `--dry-run`. `always` overrides `NO_COLOR` and non-TTY detection by design: an explicit request for color wins. `never` is useful for bug reports. An environment variable (`WTG_COLOR`) may mirror the flag for scripts; the ADR leaves that open.

### D4. Tests and docs set the environment explicitly (proposed)

Unit and acceptance tests run with `NO_COLOR=1` unless they assert on styling. The transcript recorder ([ADR 0027](0027-scenario-docs-site.md)) runs with `--color=always` so the documentation keeps its styled output; the site's converter remains the only place that interprets the escapes. This separates “what the tool prints interactively” from “what the pipeline records”.

### D5. No behavior change beyond presentation (proposed)

This ADR does not change exit codes, output wording, or ordering. It only removes escapes and interactive control characters when they are not wanted. The default interactive run looks the same.

## Open questions

- Should `CLICOLOR=0` and `FORCE_COLOR` also be honored? `NO_COLOR` and `TERM=dumb` cover the common cases; adding more conventions needs a precedence table and tests.
- Should `--color` be on every command or only the root? urfave/cli v3 persistent root flags make the root choice natural, but it must be accepted after the subcommand too (as `--summary` already is).
- Does `wtg path` need color suppression at all? It prints a bare path and should never be styled, regardless of policy.
- How should Windows terminals and `WT_SESSION` be treated? Prefer the terminal detection already provided by `golang.org/x/term`.

## Alternatives considered

- **Per-command color flags.** Repetitive, easy to miss, and inconsistent.
- **Always strip color when piped, ignore `NO_COLOR`.** Closer than today, but users explicitly setting `NO_COLOR` in an interactive terminal expect it to work.
- **Detect the writer type at every print site.** Disperses the policy and makes tests override many functions.

## Consequences

- Logs, CI output, editor buffers, and agent transcripts become readable and stable.
- The docs pipeline needs an explicit `--color=always` and a test that plain output really is plain.
- A small amount of global state in `ui` must be initialized before any command prints; `main` already owns that point.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

This changes only terminal presentation. It writes nothing and creates no shared artefact.

## Follow-ups

- Close the `NO_COLOR`/`TERM=dumb` item in [ADR 0027](0027-scenario-docs-site.md)'s open work.
- Add a `CHANGELOG.md` entry under *Unreleased → Fixed*.
- Acceptance tests: piped output contains no ESC; `NO_COLOR=1` and `TERM=dumb` contain no ESC; `--color=always` contains ESC.
