# ADR 0036: Global `-C` and `--config-set` overrides

- Status: Rejected for now (revisit if the need arises)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

wtg's global flags are `--config`, `--summary`, and `--dry-run` (`main.go`). Commands infer the workspace from the current directory, and configuration comes from `$WTG_CONFIG`, `--config`, or the XDG default. Two gaps show up in tests, CI, and agent use: there is no way to run a command as if the process had started in another directory, and there is no way to override one config value for one invocation without writing a temporary file. [Worktrunk](https://worktrunk.dev) has `-C <path>` and repeatable `--config-set key=value`, and the latter is used throughout its test suite and documentation.

## Problem

Make wtg invocations location-independent and let one run use a config value that is not in the user's file, without persisting anything.

## Intent

```sh
wtg -C ~/spaces/my-feature status
wtg --config-set git.network_timeout=90s repo sync
wtg --config-set 'discovery.root_dir=/tmp/repos' status
```

## Decisions

### D1. `-C <path>` changes the working directory before resolution (proposed)

`-C` is a global flag accepted before or after the subcommand, like `--summary`. `main` applies it before any command runs, so `.` resolution, workspace inference, repo discovery, and relative `--path` values all see the new directory. A missing or non-directory path fails before any mutation. `-C` is the direct analogue of git's flag and does not change the user's shell.

### D2. `--config-set key=value` is repeatable and in-memory (proposed)

Each occurrence parses one key path and value and applies it to the loaded config after the file and environment, before the command reads it. Keys use the TOML path (`git.network_timeout`, `discovery.root_dir`, `always.repos`). Values are parsed as the target field's type: durations, booleans, integers, and strings. Arrays use a documented form (a comma-separated value or a JSON array; one form must be chosen). An unknown key is an error, not a silent no-op. Nothing is written to disk.

### D3. Precedence is explicit and testable (proposed)

The order is: command-specific flags, then `--config-set`, then `WTG_*` environment variables, then the config file, then built-in defaults. A command flag that duplicates a config key wins. `--config-set` is intended for one-off overrides and tests; it is not a way to persist configuration, and `wtg config init` remains the way to write a file.

### D4. Environment and secrets are not overridable this way (proposed)

`--config-set` does not set `WTG_CONFIG`, does not inject environment variables into hooks or `exec`, and cannot introduce a secret. It only changes wtg's own config values. A value that names an executable (`always.run`, a future LLM command) is allowed but runs under the same rules as the file value; it is the user's own command line, not a repository-supplied one.

### D5. The flags are global and documented as such (proposed)

Both flags are root flags in urfave/cli v3, so they are persistent and accepted in either position. `wtg --help` lists them under Global Options. The test harness uses `-C` instead of `os.Chdir` where possible, and `--config-set` instead of writing temporary config files, which makes tests parallel-safe. Acceptance transcripts show the flags where they clarify the setup.

## Open questions

- Array syntax: `--config-set 'always.repos=docs,tools'` is easy to type but cannot express a value containing a comma; `--config-set 'always.repos=["docs","tools"]'` is unambiguous but noisy. Pick one and test it.
- Should `-C` be `--chdir` as an alias? `-C` is conventional but cryptic; the help text can explain it.
- How should `--config-set` interact with `--config` when the latter points at a file that does not exist? Today `--config` is a path; `--config-set` should work without a file only if the defaults are valid.
- Should there be `--config-get` for debugging precedence? `wtg config show` could print the effective values with their source.
- Is `-C` useful for `wtg path` and `wtg switch` from an editor or agent? Yes, and that is a primary use case.

## Alternatives considered

- **A temporary config file per invocation.** Works today, but every caller has to create, quote, and clean up a file, and tests race on shared paths.
- **Environment variables for every key.** wtg already has some `WTG_*` variables, but exporting many variables is clumsy and leaks into hooks.
- **Only command flags.** Would require a flag for every config setting and still not compose with `new`/`add`.
- **A `--set` per command.** Inconsistent and hard to document.

## Consequences

- Tests and agents can invoke wtg from anywhere with an isolated configuration.
- The config loader needs a typed override path that validates keys and values, and the precedence order needs tests.
- `-C` must be applied before any state or discovery read; a late application would silently resolve the wrong workspace.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Both flags affect only the current process. They write nothing to a repository or remote, and they do not change the user's persisted configuration.

## Follow-ups

- Add `-C` and `--config-set` to the root command and to `--help`.
- Decide the array syntax and add a table test for key parsing.
- Convert the test helpers to use `-C`/`--config-set` where they currently chdir or write temp configs.
