# ADR 0042: LLM-generated commit messages and workspace summaries

- Status: Rejected (not needed; can be done in the agent)
- Date: 2026-12-13
- Author: Steffen Uhlig

## Context

`wtg land --strategy pr` builds a PR title and body from the branch's commits ([ADR 0019](0019-workspace-land.md)), and multi-repo landing repeats that work per repo. wtg has no commit command: users commit with git, and agents run `git commit` or `wtg exec -- git commit`. [Worktrunk](https://worktrunk.dev) generates commit messages by piping a templated prompt to any external command, integrates that with `wt merge` and `wt step commit`, and also generates branch summaries for `wt list`. The external-command design means no model SDK, no bundled provider, and no API key in wtg.

## Problem

Reduce the repetitive writing of commit messages and PR descriptions across several repos, while keeping wtg usable without any LLM and without sending repository data anywhere by default.

## Intent

```sh
wtg commit                     # commit staged changes in every repo with generated messages
wtg commit --repo api          # one repo
wtg land --strategy pr --generate-message
wtg summarize                  # one-paragraph summary of the workspace's changes
```

```toml
# ~/.config/wtg/config.toml
[llm]
command = "claude -p --model haiku"   # reads a prompt on stdin, writes text on stdout
timeout = "60s"
```

## Decisions

### D1. An external command, never a bundled provider (proposed)

wtg builds a prompt, writes it to the command's stdin, and reads the message from stdout. The command is configured by the user; wtg ships no SDK, no default provider, and no credentials. This mirrors worktrunk and keeps the dependency and privacy story simple: if `[llm].command` is unset, every LLM feature is off and the existing non-LLM behavior is unchanged.

### D2. `wtg commit` is local and conservative (proposed)

`wtg commit [workspace] [--repo <repo>] [--all|--staged] [--edit]` commits **staged** changes by default. `--all` stages tracked modifications first; untracked files are never added implicitly. For each repo, wtg generates one message, shows it, and commits; `--edit` opens `$EDITOR` on the message, and `--yes` accepts without prompting. It never pushes and never lands. If generation fails, the commit is not made; the user can fall back to `git commit`.

### D3. `land` can generate PR text, and only on request (proposed)

`land --generate-message` asks the LLM for the PR title and body when the repo has no existing PR. The default remains the commit-derived title and body, so a run without `[llm].command` behaves exactly as today. For a workspace, `--shared-subject` uses one subject across repos and lets each body describe that repo's changes; this fits sibling PRs and is opt-in because it can obscure per-repo differences.

### D4. The prompt is bounded and contains no secrets (proposed)

The prompt includes the workspace name, repo name, branch, base, commit subjects and bodies, and the diff (or a stat plus a bounded diff). It excludes environment variables, files matched by `always.secrets`, and anything outside the repo's changes. A size cap truncates the diff with a marker. `--show-prompt` prints exactly what would be sent, which is the privacy check and the debugging tool. The ADR documents that the configured command sends the prompt to whatever service it chooses.

### D5. Generated text is always reviewable (proposed)

`wtg commit` shows the generated message before committing. `land` shows the generated title and body in its plan under `--dry-run` and before creating PRs; `--yes` accepts non-interactively. Generated text is never pushed, committed, or used in a PR without passing through this visible step, except when `--yes` explicitly waives it.

### D6. No LLM, no problem (proposed)

When `[llm].command` is unset, `wtg commit` falls back to a message derived from the staged file names (as worktrunk does), `land` keeps its existing commit-derived text, and `wtg summarize` reports that no command is configured. `--no-llm` forces the fallback even when a command is set.

### D7. Summaries are a read-only convenience (proposed)

`wtg summarize` produces a short description of a workspace's changes for `wtg status`, `wtg statusline`, or the picker ([ADR 0030](0030-interactive-workspace-picker.md), [ADR 0038](0038-statusline.md)). It is cached per workspace and commit range, and it is never required for any command to work. It reads the same bounded diff as D4.

## Open questions

- Is `wtg commit` in scope at all? Committing is not a wtg operation today, and `wtg exec -- git commit` already works. The argument for it is consistent multi-repo messages and a single review step; the argument against is scope.
- Should the prompt be a built-in template with user overrides, or entirely user-supplied? A built-in default is friendlier; an override file is more flexible and adds a format to maintain.
- How should generated messages handle conventional-commit conventions? Detect from recent commits and mention the convention in the prompt, or leave it to the user's command.
- What cache key and TTL should summaries use? Commit range plus a prompt version is the safe key.
- Should summaries be allowed to run automatically during `status`, or only on explicit request? Automatic runs add latency and cost.
- How does this interact with [ADR 0022](0022-no-tool-dependency.md)? Generated text is plain prose in an ordinary commit or PR, so the footprint rule holds; the prompt itself must never be written into a shared artefact.

## Alternatives considered

- **Bundle a model or SDK.** Adds credentials, dependencies, and a provider policy to a tool that does not need one.
- **Only generate PR bodies, not commits.** Narrower, but the commit message is the input to the PR body and the most repetitive part.
- **Generate one workspace-wide message for all repos.** Convenient for sibling PRs but hides which repo changed what; offer `--shared-subject` instead of making it the default.
- **Run the LLM inside `land` without a flag.** Surprising, slow, and potentially costly; generation must be requested.

## Consequences

- Multi-repo commits and PRs can be described consistently with one review step.
- wtg gains a configuration surface and a privacy-sensitive feature that must default to off.
- Tests need a fake command, a `--show-prompt` golden test, and a “no command configured” path.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Generated messages become ordinary commit messages and PR text; a collaborator needs nothing to read them. The prompt is never written to a repository or a PR. The feature is entirely optional and off by default.

## Follow-ups

- Decide whether `wtg commit` is in scope or whether `land --generate-message` and `summarize` are enough.
- Define the prompt template, size cap, and `--show-prompt` output.
- Add a fake LLM command to the acceptance harness and a golden test for the fallback path.
