---
title: Configuration
description: Global and per-repo configuration options.
---

Configuration is optional. Without any config files, `no-mistakes` defaults to
`agent: auto`, which picks the first supported native agent or ACP alias available on your system,
with sensible defaults for everything else.

The goal is not to make you configure a mini CI system. The default path should
work. Config exists for the parts that genuinely vary by machine or repo:

- which agent or ordered fallback list you prefer
- which test or lint commands are the canonical ones for this repo
- which extra review rules apply to which paths
- where test evidence artifacts should be stored
- how aggressive the auto-fix loop should be
- which subject template pipeline-generated fix commits should use
- how soon AXI should call an active step quiet
- whether the review loop reuses supported native agent sessions
- whether no-mistakes should infer intent from recent local agent transcripts

Config is split across two files:

| File                         | Scope                                              | Full field reference                                          |
| ---------------------------- | -------------------------------------------------- | ------------------------------------------------------------- |
| `~/.no-mistakes/config.yaml` | Global defaults and machine-local repository overrides | [Global Config Reference](/no-mistakes/reference/global-config/) |
| `<repo>/.no-mistakes.yaml`   | Per-repo overrides                                 | [Repo Config Reference](/no-mistakes/reference/repo-config/)     |

Set `NM_HOME` to relocate the global config directory (the global file becomes `$NM_HOME/config.yaml`).
Bitbucket Cloud credentials come from environment variables rather than config files.
For Azure DevOps, authenticate the `az` CLI with either `az devops login` or `AZURE_DEVOPS_EXT_PAT` for non-interactive daemon auth; see [Environment Variables](/no-mistakes/reference/environment/).

## How to think about config

- **Global config** is for your machine-level defaults.
- **Repo config** is for codebase-specific behavior that should travel with the repo.

For machine-local checks, command scheduling priority, review, documentation, and live-validation guidance, review-loop agents, or commit and PR-title conventions scoped to one remote, use global [`repository_overrides`](/no-mistakes/reference/global-config/#repository_overrides) instead of adding that configuration to the repository.
The global reference owns remote matching, syntax, and precedence.
Local command settings supplement the committed commands and never replace them; [Machine-local commands](/no-mistakes/reference/global-config/#machine-local-commands) owns their fields and how applied overrides are declared and recorded.
Toolchain paths and parallelism settings come from your own environment, which the daemon captures at startup and passes unchanged to configured commands, rather than from per-command settings; [Environment the daemon sees](/no-mistakes/reference/environment/#environment-the-daemon-sees) owns where to set them.

In practice, most teams should keep personal preferences global and repo policy
local.

## What to configure first

If you are not sure where to start, configure these in this order:

1. Set `commands.lint` (and a **targeted** `commands.test` only when you want a deterministic local baseline - not a full CI suite) so the gate runs the exact local checks your repo expects.
2. Override `agent` per repo only when one codebase clearly works better with a different tool or fallback order.
3. Tune `auto_fix` after you have seen how much automation you actually want.

Everything else can usually wait.

The reference pages own each field's syntax, defaults, and exact semantics.
The rest of this page covers only the cross-cutting rules that involve both files at once.

## Precedence

- Repo config overrides global config field by field: repo `agent` replaces the global `agent` (including a full ordered fallback list), while `auto_fix`, `ci`, `commit`, `intent`, and the repository-scoped `test.evidence` fields overlay individual fields and fall through to the global default for anything unset (`intent.disabled_readers` adds to the globally disabled readers instead of replacing them). The operator's [`auto_fix_ceiling`](/no-mistakes/reference/global-config/#auto_fix_ceiling) can cap the resulting auto-fix budgets. For commit and PR-title format precedence, see global [`repository_overrides`](/no-mistakes/reference/global-config/#repository_overrides). Local evidence location and retention are machine-wide and remain global-only; the [Global Config Reference](/no-mistakes/reference/global-config/#testevidence) owns the exact boundary.
- Repo `providers` fields override the matching global fields. The [Global Config Reference](/no-mistakes/reference/global-config/#providersgithubdraft_pull_requests) and [Repo Config Reference](/no-mistakes/reference/repo-config/#providersgithubdraft_pull_requests) own the supported providers, defaults, and behavior.
- `provider_plugins`, `forge_profiles`, `agent_path_override`, `agent_config`, `agent_args_override`, `review_agents`, `acpx_path`, `acp_registry_overrides`, `ci_timeout`, `daemon_connect_timeout`, `daemon.service_manager`, `branch_sync_remote_timeout`, `gate_reconcile_interval`, `gate_reconcile_timeout`, `step_quiet_warning`, `agent_crash_retries`, `rerun_resume`, `agent_timeout`, `review_agent_timeout`, `test_agent_timeout`, `log_level`, and `session_reuse` are global-only fields. A matching global [`repository_overrides`](/no-mistakes/reference/global-config/#machine-local-review-agents) entry can replace individual `review_agents` roles for one repository; `.no-mistakes.yaml` never can.
- The [Repo Config Reference](/no-mistakes/reference/repo-config/) security note owns the repository-only fields and their trust rules.
  Repository `commands` and `agent` are read from the trusted default branch unless trusted `allow_repo_commands: true` permits their pushed-branch values; that opt-in does not apply to every gate-control field.
  Matching machine-local `repository_overrides.commands` supplements those commands without replacing them, and cannot be supplied by the pushed branch.
- no-mistakes reloads global config while setting up each run, so edits made before starting a run apply to it. See [per-run Pi profiles](/no-mistakes/reference/global-config/#per-run-pi-profiles) and [reviewer profiles](/no-mistakes/reference/global-config/#per-run-reviewer-profiles) for immutable selection exceptions. For repeatable profiles (for example fast versus deep Codex settings), use separately initialized `NM_HOME` roots; `NM_HOME` moves all no-mistakes state, not just config.

## House rules for part of the tree

Most review guidance belongs in the repository's own agent instructions, which every gate agent already reads. Use `review.path_instructions` for rules that apply to only part of the tree. The [Repo Config Reference](/no-mistakes/reference/repo-config/#reviewpath_instructions) explains how matching paths and ignore patterns determine which guidance reaches the reviewer.

These blocks steer a gate agent, so they are read from your default branch rather than from the branch being reviewed, and `allow_repo_commands` does not change that. Commit them to the default branch before expecting a run to honor them. For a repository you cannot commit to, put the same rules in your own [global config](/no-mistakes/reference/global-config/#reviewpath_instructions) instead. The [Repo Config Reference](/no-mistakes/reference/repo-config/#reviewpath_instructions) owns the syntax, the glob rules, the size limits, and the exact trust semantics.

## Explicit commands versus agent detection

Explicit `commands.test` and `commands.lint` give you deterministic local baseline behavior.
Test always follows its optional command and any machine-local additional checks with agent-driven end-user scenarios; empty `commands.lint` folds lint into the document step's combined housekeeping pass, even with additional local lint checks.
When a clean run worktree needs ignored dependencies, configure `commands.prepare` once instead of repeating installation. Its [repository reference](/no-mistakes/reference/repo-config/#commandsprepare) owns sharing across configured commands and the trusted agent-only Test opt-in.
An empty `commands.format` runs no separate formatter, so configure it explicitly when the push step must format agent changes.
Test evidence is collected locally; GitHub.com/GHEC PRs also upload supported screenshots and recordings unless that is turned off. The [Test step reference](/no-mistakes/reference/pipeline-steps/#test) owns the live-validation behavior, and the [Global Config Reference](/no-mistakes/reference/global-config/#testevidence) owns evidence location, cleanup, GitHub attachments, orphan-branch publication, and fail-closed behavior.
The [Repo Config Reference](/no-mistakes/reference/repo-config/) owns the exact per-command semantics (including that `commands.test` is targeted, not CI-parity), command process lifetime, and the `ignore_patterns` match rules.

Before a new validation gate starts, its effective agent configuration must resolve to a runnable native agent or ACP runner; otherwise the gate fails before its first pipeline step, even when explicit commands are configured.
Run `no-mistakes doctor` to check the global runner, and see [Choosing an Agent](/no-mistakes/guides/agents/) for how agent selection and fallback lists behave.
