---
title: CLI Commands
description: Complete reference for all no-mistakes commands and flags.
---

## no-mistakes

Attach to the active pipeline run for the current branch when one exists. If none exists, bare `no-mistakes` can start the setup wizard to create a branch, commit changes, push through the gate, wait for the daemon to register the new run, and then attach. If the push succeeds but no run is registered, that wizard path now exits with an explicit error instead of silently falling through. By default this wizard path is interactive and only runs in a TTY session. In non-interactive contexts, bare `no-mistakes` falls back to showing the last 5 runs inline unless you pass `-y` or `--yes` to run the wizard and accept defaults automatically. When a TTY is available, `-y` keeps the wizard visible, shows a brief `waiting for run…` state after push, and auto-advances the default path; without a TTY it falls back to the headless path.

```sh
no-mistakes
no-mistakes --skip test,lint
```

| Flag          | Type                 | Default | Description                                          |
| ------------- | -------------------- | ------- | ---------------------------------------------------- |
| `-y`, `--yes` | `bool`               | `false` | Run setup wizard and accept defaults automatically   |
| `--skip`      | `string`, repeatable | (none)  | Comma-separated pipeline steps to skip for a new run |

Unlike `no-mistakes attach`, bare `no-mistakes` only auto-attaches to an active run on the current branch.
`--skip` only applies when bare `no-mistakes` starts a new pipeline run through the wizard; it does not skip a step on an already-active run.
The only valid `--skip` step names are `intent`, `rebase`, `review`, `test`, `document`, `lint`, `push`, `pr`, and `ci`. Repository gate names are refused.
Repeated `--skip` flags are combined, so `--skip push --skip pr` is the same as `--skip push,pr`.
Skipping `review` while `push` is still scheduled fails the run before any step runs, because Push only publishes a head that Review approved; to continue, let Review run or skip `push` as well. See [Push](/no-mistakes/reference/pipeline-steps/#push).

## no-mistakes init

Initialize or refresh the gate for the current repository.

`init` requires an `origin` remote to identify the default upstream repository. For per-run integration routing, see [`--base-remote`](#other-run-options). If `origin` is missing, add it with `git remote add origin <url>`, replacing `<url>` with the upstream repository's URL, then re-run `init`.

```sh
no-mistakes init
no-mistakes init --fork-url git@github.com:you/my-repo.git
no-mistakes init --worktree-root ~/work/my-repo-runs
no-mistakes init --skip-user-skill
```

| Flag                | Type     | Default | Description                                                                                      |
| ------------------- | -------- | ------- | ------------------------------------------------------------------------------------------------ |
| `--fork-url`        | `string` | (none)  | GitHub fork remote URL for branch pushes; see [integration routing](#other-run-options) for the PR destination |
| `--worktree-root`   | `string` | (none)  | Directory to create this repository's run worktrees in; prints the `worktree_roots` entry to add |
| `--skip-user-skill` | `bool`   | `false` | Do not install or refresh the `/no-mistakes` agent skill at user level                           |

Creates or refreshes a local bare repo, installs the managed pre-receive admission and post-receive notification hooks, best-effort isolates the gate repo's hook path from shared git config changes when Git supports `config --worktree`, adds or repairs the `no-mistakes` git remote, detects the default branch, records or updates the repo in SQLite, installs the `/no-mistakes` agent skill at user level into `~/.claude/skills/no-mistakes/SKILL.md` and `~/.agents/skills/no-mistakes/SKILL.md` (unless you pass `--skip-user-skill`), and ensures the daemon is running, installing the managed service when available and falling back to a detached daemon otherwise.
`init` writes no skill files into the repo; the user-level copies serve Claude Code (`~/.claude/skills`) and agents that use the vendor-neutral `~/.agents/skills` convention (Codex, OpenCode, Rovo Dev, and Pi) across all repos. Grok Build is a pipeline runner and does not consume this installed skill.
If the home `.claude` links to `.agents`, `.claude/skills` links to `.agents/skills`, or the reverse, `init` follows that layout and still makes the skill readable from both logical paths.
If the repo still contains a vendored skill copy written by an older no-mistakes version, `init` leaves it untouched and prints a notice that it is no longer needed and can be removed.
With `--skip-user-skill`, `init` does not run the skill installer at all: neither user-level `SKILL.md` is created, refreshed, or otherwise touched (including through the symlink layouts above), and a missing skills directory is not created.
Everything else about `init` is unchanged, and it reports `skipped: --skip-user-skill` on its skill line.
The flag applies to that run only and is not remembered, so a later `init` without it installs or refreshes the skill again.
The gate advertises Git push-option support, so you can skip steps for one push with `git push -o no-mistakes.skip=test,lint no-mistakes <branch>`.

For GitHub fork contributions, keep `origin` pointed at the parent repository and pass `--fork-url` with your fork remote URL.
The Push step, rebase branch-sync, and CI repair publication use the fork, including when [`ci.revalidate_repairs`](/no-mistakes/reference/repo-config/#cirevalidate_repairs) sends a repair back through Push, while GitHub PR and CI commands stay scoped to the parent repository and create PRs with `--head <fork-owner>:<branch>`.
Fork routing currently requires both `origin` and `--fork-url` to be GitHub remotes with owner/repo paths.

Without `--fork-url`, `init` best-effort detects the opposite (and common) fork layout `gh repo fork --clone` leaves behind - `origin` is your own fork and a separate `upstream` remote names the parent - and refuses with guidance instead of silently treating your fork as the parent, which would open PRs and bind attestations inside your fork rather than the project you're contributing to. Detection only fires with positive proof (a GitHub API answer confirming `origin` is a fork of exactly what `upstream` names) and fails open whenever it cannot get that proof - no `upstream` remote, either remote off GitHub, or `gh` unavailable/unauthenticated/offline - so it never blocks a repo that merely happens to have an unrelated `upstream` remote. Fix a refusal by pointing `origin` back at the parent and passing your fork as `--fork-url`, per [CONTRIBUTING.md](https://github.com/kunchenguid/no-mistakes/blob/main/CONTRIBUTING.md).

When a fork is configured and the parent's default branch, as last fetched into your clone, has no `.no-mistakes.yaml`, `init` prints an optional [`repository_overrides`](/no-mistakes/reference/global-config/#guest-pull-requests) entry that publishes shorter pull requests for maintainers who may not use no-mistakes.
Nothing changes unless you add the entry to `~/.no-mistakes/config.yaml`; `init` never rewrites that file for you.
The offer is not repeated once the matching entry sets any PR publication setting. To decline it for good, set `pr.update_text: regenerate`, which is the default behavior.

`--worktree-root` is for directory-scoped toolchain configuration (mise, direnv), which resolves by path ancestry and so never reaches a run worktree under `NM_HOME`.
The flag resolves the directory, then prints the [`worktree_roots`](/no-mistakes/reference/global-config/#worktree_roots) entry to add to `~/.no-mistakes/config.yaml`; the global config is hand-maintained, so `init` never rewrites it for you.
When the file already has a `worktree_roots:` block, `init` prints just the entry line to add under it - a second `worktree_roots:` key would make the config unparseable and stop the daemon.
Runs are created at `<dir>/<run id>` once the entry is in place; no-mistakes only ever touches the directories its own run records name, and everything else in that directory is left alone.
`init` rejects the directories the daemon would refuse to start on, so the entry it prints is always one you can paste: a directory inside `NM_HOME`, inside the repository being initialized or any other gated checkout, already used by another checkout (it names that checkout), or that exists as a non-directory.

Two refusals apply to every `init`, with or without the flag.
It refuses to register a checkout that contains a directory an existing [`worktree_roots`](/no-mistakes/reference/global-config/#worktree_roots) entry points at, naming that entry, because registering it is what would make the placement unusable and stop the daemon; place the checkout elsewhere or repoint the entry first.
It also refuses to register anything while `~/.no-mistakes/config.yaml` does not load, naming the fault, because the daemon refuses to start on that same config.

Before reinitializing a nonempty gate directory or changing hook-path isolation, no-mistakes verifies that the intended path resolves to the bare repository itself. A working repository, its `.git` directory, a linked worktree or its Git directory, or a stale directory that discovers an enclosing repository is refused before those Git configuration writes. Identity refusals name the intended and resolved paths, or report the resolved path as unavailable when discovery fails. A missing or empty gate directory can still be initialized.

Re-running `init` on an already-initialized repo with a valid bare gate succeeds and reports `Gate already initialized (refreshed)`.
It refreshes managed gate wiring, origin/default-branch metadata, hook-path isolation, and, unless you pass `--skip-user-skill`, the installed agent skill, overwriting any stale `SKILL.md` content from an older binary.
When a fork URL is already recorded, re-running `init` without `--fork-url` preserves it.
Passing `--fork-url` again replaces the stored fork URL after validation.
If you rename or move an initialized working directory and the old path no longer exists, re-running `init` from the new path reattaches the existing gate, preserves the repo ID and run history, and updates the stored working path. Until then, the daemon refuses pushes to that gate, because its recorded folder no longer exists.
If you copy an initialized working directory while the original still exists, the copy is treated as a separate repo and gets a fresh gate.
On a fresh init and on a refresh alike, `init` decides from the literal `no-mistakes` remote URL in `.git/config`, before any `url.<base>.insteadOf` rewrite: it repoints stale wiring into its own `repos` directory, leaves alone a URL that your git config already rewrites to this gate for both fetch and push, and refuses anything else, including a remote with several URLs, rather than rewriting it.
When the checkout's `.git` is shared with another no-mistakes home (another `NM_HOME`, for example a linked worktree used by another OS account), that remote names the other home's gate, so the refusal names both gates and prints the per-account rewrite `git config --global 'url.<this gate>.insteadOf' '<other gate>'`, with both paths shell-quoted so it can be pasted as is.
With that rewrite in your own global git config, `init` leaves the shared remote alone and your pushes through it reach your own gate; a rolled-back init or an `eject` from your home leaves it in place too.
In a linked worktree of a bare repository, `init` writes the `no-mistakes` remote to that worktree's own config, because the bare repository's `config` file is shared by all its worktrees. For that it sets `extensions.worktreeConfig` on the bare repository and moves `core.bare` to its `config.worktree`, which needs Git 2.20 or newer. A gate remote that an older version left in the shared file moves to the worktree it belongs to, or is removed when that worktree is gone. `init` also removes any `remote.no-mistakes.pushurl` from both files, because it would send pushes somewhere other than the worktree's own gate.
After upgrading from a version that used the shared file, run `init` once in every worktree of such a repository: the first `init` removes the shared remote, and a worktree that has none of its own yet cannot push until its own `init`. Do this before moving a worktree. One that moved earlier cannot be told from a new worktree, so it gets a fresh gate and its old run history stays with the old path.
`init` also records in the worktree's own Git directory which gate it owns. After `git worktree move`, re-running `init` in the new folder keeps the gate and run history; until then, pushes to that gate are refused, and so are `init` and `eject` in any other checkout that took the old path. A worktree created from inside another one inherits a copy of its remote, but `init` gives it a gate of its own. Before that `init`, a plain `git push no-mistakes` from it still reaches the gate of the worktree it was created from, so run `init` in each new worktree first.
`no-mistakes axi run` and the setup wizard refuse to push when the `no-mistakes` remote is missing or reaches any gate other than the one registered for the current checkout.
Fresh init rolls back gate setup when a required gate or daemon step fails; refresh does not eject a pre-existing gate if daemon startup fails.
Skill installation is best-effort: if the skill write fails, init reports it and leaves the working gate in place. Passing `--skip-user-skill` is not a failure: the installer never runs and the gate is set up as usual.

## no-mistakes skill install

Install or refresh the `/no-mistakes` agent skill independently of repository setup.

```sh
no-mistakes skill install
```

Writes the skill bundled with the current binary to `~/.claude/skills/no-mistakes/SKILL.md` and `~/.agents/skills/no-mistakes/SKILL.md`, using the same installer as `init` and following the same symlink layouts. Re-running the command overwrites stale skill content. Installation errors return a nonzero exit status.

This command works outside a Git repository and does not register a gate or start the daemon. To control when the user-level skill is installed, run `init --skip-user-skill` for repository setup and `skill install` separately when wanted.

## no-mistakes ci-workflow

Generate `.github/workflows/ci.yml` from the repository's `.no-mistakes.yaml` commands, so GitHub Actions registers real checks that the gate's CI step can monitor.

```sh
no-mistakes ci-workflow
no-mistakes ci-workflow --force
```

| Flag            | Type   | Default | Description                      |
| --------------- | ------ | ------- | -------------------------------- |
| `-f`, `--force` | `bool` | `false` | Overwrite existing workflow file |

Run it from anywhere inside a repository with a `.no-mistakes.yaml`; the config is read from and the workflow written at the git toplevel, and `commands.test` must be configured or the command errors.
The generated workflow runs the configured test command (and lint command when `commands.lint` is set; with an empty `commands.lint` it emits a test-only workflow, since lint runs as the combined document+lint agent pass) on push to the repository's default branch, resolved from the `origin` remote and falling back to `main`, and on all pull requests.
Commands are inserted verbatim into YAML block scalars, with multi-line commands indented to stay inside the scalar.
Both the lint+test and test-only templates include `actions/setup-go` with `go-version-file: go.mod` only when a `go.mod` file exists at the repository root when generating the workflow; a nested module alone does not enable it. Without a root `go.mod`, Go setup is omitted. Add any other language or toolchain setup your commands require to the generated file.
An existing `.github/workflows/ci.yml` is never overwritten without `--force`, overwrites are atomic, and the command refuses to write through a symlinked `.github`, `workflows`, or `ci.yml`.
Commit and push the generated file to enable the checks.

## no-mistakes axi

Agent eXperience Interface for non-interactive agents.
Most agent workflows use the installed `/no-mistakes` skill, which drives this command surface underneath.
It prints TOON to stdout, prints progress to stderr, and uses structured stdout errors with exit code `1` for operational failures and `2` for bad usage.
At the TOON output boundary, unsupported C0 control bytes are rendered as visible `\xNN` escapes while tabs, carriage returns, newlines, printable Unicode, and the underlying durable logs remain unchanged.
If TOON encoding still fails, AXI prints a structured error instead of returning successful empty stdout.
The calling agent drives AXI approval gates but does not replace the configured pipeline agent that performs validation.

```sh
no-mistakes axi
```

With no subcommand, shows the executable path, description, repo, current branch, daemon state, recent runs, and next-step help, including a pointer to `no-mistakes axi run --help` and the installed `/no-mistakes` skill for full driving guidance.
When the current branch has an active run, that run appears as `active_run` with any approval gate and help for `axi respond` when it is parked or `axi status` when it is still running.
If an active run object is parked at a decision gate, it includes `awaiting_agent: parked <duration>` immediately after `status`.
That field is observability only; the `gate:` object still tells the agent which response to send.
If a step is actively `running` or `fixing`, the run object can also include an `active_steps` table with step-scoped `active_for`, current-round `round_active_for`, `last_activity`, native `agent_pid` when one is currently running, and the current execution or fix round.
When only another branch has an active run, that run appears as `other_branch_active_run`; the help tells agents to leave it alone and start validation for the current branch.
AXI help and outputs always repeat the preserve-prior-gate-progress contract: after a gate round has already produced fix commits, additional fixes belong on the same branch.
When a relevant `branch_sync` object is present, they also include version-matched synchronization guidance to follow before a post-pipeline local commit or fresh run.
Agents must not abort-and-restart, reset, replace the branch, or improvise Git recovery in a way that drops prior gate-fix commits.
A fresh run re-validates the current branch state, so already-resolved findings do not re-surface.

## no-mistakes axi run

Start or reattach to validation for the current branch, blocking until the first approval gate, CI-ready decision point, or final outcome.
An active run on another branch does not block starting validation for the current branch.

```sh
no-mistakes axi run --intent "the user's goal"
no-mistakes axi run --intent "the user's goal" --skip test,lint
no-mistakes axi run --intent "the user's goal" --yes
no-mistakes axi run --intent "the user's goal" --base-branch epic/foo
no-mistakes axi run --intent "the user's goal" --no-publish-intent
no-mistakes axi run --intent "the user's goal" --closes 95 --closes owner/repo#12
no-mistakes axi run --intent "the user's goal" --pr-title "Add widget export" --pr-body-file ./pr.md
```

| Flag            | Type     | Default | Description                                                                                          |
| --------------- | -------- | ------- | ---------------------------------------------------------------------------------------------------- |
| `--intent`      | `string` | (none)  | What the user set out to accomplish; `-` reads stdin to EOF; exclusive with `--intent-file` |
| `--intent-file` | `string` | (none)  | Read intent from a file relative to the caller's working directory; exclusive with `--intent` |
| `--verification-plan` | `string` | (none) | Path to a nonempty UTF-8 verification plan, at most 64 KiB (65,536 bytes), captured as separate evidence for a new run only |
| `--caller-restrictions` | `string` | (none) | Capture a UTF-8 file of caller action restrictions as immutable instructions for every agent turn in a new run |
| `-y`, `--yes`   | `bool`   | `false` | Auto-resolve eligible gates until a decision point or outcome                                       |
| `--skip`        | `string`, repeatable | (none)  | Comma-separated pipeline steps to skip                                                               |
| `--base-branch` | `string` | (none)  | Integration branch for this run only; overrides [`pr.base_branch`](/no-mistakes/reference/repo-config/#prbase_branch) |
| `--base-remote` | `string` | `origin` | Named integration remote for this run, independent of a configured fork push target |
| `--no-publish-intent` | `bool` | `false` | Keep the generated `## Intent` section out of the PR body for this run; tighten-only, see below |
| `--closes` | `string`, repeatable | (none) | Issue the PR fully resolves (`95`, `owner/repo#95`, or a nested GitLab project path); see [Closing issues](#closing-issues) |
| `--pr-title` | `string` | (none) | PR title used when this run creates or updates the PR; see [Supplied PR title and description](#supplied-pr-title-and-description) |
| `--pr-body-file` | `string` | (none) | Read the PR description used when this run creates or updates the PR; `-` reads stdin to EOF |
| `--model` | `string` | (none) | Pi provider/model ID for an immutable [per-run profile](/no-mistakes/reference/global-config/#per-run-pi-profiles) |
| `--effort` | `string` | (none) | Pi reasoning effort for that profile; omitted fields inherit `agent_config.pi` |
| `--reviewer` | `string` | (none) | Independent immutable [reviewer harness](/no-mistakes/reference/global-config/#per-run-reviewer-profiles) |
| `--reviewer-model` | `string` | (none) | Reviewer model; requires `--reviewer`, defaults to its `agent_config` profile |
| `--reviewer-effort` | `string` | (none) | Reviewer effort; requires `--reviewer`, defaults to its `agent_config` profile |
| `--wait`        | `duration` | `8m`    | Maximum time for active-run lookup and run driving before the caller must reattach |
| `--launch-nonce` | `string` | (none) | Non-secret correlation identifier for a durable pre-drive receipt; requires `--validation-generation` |
| `--validation-generation` | `string` | (none) | Caller-selected validation generation bound to `--launch-nonce`; requires that flag |

Explicit intent is the user's goal or request, not a description of the diff.
no-mistakes uses the supplied text instead of transcript inference; see [Intent input](#intent-input) for transports and whitespace handling.
Err on the side of completeness: include the goal, important decisions and tradeoffs, constraints or approaches ruled in or out, and explicit requests that might otherwise look surprising in the diff.
When starting a new run, `axi run` refuses the default branch and uncommitted working trees with actionable errors instead of auto-branching or auto-committing.
`--skip` accepts the same step names as bare `no-mistakes --skip`, and repeated flags are combined the same way. Skipping `review` while `push` is still scheduled fails the run before any step runs, because Push only publishes a head that Review approved: the Review row changes from `skipped` to `failed` with no step log, and the `review skip prevents push` reason is the step and run error. Let Review run, or skip `push` as well (`--skip review,push`); see [Push](/no-mistakes/reference/pipeline-steps/#push).
Ordinary reattachment to an in-flight run does not require intent input and never replaces that run's intent, even if new text is supplied. [Strict launch receipts](#strict-launch-receipts) require the original intent bytes on every retry, using any of the input transports below.

### Intent input

A new run requires exactly one of `--intent TEXT`, `--intent-file PATH`, or `--intent -` (stdin until EOF). Explicit empty or whitespace-only input is rejected, including on reattachment, and never falls back to transcript inference. `--intent` and `--intent-file` conflict even when either flag's value is empty. Missing/unreadable files and stdin read errors are rejected before starting a run or taking branch custody. No flag means stdin is not read.

All three inputs must be valid UTF-8 and at most **49,122 bytes**, including whitespace. This ceiling comes from the existing single Git push-option transport: its 65,516-byte packet payload must hold the option prefix and base64-encoded intent. Oversized or malformed input is rejected before run resources open, never truncated or repaired. `--intent-file` requires a regular file (a symlink to one is allowed); directories, devices, and named pipes are rejected. Use `--intent -` for piped input: it reads until EOF, or rejects as soon as the size limit is exceeded, with no input timeout.

File and stdin content reaches the existing run request unchanged, including quotes, backticks, dollar signs, Unicode, and multiline/trailing newline content. All three transports then follow the same existing run semantics: ordinary explicit intent is stored with leading/trailing whitespace removed; strict launches and runs with a verification-plan attachment preserve those bytes. This is not a universal persisted-byte guarantee. File paths are literal (`--intent-file -` names a file called `-`); only `--intent -` selects stdin. To supply the literal intent `-`, use a file or stdin.

```sh
no-mistakes axi run --intent-file ./intent.md
no-mistakes axi run --intent - < ./intent.md
# INTENT already contains the prose; quoting the expansion preserves it.
printf '%s' "$INTENT" | no-mistakes axi run --intent -
```

The clean-worktree preflight still applies: keep an untracked intent file outside the worktree or ignore it.

For programmatic callers, prefer a file or write the text to the process's stdin; an argument-array API without a shell also safely supports `--intent TEXT`. Avoid interpolating free-form prose into shell command source: substitutions inside double quotes (such as backticks and `$()`) run in the **caller's shell**, before no-mistakes sees the argument. File/stdin input is not shell-evaluated by no-mistakes, but does not make unrelated unsafe shell commands safe. These transports do not change intent storage, prompt use, or publication policy; they are not a privacy control. Downstream transport limits still apply.

These options apply to `axi run`; the separate `no-mistakes rerun` command retains its existing inheritance and explicit-string override semantics.

### Verification plan attachment

```sh
no-mistakes axi run --intent "the user's goal, unchanged" --verification-plan /path/to/verification-plan.txt
```

The optional plan is author-supplied evidence, **not user intent or higher-priority instructions**. With this flag, the exact intent bytes are preserved separately, as described in [Intent input](#intent-input). Before pushing to the gate or taking branch custody, the daemon reads the source once and rejects missing, unreadable, nonregular, empty/whitespace-only, or non-UTF-8 files. Plans exceeding 64 KiB (65,536 bytes) are rejected, never truncated; accepted bytes are preserved unchanged. The read is bounded to 65,537 bytes to detect oversized input. Relative paths resolve from the caller's working directory. An older daemon that cannot capture this input is refused before the push.

The capture is bound to the repository, branch, and submitted commit. If HEAD advances during ordinary launch preparation and no longer matches the capture, launch is refused before changing the gate refs; retry the launch to capture the plan for the new commit.

The captured bytes live privately at `<NM_HOME>/run-inputs/<run-id>/verification-plan.txt`, outside the code worktree and the publishable Test-evidence directory. The run pins the snapshot location, SHA-256 digest, absolute source path and capture time. `axi status` reports these under `run.verification_plan` (`path`, `sha256`, `source_path`, `captured_at`, Unix seconds); a run without an attachment reports `verification_plan: none`. The IPC run representation uses JSON `null` for absence. The file is local input evidence, not automatically published on the PR.

Review and Test, including their fix turns, receive the same digest-checked snapshot as labeled evidence. Editing or deleting the original source cannot change it; a missing or altered snapshot fails closed when consumed. Reattach with `no-mistakes axi run` **without** `--verification-plan`; providing the flag for an existing run is refused, including strict-launch replay. A new run without the flag does not inherit a prior run's plan. Capture time records when no-mistakes read the file, not proof that its author wrote it before implementation.

Only attached runs receive plan-aware guidance. Review and Test assess the proposed scenarios and independent expected results against actual evidence; the attachment does not direct Review to execute verification. Test receives the execution guidance: when no existing check drives a scenario, perform repeatable product verification with a retained artifact, or name the missing capability and how to provide it and mark the scenario untested. Both steps must follow repository testing rules before changing permanent tests; an attached plan alone is not a reason to add tests. A missing-test finding must identify the observable failure, why existing checks and product evidence do not cover it, and the independent expected result. Runs without a plan retain their existing Review and Test guidance.

### Caller restrictions

```sh
no-mistakes axi run --intent "validate the change" --caller-restrictions /path/to/restrictions.txt
```

This opt-in input captures the caller's action restrictions before the gate push and before any agent starts. For example, the file can forbid downloads, installs or repeated test suites. Relative paths resolve from the caller's directory. The CLI reads the file once, preserves its exact bytes, and records the absolute source path, capture time, SHA-256 digest and authority source `caller --caller-restrictions`. Empty, nonregular, non-UTF-8, NUL-containing or oversized input is refused. Symlinks to regular files are accepted. Content is limited to 16 KiB, and the absolute source path to 4,096 bytes. The complete push option, including its prefix, JSON escaping and base64 expansion, is limited to 24 KiB, leaving room for other arguments within Windows' 32,767-character command-line limit. Long source paths or heavily escaped content can reach the option limit before the content limit. An older daemon is refused before the push.

The record is stored privately in the run's database row, bound to that run's repository, branch and submitted head, and cannot be replaced after creation. Every agent invocation receives the captured restrictions, including conflict resolution, Review fixes, Test, Document, Lint, PR drafting, CI repair, session continuations and fallback attempts. Each turn receives private metadata binding the record to the run ID, repository, branch, submitted head and current recorded run head, alongside the captured provenance. The current-head binding follows the run as it advances; the captured record stays unchanged. Editing the source file or branch instructions afterwards cannot replace the captured record. Recovery reads the stored record without reopening the source.

These are caller instructions, separate from verification-plan evidence. They can only tighten trusted configuration and existing gates. Agents are instructed to keep restrictions and their provenance out of published output, including PR text, commit messages and comments. Non-publishing turns are instructed to report only which action a caller restriction blocked at their normal step gate, without restriction text, provenance or authority details. PR drafting and inferred-intent summarization turns are instead instructed to return no publishable content and keep restrictions, metadata and conflict details out of public-facing fields. Delivery does not enforce adapter tools or commands and does not prove execution containment or obedience. Deterministic configured commands retain their existing behavior.

Reattach without `--caller-restrictions`, including [strict-launch replay](#strict-launch-receipts); supplying it for an existing run is refused. A supplied record must also match when claiming a launch receipt. Matching includes provenance, so recapturing unchanged content can still conflict when its source path or capture time changes. When launching with this flag, attachment to a concurrently started run for the same head is refused if its captured record is missing or differs. `no-mistakes rerun` inherits the selected run's record unless a new file is explicitly supplied with the same flag. `axi retry` preserves the failed run's record. A fresh `axi run` without the flag retains the existing behavior and does not inherit a previous run's record. Restrictions are not automatically published as PR content or included in status output.

### Other run options

`--base-remote custom` explicitly selects the configured remote whose branches
feed integration and whose project receives the PR or MR. Without the flag,
the integration remote remains `origin`. Branch tracking never selects another
remote implicitly. For example:

```sh
no-mistakes axi run --intent "Fix the customer release" --base-remote custom --base-branch release/customer
```

For a plain gate push, pass `-o no-mistakes.base-remote=custom`.

The selected remote must have exactly one configured URL and a resolvable
remote default branch. An explicit selection pins the remote name, URL and
default branch on the run.
Base lookup, fresh fetches, change scoping and forge routing use that destination,
including after daemon recovery. Fetches use private refs and leave `origin`'s
configuration and tracking refs unchanged. See the [repository configuration
trust boundary](/no-mistakes/reference/repo-config/) for trusted settings. A configured GitHub fork still
receives the head branch, while the PR targets the selected integration project.
Other providers retain their existing restrictions on fork routing.

Missing, invalid, unreachable or moved selections refuse rather than falling
back to `origin`. Reattaching cannot change the remote. Omit `--base-remote` to
keep the selection when reattaching to an active run. A later run on a branch
with a PR on another integration remote is refused unless that PR is recorded
as merged or closed. `rerun` and `retry` preserve the destination. Before
submission, `axi run` refuses a daemon that cannot honor the selector.

`--base-branch` is persisted on the run and honored after resume; the [Pipeline Steps scope rules](/no-mistakes/reference/pipeline-steps/) own its integration and change-scoping behavior.
Reattaching with a `--base-branch` that differs from the active run's stored target is refused rather than silently discarded; omit the flag to reattach, or abort the active run first.
`--no-publish-intent` is likewise persisted on the run, and reattaching with it against an active run started without it is refused rather than silently discarded; omit the flag to reattach, or abort the active run first.
Before starting a run that may omit the section (this flag set, an `intent.publish_intent: false` that applies to the repository in your global config, or a global config that cannot be read), `axi run` probes the running daemon for the capability and refuses to start anything when that daemon is too old to honor it (an older daemon would silently drop the field, never read the configured default, and publish); restart the daemon with the current binary. Only a run that cannot omit (flag unset, and no `publish_intent: false` that applies to it) may reuse an older daemon. `rerun` always probes, because it inherits omission from the selected prior run and only the daemon knows that selection.
Under the flag the PR-drafting turns receive no intent text at all and draft from the diff and commit messages only; every other step prompt keeps the full intent.
For profile reattachment rules, see [per-run Pi profiles](/no-mistakes/reference/global-config/#per-run-pi-profiles) and [per-run reviewer profiles](/no-mistakes/reference/global-config/#per-run-reviewer-profiles).

### Closing issues

`--closes` declares an issue the PR fully resolves, so merging the PR closes it through the forge's native closing keywords. Repeat it for each issue. A value is a same-repository issue number (`--closes 95`) or a project-qualified reference (`--closes owner/repo#95`, or `--closes group/subgroup/repo#95` for a GitLab project nested under subgroups); anything else, including `#95`, is rejected before a run starts. References are deduplicated case-insensitively and rendered in a deterministic order, one `Closes` line each, in the PR body's `## Issues` section (see the [PR step](/no-mistakes/reference/pipeline-steps/#pr)).

`--closes` is the only way to request closure. Without it, no-mistakes never adds or infers a closing reference from the intent, commit messages, branch name, or linked issues: a PR may be partial work, so use ordinary references in your own text for that. The opt-in [`pr.warn_missing_closes`](/no-mistakes/reference/global-config/#guest-pull-requests) setting warns when a run mentions an issue without this flag; it adds nothing itself. The [PR step](/no-mistakes/reference/pipeline-steps/#pr) documents generated-text closure protection, author-preserved text, and the limits for custom GitLab patterns, PR titles, and commit messages.

The references are persisted on the run and survive daemon restarts, fix rounds, rebases, and that run's PR-body refreshes; `no-mistakes rerun` inherits them, and its own `--closes` adds to them. They can also be passed on a plain gate push as repeated `-o no-mistakes.closes=<ref>` push options; a gate push without them starts a run with none, and its PR-body refresh drops the `## Issues` section. Reattaching with `--closes` adds references to the active run until its PR body has been composed; after that the request is refused with an explicit error rather than reported as applied. Before starting a run with `--closes`, `axi run` refuses a running daemon too old to honor it, and rejects `--closes` combined with `--skip pr` as a usage error; a run whose PR step is skipped any other way fails at that step instead (see the [PR step](/no-mistakes/reference/pipeline-steps/#pr)).

`--closes` is supported on providers that close issues from the pull request body: GitHub and GitLab. On another forge the PR step fails rather than publish a PR that silently closes nothing; a GitLab subgroup reference on a non-GitLab provider is refused the same way, since that forge would read it as a different repository's reference. The forge closes the issue only when the PR merges into the repository's default branch (and, on GitLab, unless automatic issue closing is disabled for the project); a PR merged into another branch does not close it.

### Supplied PR title and description

`--pr-title TEXT` and `--pr-body-file PATH` supply the PR's title and description, for teams with a description convention. On creation, the PR step adds the usual appendix (Intent, the evidence in the configured [`pr.appendix`](/no-mistakes/reference/repo-config/#prappendix) mode, the `## Issues` section) and the attestation after the description. Either flag works alone: a run with only `--pr-title` drafts the description as usual, and a run with only `--pr-body-file` drafts the title. On an existing PR, a freshly passed flag overrides its named field once per run; a supplied description replaces the author narrative and refreshes the owned appendix. A description-only update keeps the live title unless `pr.title_format` is set, which redrafts it; a title-only update leaves the body to its ordinary update behavior (`pr.update_text`, or the preserved narrative of an owned body). Once the run has published the supplied text, later PR-step passes in the same run (a CI repair restart, or recovery after a daemon restart) keep edits made on the PR in the meantime instead of reapplying it; the one exception is a supplied title on a PR whose body `pr.update_text: regenerate` rewrites, which keeps the supplied title rather than a newly drafted one. Without either flag, existing-PR updates follow the configured `pr.update_text` behavior. A supplied title still goes through a configured [`pr.title_check`](/no-mistakes/reference/repo-config/#prtitle_check), after `pr.title_format` is applied; it is never rewritten, so a title the check rejects fails the PR step before anything is published. A supplied description needs a provider that supports [`pr.template`](/no-mistakes/reference/repo-config/#prtemplate); on a host without raw PR-content reads the PR step fails, as template mode does. See the [PR step](/no-mistakes/reference/pipeline-steps/#pr) for how each is published and what later runs keep.

There is no inline description flag, because Markdown with backticks and dollars is exactly the text a caller's shell expands; pass a file or `--pr-body-file -` to read stdin to EOF. `--pr-body-file -` and `--intent -` cannot both read stdin. The title is trimmed and must be one non-empty line of at most 4,096 bytes of valid UTF-8 with no control, bidi, or invisible format characters. The description must be non-blank, valid UTF-8, at most **49,122 bytes** (the same single push-option transport as [intent](#intent-input)), free of control characters other than tab, newline, and carriage return, free of bidi override and isolate characters, and must not contain no-mistakes appendix or attestation markers. Every refusal is a usage error before any push; the daemon re-checks the same rules. A description that is valid but does not fit the provider's body budget together with the appendix fails at the PR step instead of being truncated.

Both values are persisted on the run, survive daemon restarts, and are inherited by `no-mistakes rerun` and [`axi retry`](#no-mistakes-axi-retry); a plain gate push carries neither unless it passes the `-o no-mistakes.pr-title=<base64>` and `-o no-mistakes.pr-body=<base64>` push options. Inherited values remain available if a rerun creates a PR, but do not request an existing-PR rewrite; pass either flag again on the rerun to update that field. Reattaching with a title or description is refused unless the active run has the same text freshly supplied; omit the flags to reattach to an inherited-text run. Like `--closes`, `axi run` refuses a running daemon too old to honor them and rejects them combined with `--skip pr`. A create-only daemon also fails the capability check before a run with either flag, since the CLI cannot prove in advance that the run will create a new PR. A run whose PR step is skipped any other way logs that the supplied text went unused.
Ordinary reattachment accepts either the run's immutable submitted head or its current pipeline head, so pipeline-created fix commits do not detach an unchanged submitting worktree.
When neither identity matches, `axi run` keeps the fresh-run path but refuses a gate push while `branch_sync` says the pipeline still owns the branch.
That refusal returns the complete structured state and its `continue_active_run` or `recover_custody` next action instead of a raw Git non-fast-forward.
Reattaching to an in-flight run can proceed while the daemon is already running even if the global config file has become invalid, but starting a fresh run still requires valid global config.
Starting a fresh run also requires a runnable effective pipeline agent.
If the configured native agent or ACP runner is unavailable, the run fails before any pipeline step starts instead of reporting command-only validation as a passed gate.
With `--yes`, `axi run` treats both `action: auto-fix` and `action: ask-user` findings as standing consent for the pipeline to fix them by selecting every finding except a report-only one, then accepts the resulting fix review unless it holds a report-only finding.
A failure reported as report-only, meaning its check is in [`ci.report_only_checks`](/no-mistakes/reference/repo-config/#cireport_only_checks) and GitHub does not require it, is the exception: `--yes` never selects it. Beside a fix of the other findings, the report-only one stays open and is not recorded as declined. `--yes` never approves a gate that holds one: it stays parked for an explicit response, at a fix review and after the one fix too. A listed check that is required, or that has no answer, keeps the normal handling.
Gates with no findings or only `action: no-op` findings are approved as-is, and each step is fixed at most once so unresolved findings do not loop forever.
The [`protected_paths` refusal rules](/no-mistakes/reference/repo-config/#protected_paths) are an exception to this automatic handling.
So is an open [review question](/no-mistakes/concepts/review-conversation/), which is settled by an answer rather than by a verdict, and a review question history that cannot be read end to end: `--yes` stands aside at both instead of selecting findings.
So is a Test budget-cut gate that reports `test-agent-unvalidated-work`: approval is refused there, so `--yes` stops at it and leaves the choice between `--action fix` and `no-mistakes axi abort` to the operator (see [`test_agent_timeout`](/no-mistakes/reference/global-config/#test_agent_timeout)).
The [Copilot request gate](/no-mistakes/reference/repo-config/#cicopilot_review_requests) also requires an explicit response.
Without `--yes`, an agent driving `axi run` should stop when a gate contains `action: ask-user` findings and relay each finding's ID, file, and full description to the user before responding.
Review gates include a `note` field reminding agents that `auto_fix.review` defaults to `0`, so blocking and ask-user review findings park for a decision unless configuration explicitly opts back into review auto-fix.
Long-running `axi run` calls are working, not stalled; if one returns a `gate:`, read that output and answer it with `axi respond`.
`--wait` defaults to 8m so an agent harness with a 10-minute tool cap gets a structured error instead of an unbounded hang. It bounds the active-run lookup, event-subscription acknowledgement, and subsequent run driving. Elapsed wait is not a pipeline failure and does not mean the daemon is dead: run `no-mistakes axi status` and reattach with `axi run`. A live daemon that is slow to answer a pre-drive `get_active_run` or `get_run` state read is retried after a health probe rather than reported as an I/O failure or mistaken for an absent run.
The elapsed-wait reattach hint preserves any non-default `--wait` duration, including after an accepted `axi respond` or `axi answer`: `--wait 6h` produces `no-mistakes axi run --wait 6h0m0s`, keeping the next hold at six hours without resubmitting the response or answer.
Backgrounding a call is fine for an agent harness, but the run never advances past a gate on its own.
When CI readiness is established - every registered check is green, or the trusted default-branch config declares [`no_ci: true`](/no-mistakes/reference/repo-config/#no_ci) with no registered checks - and known mergeability is clear, `axi run` exits successfully with `outcome: checks-passed` instead of waiting for a human merge. A generic empty check list without that declaration is not ready.
Treat that outcome as the agent stopping point: ask the user to review and merge the PR from the `help` line, or run [`axi handoff`](#no-mistakes-axi-handoff) to end green monitoring without cancelling the run.
`axi handoff` records `handed_off` only for an actively monitored open PR with persisted readiness; the PR remains open and is not treated as merged.
By default the run stays active and keeps monitoring the same PR.
While that monitor is running, do not run `axi run`, `rerun`, or a manual rebase: the monitor auto-rebases onto the base, resolves actual conflicts, revalidates from Review because rebasing cannot prove continuity with the reviewed head, and re-pushes the branch through Push, while a PR that is merely behind but clean needs no command.
On GitHub, a clean PR whose base requires up-to-date branches (`mergeStateStatus: BEHIND`) still reports `checks-passed` and waits for a human to bring it up to date, unless the repository opts into [`ci.rebase_behind`](/no-mistakes/reference/repo-config/#cirebase_behind), in which case it is rebased the same way.
After that monitor ends, see [`no-mistakes rerun`](#no-mistakes-rerun) for the restart conditions; an explicit handoff is terminal and does not request a rerun.
Under [`ci.release_after_checks_pass`](/no-mistakes/reference/repo-config/#cirelease_after_checks_pass) the run finishes at that verdict instead: `run.status` is `checks_passed`, it releases its worktree and its lane, and nothing is left monitoring the PR, so a later update is a fresh `axi run` on the updated head - this run will not rebase or re-push it.
Successful outcomes (`checks-passed`, `passed`, `passed-with-override`, `passed-with-skips`, and `handed-off`) also carry `help` instructions telling the agent to summarize the run.
`passed-with-override` qualifies either `passed` or `checks-passed` when the run has an explicitly approved Test exception or a CI approval over still-failing checks.
It stays a success, including at the checks-passed stopping point, but does not claim a clean validation.
A Test exception is an approval past a failing configured `commands.test`, a `no-go` verdict, an `inconclusive` verdict, or a [`test_agent_timeout`](/no-mistakes/reference/global-config/#test_agent_timeout) budget cut; approving a `no-surface` park records its reason without adding the override qualification.
`run.test_override_reason` preserves the Test exception explanation in drive and status output, including at the `checks-passed` stopping point; CI overrides retain their separate reason.
Report those exceptions rather than describing Test as clean.
`passed-with-skips` is a completed run where PR publication or CI verification automatically skipped because its provider was unavailable, or CI had no PR URL.
It retains exit code 0: missing verification is not a failing code verdict.
`run.automatic_skips` names each affected step and cause, and `run.head_sha` gives the full recorded head in both drive output and `axi status`.
Report that missing evidence; this outcome does not establish CI readiness or a merge.
Explicit per-run skips retain their existing behavior.
If the run also has a Test or CI approval override, `passed-with-override` takes precedence and the automatic skip causes remain visible.
Legacy rows without a recorded skip cause keep their prior classification; their logs remain inspectable.
When the pipeline applied fixes, they include a `fixes` table and a `help` instruction to acknowledge the misses and list those fixes for the user's review.

### Strict launch receipts

Supply `--launch-nonce` and `--validation-generation` together to bind a launch to an exact request instead of reattaching by branch and head alone.
Both identifiers must be 1–128 ASCII characters from `A-Z`, `a-z`, `0-9`, `.`, `_`, `~`, and `-`; they are non-secret correlation values and must not contain credentials.
This mode requires the same exact intent bytes on retries, whether supplied as a string, file, or stdin.

```sh
no-mistakes axi run --intent "the user's goal" \
  --launch-nonce request-42 --validation-generation validation-3 \
  --base-branch epic/foo
```

After durable creation or claim, AXI writes a TOON `launch_receipt` object to stdout **before** driving the run.
The receipt remains available to a caller that captures stdout even if driving later stops at a gate or fails.
It contains `run_id`, `disposition` (`created` or `reused`), `launch_nonce`, `validation_generation`, `branch`, `head_sha`, `submitted_head_sha`, and `intent_digest`.
When the run has a reviewer pin, it also contains `reviewer_profile` with `agent`, `model`, and `effort`.
Both head fields contain the full, immutable submitted commit SHA; `intent_digest` is the lowercase SHA-256 digest of the exact persisted intent bytes, including whitespace.
Raw intent is not included in receipts, and generic run/status output does not expose the nonce binding or intent digest.

The nonce is scoped to the repository and branch.
The first successful receipt claim returns `created`; subsequent matching claims return `reused` for that same run, including after the gate or pipeline head advances.
A conflicting submitted head, validation generation, or intent is refused.
A different nonce creates a distinct run rather than reattaching to a same-head run; both post-receive creation and the up-to-date-push fallback follow this contract.
The up-to-date-push fallback preserves the latest same-head run's PR URL unless its recorded PR state is closed or merged, including when an explicit `--base-branch` retargets that PR.
An explicit `--base-branch` is persisted on creation and must match the stored per-run base on replay; omitting it on replay preserves the stored base.
A supplied `--pr-title` or `--pr-body-file` is bound the same way: a replay must supply the same text as the run, or none when the run has none.
A replay that adds `--no-publish-intent` against a run bound to publish the section is refused for the same reason; the stored omit decision folds in any applicable [`intent.publish_intent: false`](/no-mistakes/reference/global-config/#intent) from your global config at creation, so a replay without the flag still matches a run whose row omits publication.
For profile matching on replay and receipt claims, see [per-run Pi profiles](/no-mistakes/reference/global-config/#per-run-pi-profiles) and [per-run reviewer profiles](/no-mistakes/reference/global-config/#per-run-reviewer-profiles).
A conflicting claim does not consume the first `created` disposition.
Without the two proof flags, ordinary reattachment is unchanged, and historical runs without a nonce are not adopted into a proof binding.

## no-mistakes axi respond

Answer the current approval gate and continue until the next gate, CI-ready decision point, or final outcome.

```sh
no-mistakes axi respond --action approve
no-mistakes axi respond --action fix --findings F1,F2 --instructions "optional guidance"
no-mistakes axi respond --action fix --findings F1,F2 --ignore F3
no-mistakes axi respond --action fix --add-finding '{"description":"...","action":"auto-fix"}'
no-mistakes axi respond --action fix --findings F1 --instructions-file ./guidance.md
no-mistakes axi respond --action fix --add-finding-file ./finding.json
no-mistakes axi respond --action skip
no-mistakes axi respond --step review --action complete-coverage
no-mistakes axi respond --action abort --reason "why the gate is rejected"
no-mistakes axi respond --run <id> --action approve
```

| Flag             | Type     | Default       | Description                                                          |
| ---------------- | -------- | ------------- | -------------------------------------------------------------------- |
| `--action`       | `string` | (none)        | `approve`, `fix`, `skip`, `complete-coverage`, or `abort`; required. A reviewer's open question is answered with [`axi answer`](#no-mistakes-axi-answer), not here |
| `--run`          | `string` | current-branch active run | Answer the gate of this run ID from any directory, without resolving the current branch or worktree |
| `--step`         | `string` | awaiting step | Step to respond to                                                   |
| `--findings`     | `string` | (none)        | Comma-separated finding IDs to fix with `--action fix`               |
| `--ignore`       | `string` | (none)        | Comma-separated finding IDs to decline with `--action fix`; see the accounting rules below |
| `--instructions` | `string` | (none)        | Driver fix guidance applied to selected findings with `--action fix`; recorded as `driver_instructions`, never as the user's decision; `-` reads stdin until EOF, cancellation, or `--wait`; exclusive with `--instructions-file` |
| `--instructions-file` | `string` | (none) | Read driver fix guidance from a file; exclusive with `--instructions` |
| `--reason`       | `string` | (none)        | Operator's reason: optional exception explanation for a Test approval, required with `--action abort` |
| `--add-finding`  | `string` | (none)        | JSON finding object to add and fix; a `driver_instructions` key is refused, since driver guidance comes only from `--instructions`; `-` reads stdin until EOF, cancellation, or `--wait`; exclusive with `--add-finding-file` |
| `--add-finding-file` | `string` | (none) | Read JSON finding object from a file; exclusive with `--add-finding` |
| `-y`, `--yes`    | `bool`   | `false`       | Auto-resolve subsequent eligible gates until a decision point or outcome |
| `--wait`         | `duration` | `8m`        | Maximum time for pre-drive reads and post-response driving before the caller must reattach |

Prefer the file flags for text containing backticks, quotes, or newlines: they bypass shell expansion and preserve the input bytes through the response, including trailing newlines. File paths are relative to the caller's working directory and literal (a file named `-` is not stdin). Only the inline form with value `-` reads stdin; at most one input can read stdin per response, and the command stops waiting for it on EOF, cancellation, or `--wait` expiry. Each file/stdin input must be nonempty, not whitespace-only, and valid UTF-8; files must be regular and readable. The file/stdin readers reuse the bounded intent transport (49,122 bytes). The complete encoded request, including JSON escaping, guidance repeated for selected findings, and the newline delimiter, must fit the 1 MiB IPC frame limit; larger requests are refused before sending with their encoded size and limit. Inline text other than `-` retains its existing behavior. Both file flags require `--action fix`.

Declines are explicit. With `--action fix`, every finding the gate shows must appear in `--findings` or `--ignore`; a response that leaves one out is refused with the unaccounted IDs named and the gate stays parked, so a partial selection can never silently decline the findings it omitted. An ID in both lists, or an ID the gate does not show, is refused the same way. A finding a previous response for the same step already decided may be omitted to keep that decision, including when recovery parks the same round again. Naming a finding previously chosen to fix in `--ignore` is refused too, because reverting an applied fix is out of scope for a gate response. The validation fails closed on the state it reads: if the gate's findings or this step's earlier decisions cannot be read, the response is refused, the gate stays parked, and the refusal names what could not be read. See [Finding decision history](/no-mistakes/reference/pipeline-steps/#finding-decision-history) for how these decisions are stored and carried into later rounds.

Finding IDs are trimmed before validation. Missing or repeated gate finding IDs receive fresh IDs before the gate is shown, so each ID selects only one finding. An added finding with no ID, or an ID that collides with any gate finding, receives a fresh ID. Ignored findings and selections already recorded for a recovered round also reserve their IDs. See [Finding decision history](/no-mistakes/reference/pipeline-steps/#finding-decision-history) for how a fix response restores acknowledged work after recovery.

A user-authored addition that collides with existing finding content is retained instead of being silently dropped. A matching non-user `no-op` can be replaced by the user record; collisions with blocking or other user-authored records keep both records. Its normalized ID, action, and instructions stay attached to the record sent to the fixer.

Every successful fix response echoes what it recorded in a `recorded:` object: `fixed` (the findings selected, including `--add-finding` items under their normalized IDs), `ignored` (the findings explicitly declined), and `kept` (the gate findings omitted that a previous response for this step had already decided, and report-only findings an unattended response leaves open). A finding the restored decision dispatched is reported under `fixed`, not also under `kept`. Approve, skip, and abort emit no disposition echo. They are not decision-free: a nonempty gate they resolve is recorded as a decline round, which is what later rounds read as `user_chose_to_ignore`. `--yes` selects every current finding except a report-only one.

`--action complete-coverage` continues a Review gate under the [coverage continuation rules](/no-mistakes/reference/pipeline-steps/#coverage-continuation).
It refuses `--yes`, `--findings`, `--ignore`, `--instructions`, `--instructions-file`, `--add-finding`, `--add-finding-file`, and `--reason`.
The CLI supplies the observed head, step result, and latest round binding automatically.

For an explicitly authorized Test exception, use `no-mistakes axi respond --step test --action approve --reason "the operator's explanation"`.
The reason is optional: approval without one remains effective, and a qualifying exception is reported with no operator reason supplied.
The step retains its findings and exit code, and the reason is durable local evidence in `step_results.approval_reason`.
Revalidation, a new fix round, or skipping the step clears that current-step approval so a later result cannot inherit it.
This is separate from the configured-command waiver and trusted repository opt-in used by [PR enforcement](/no-mistakes/reference/pipeline-steps/#pipeline-step-attestation); neither that policy nor approval authority changes.
`--instructions` remains fix guidance, not an approval-reason input.
It is recorded as the driving agent's `driver_instructions`, apart from the TUI's per-finding user instructions: the step's own round history names it as driver guidance that scoped that fix round only, and the decision history carried to other steps and later runs never repeats it as the user's choice.

`--action abort` rejects the parked gate and is the same gate-level abort the executor already has, now reachable from the agent surface.
It requires `--reason`, so a rejection is never recorded without the operator's explanation.
The gate's round is recorded as declined, the step fails with `aborted by user: <reason>`, and the run ends `failed` with that text in its error, so the reason is durable in the run and step records and shown by `axi status`.
No fix round starts, and nothing is approved, skipped, pushed, or merged. Saved commits, findings, and evidence stay available, but the failed run removes its run worktree, so uncommitted edits in it (for example a refused protected-path edit) are lost: save anything you need before aborting.
The output leads with a `rejected:` object naming the `run`, `step`, and `reason`, followed by the terminal run object and its `branch_sync` object; follow that object's `next_action` to return branch custody through the supported recovery path.
It is refused, with nothing recorded, when the ID names no run, when the run is not parked at a gate, or when `--step` names a step other than the parked one.
This is a human decision, not a way around a finding.
It is not [`axi abort`](#no-mistakes-axi-abort), which cancels the active run wherever it is and records the run as `cancelled`.
A running daemon older than this CLI only ever accepted a reason for a Test approval, so it refuses the abort reason and nothing is recorded; the CLI reports that the daemon is too old, and tells you to run `no-mistakes daemon restart` first and read its refusal, which lists every active run in every repository that a restart would interrupt (`daemon status` only reports whether the daemon is running, and `no-mistakes runs` lists only the current repository). The parked gate's own run is one of those active runs, so once you accept interrupting them, restart with `no-mistakes daemon restart --force` and send the abort again.

Without `--run`, the response goes to the active run on the current branch, and `no active run to respond to` is the error when it has none. With `--run <id>`, the response goes to exactly that run, from any directory and without resolving a repository, branch, or worktree; every other flag behaves as it does in context. The call is refused with a nonzero exit when the ID names no run (`no run with id <id>`) or the run is not parked at a gate (`run <id> is not parked at a gate`), and it never answers a different run. [`axi status --run`](#no-mistakes-axi-status) stays inspection-only for bare commands and names `axi respond --run <id>` as the response command. An empty or whitespace-only `--run` value is refused with a nonzero exit and never selects the current branch's run. Every follow-up command a `--run` call prints carries `--run <id>`; a command with no `--run` form (`axi answer`, `axi run`, `axi sync`, `rerun`) is named as one that must run in the clone of that run.

After the explicit response, `--yes` uses the same [auto-resolution behavior and exceptions as `axi run --yes`](#no-mistakes-axi-run).
Each `axi respond` blocks until the next gate, CI-ready decision point, or final outcome, subject to the same default `--wait 8m` boundary as `axi run`. That boundary also covers its initial active-run and run-state reads plus event-subscription acknowledgement, so a caller can interrupt establishment as well as the later event wait.
If it returns another `gate:`, answer that gate; do not idle-wait for the run to move forward by itself.
When the daemon is already running, `axi respond` can continue an active run even if the global config file has become invalid, because it is not starting a fresh run.
The same successful-output reporting instructions apply to `axi respond` results.

## no-mistakes axi answer

Answer one question the run's reviewer asked while it was reviewing. See [The Review Conversation](/no-mistakes/concepts/review-conversation/) for the protocol and state machine.

Requires trusted [`review.conversation: true`](/no-mistakes/reference/repo-config/#reviewconversation), which is off by default: without it the reviewer was never told to ask, so this command refuses and names the setting. A question the reviewer already asked stays answerable if the setting is turned off mid-run - see [The Review Conversation](/no-mistakes/concepts/review-conversation/).

```sh
no-mistakes axi answer --question q1 --answer "Keep it behind a flag" --by captain
```

| Flag         | Type     | Default            | Description                                                              |
| ------------ | -------- | ------------------ | ------------------------------------------------------------------------ |
| `--question` | `string` | (none)             | Question ID, as carried by the review gate's `question-<id>` findings, or named by the gate's omission notice when more questions are open than the gate renders as rows; required |
| `--answer`   | `string` | (none)             | The answer, ideally one of the question's stated options; required       |
| `--by`       | `string` | (none)             | Who answered; recorded on the PR and in the branch's settled questions   |
| `--wait`     | `duration` | `8m`             | Maximum time the answer that closes the last open question blocks following the run, as for `axi respond`; any other answer returns at once |

The run is always the current branch's active run, and there is deliberately no `--run`: `axi`'s run resolution is branch-scoped, and this command mutates, so a second selection path could land an answer meant for one branch's reviewer on another's. Run it from a clone of the repository whose run it answers - the repository is resolved from the working directory, so a directory outside any initialized repository reports `repo not initialized` rather than answering.

This is not a gate response, and `axi respond` does not accept an answer. The answer is appended to the run's review conversation immediately, so a reviewer that is still working reads it at its next checkpoint and can redirect the rest of its pass. The output reports `open_questions` and `reviewer_resumed`: once no question is open, the daemon resumes that same reviewer session with the answers so it can finish its pass, rather than the caller approving or fixing to get past the gate.

The answer that closes the last open question sets the run moving again, so it then behaves exactly like `axi respond` after its response: it blocks until the next `gate:`, `checks-passed`, or final `outcome:`, bounded by `--wait`, and returns that document led by the answer's own fields. That holds whether the reviewer was already parked (`reviewer_resumed: true`) or still finishing its turn, in which case the gate resumes the reviewer itself as soon as it parks. A review gate that still carries questions right after the answer is given one [`gate_reconcile_timeout`](/no-mistakes/reference/global-config/) to leave, because a park registered just after the answer landed briefly still lists the question it closed until the daemon releases it; one still there after that asks something new and is returned. Two cases end that grace differently: a park restored by a daemon restart is not re-checked until one [`gate_reconcile_interval`](/no-mistakes/reference/global-config/) has passed, so the grace can expire before it is released and the park you just answered comes back; and a `--wait` at or below the grace elapses before the grace does, so even a genuine new question is reported as an elapsed wait rather than a `gate:`. If it returns another `gate:`, answer that gate. An answer that leaves questions open, or closes none, returns at once. An elapsed wait, and a park that came back already answered, both reattach with `axi run`, never by answering again.

Every answered question is recorded per branch, so a later cold reviewer receives it as settled and does not re-raise it, and the question and answer appear in the PR body's review conversation.

Answering requires an active run, because only its executor can resume the reviewer.

## no-mistakes axi status

Status and [`axi logs`](#no-mistakes-axi-logs) open the existing database read-only, without creating state directories or running schema migrations. They can read committed run and step state while another connection holds a SQLite WAL write transaction. Missing additive run columns use their pre-migration defaults. A missing, empty, or corrupt database returns a read error instead of a no-run result. Cached `branch_sync` annotations also use a read-only connection.

Without `--run` or `--branch`, show the current branch's run: its active run, else its most recent one.
Resolution is scoped to the current branch and never falls back to another branch's run, because one clone commonly has several worktrees on different branches.
On a successful status response, when the current branch has no run of its own - including a detached `HEAD`, which owns no branch and so reports `current_branch: unknown` - the output carries no run object at all.
It reports `current_branch`, `runs_on_current_branch: 0` where a branch is known, and the recent-runs listing, so an unrelated run can never be read as this worktree's.
If the implicit current-branch lookup itself fails, status returns that error instead of presenting the failure as a detached or no-run result.
Detached-`HEAD` help offers deliberate `--run <id>` inspection or checking out a branch; it does not offer `axi run`, which requires a branch.
With `--run <id>`, inspect exactly that run regardless of branch; when its branch differs from a known current branch, it is rendered under `other_branch_run:` instead of `run:`, alongside a top-level `current_branch`, so a parser keyed on `run:` never picks up a run proven to be on another branch.
An explicit `--run <id>` rendered under `run:` while the current branch is unknown (detached `HEAD` or a branch-lookup failure) encodes no branch relationship.

```sh
no-mistakes axi status
no-mistakes axi status --run <id>
no-mistakes axi status --branch feature/example
```

| Flag    | Type     | Default            | Description               |
| ------- | -------- | ------------------ | ------------------------- |
| `--run` | `string` | current-branch run | Inspect a specific run ID |
| `--branch` | `string` | (none) | Read a publication snapshot for this exact branch in the invoking registered repository; mutually exclusive with `--run` |

When the resolved run is parked at an `awaiting_approval` or `fix_review` gate, its top-level `run:` or `other_branch_run:` object includes `awaiting_agent: parked <duration>` immediately after `status`.
The field disappears after that run's gate is answered, on cancel, and on terminal outcomes; use it to distinguish a run waiting for the driving agent from one actively running, fixing, or watching CI.
A pinned run also includes `pi_profile` with `model` and `effort`; see [per-run Pi profiles](/no-mistakes/reference/global-config/#per-run-pi-profiles).
A run with an independent [reviewer pin](/no-mistakes/reference/global-config/#per-run-reviewer-profiles) includes `reviewer_profile` with `agent`, `model`, and `effort`.
Status offers branch-scoped `axi respond` commands only for the current branch's implicitly resolved run. An explicitly selected gate stays inspection-only even when its branch matches, because a newer active run on that branch could receive the bare response command instead; the gate remains visible, its log commands retain `--run <id>`, and it names `axi respond --run <id>` as the response command.
When a repository has no configured lint command and Document performs the combined Document/Lint housekeeping invocation, the run object includes `shared_work` evidence naming its `document+lint housekeeping` scope and the duration attributed to Document; Lint's own duration remains the cached-result handoff time.
When the resolved run has a `running` or `fixing` step, the run object includes `active_steps`.
Each row reports the whole step's elapsed time as `active_for`, the displayed execution or fix round's elapsed time as `round_active_for`, the latest meaningful log or native-agent lifecycle activity, the native agent PID if one is currently running, and the current round such as `round 1`, `auto-fix 1/3`, or `fix 2`.
`round_active_for` resets when a fix round starts; older active runs created before this timing was recorded show it as empty.
If no activity arrives for longer than `step_quiet_warning`, `last_activity` is prefixed with `quiet`; this is only a liveness signal and does not cancel the step.
For older active runs with no recorded activity timestamp, AXI falls back to the step log file modification time.
Finding descriptions are always rendered in full, so an `ask-user` finding can be relayed verbatim. Gate summaries are bounded in this default status view because a command gate's summary carries its command output; a truncated summary discloses its original length, and the gate help points to `no-mistakes axi logs --step <step> --full` for an implicitly resolved run or `no-mistakes axi logs --run <id> --step <step> --full` for an explicitly selected run.
Relevant current-branch states also include a cached `branch_sync` object with full SHAs, the run's status, the persisted pipeline push binding, target kind and ref, relation, safety result, PR lifecycle, and a structured next action.
Cached home and status rendering performs no network read and labels the remote observation `pipeline_push`; only explicit sync check or apply reports `live` freshness.

### Branch publication snapshot

`axi status --branch <name>` is a separate, read-only TOON surface (`schema: branch-publication.v1`) for a user or an automation that merges pull requests. It selects the **newest-created** run, not the active-run-preferred selection used by ordinary status. The exact branch need not be checked out or even exist as a local ref. Linked worktrees resolve to their registered repository. This mode reads existing storage without creating or migrating it, contacting the daemon or forge, fetching, updating refs, or advancing the pipeline. It emits no telemetry and successful snapshots offer no mutation commands. An unregistered-repository error may suggest `no-mistakes init`; the query itself never initializes it.

The complete branch inventory, selected run, pinned plan and step states come from **one database read transaction**. Gate pins are read with the inventory, and step records are read in one batch for the entire inventory. The snapshot proves recorded state at query time, not live forge state, and is not a lock against a new run or publication after the read. It does not decide whether to merge or whether a published descendant of the reviewed head is acceptable.

| Field | Meaning |
| --- | --- |
| `scope.repository_id`, `scope.branch` | Registered local repository identity and exact branch shared by every inventory row. The selected run repeats both. |
| `inventory_complete` | Always `true` on success; `runs` is uncapped and contains every stored run on that repository and branch. |
| `creation_order` | `created_at DESC, id DESC`: newest timestamp first, then lexicographically greatest full ID on a timestamp tie. This is a total order, not inferred chronology from the ID. |
| `newest_run_id` | Full ID of the first inventory row, also selected under `run`; `null` for an empty branch. |
| `run.created_at`, `runs[].created_at` | Exact stored creation timestamp in Unix seconds, with no display rounding. Together with each full `id`, this is the authoritative creation-order key. |
| `run.status`, `runs[].status` | Recorded run lifecycle state, including `pending`, `running`, and terminal states. |
| `run.current_step`, `runs[].current_step` | Active or parked step, otherwise the first recorded pending step for a nonterminal run; `null` for terminal runs or when no phase is recorded. Step states distinguish Review from CI monitoring. |
| `run.outcome` | Existing terminal outcome vocabulary (including `passed`, qualified passes, failure and cancellation); `null` while nonterminal. |
| `run.head_sha` | Full mutable run head, **not** publication or Review authority. |
| `run.reviewed_head_sha` | Full durable Review-approved head, distinct from `head_sha` and `last_pushed_sha`; `null` when approval is unavailable or revoked. |
| `run.last_pushed_sha`, `run.last_pushed_at`, `run.push_generation` | Exact last durable publication head, publication time in Unix seconds, and monotonically increasing publication generation; never inferred from Git refs or the mutable head. |
| `run.push_target_kind`, `run.push_target_fingerprint`, `run.push_ref` | Durable target kind (`upstream` or `fork`), credential-free target fingerprint, and full published `refs/heads/<branch>` ref. |
| `run.push_active` | Durable marker that a pipeline phase currently owns a possible branch-head update. A recorded last publication is not evidence that an active publication has settled. |
| `run.pr` | Recorded PR URL, or `null`; no live PR lookup is performed. |
| `run.steps` | Ordered plan through CI, including every pinned repository command gate. Rows have one-based `position`, exact `step`, `recorded`, and `status`. An absent required record is `recorded: false, status: null`, never silently counted as pending or completed. A step not in this plan was not configured for the run. An absent gate pin means the core plan for legacy runs. |
| `runs` | Complete same-branch inventory with full `id`, `created_at`, `status`, and `current_step`, in creation order. |
| `other_running_run_ids` | IDs of **all other** same-branch `pending` or `running` runs, including older ones; excludes the selected run. |

Publication fields are unconditional: each appears even when its recorded value is `null`. Legacy or incomplete provenance remains unavailable, never synthesized. If the stored schema predates Review approval or publication columns, their values remain `null` without migrating storage; an absent `push_active` marker reports `false`. Malformed scope, stored identities, SHAs, statuses, timestamps, gate pins or step records, and unreadable or incompatible storage exit nonzero with `error`, not an empty success. A genuinely empty branch succeeds with `newest_run_id: null`, `run: null`, empty `runs` and `other_running_run_ids`, and `inventory_complete: true`.

The target fingerprint uses the existing `branchsync.TargetFingerprint` algorithm: lowercase hexadecimal SHA-256 of the UTF-8 canonical target string. Canonicalization trims surrounding whitespace; for a parseable URL with a nonempty scheme it removes the fragment, and for HTTP(S) also removes user information and lowercases scheme and host; it then removes one trailing `/`. A non-URL target only has whitespace and one trailing `/` removed. SSH and HTTPS spellings are not interchangeable fingerprints. Compare using the exact configured push-target spelling with this normalization, not an unrelated transport URL. The query deliberately does not substitute today's registered target URL for a run's historical publication target.

For example, a merge automation can compare its live PR head with `run.last_pushed_sha`, inspect every required pre-CI step and the CI phase, and check the complete inventory for competing runs. It must handle `null` provenance explicitly; a mutable head, green forge checks, or an older passing run is not a substitute for the newest run's publication record.

## no-mistakes axi sync

Freshly check or apply the guarded synchronization offered by a `branch_sync.next_action`.

```sh
no-mistakes axi sync --check
no-mistakes axi sync
no-mistakes axi sync --recover
no-mistakes axi sync --recover --keep-local
no-mistakes axi sync --bind-archive-ref refs/heads/archive/<name>
no-mistakes axi sync --adopt-published
```

| Flag                 | Type     | Default | Description                                                                  |
| -------------------- | -------- | ------- | ---------------------------------------------------------------------------- |
| `--check`            | `bool`   | `false` | Verify the live target and exact plan without changing `HEAD`                |
| `--recover`          | `bool`   | `false` | Return custody of a branch stranded by a terminal run with unpublished pipeline commits (a no-op when cancellation already released the branch), or perform `recover_remote_rewritten` |
| `--keep-local`       | `bool`   | `false` | With `--recover`: keep the current local head; never touches the worktree   |
| `--bind-archive-ref` | `string` | (none)  | Bind one existing `refs/heads/archive/*` commit as exact evidence for a keep-local recovery; never creates or moves a Git ref |
| `--adopt-published`  | `bool`   | `false` | Adopt a clean diverged local head into its stale gate lane only when the configured push target has that exact head |

The default command is an explicit non-interactive apply request and never prompts.
All modes return the complete `branch_sync` object as TOON.
Exit code `0` means an eligible check, applied synchronization or recovery, already-synchronized, a live-verified custody-returned no-op, a user-owned no-op, or an expected merged-and-removed no-op; blocked operational states return `1`.
The ordinary worktree mutation is either a strict fast-forward of the invoking clean checked-out branch to the freshly verified pipeline-owned pushed SHA, or an equivalent-diverged advance.
When a clean local branch and the pipeline-pushed head are diverged but the local unique work is content-equivalent to work already represented in the live pipeline head, `sync` reports `safety: safe_equivalent_advance`, anchors the pre-sync head under `refs/no-mistakes/sync-anchor/<run>`, and moves to the pipeline head with reset semantics.
Genuine divergence still reports `safety: blocked_diverged` and changes nothing during ordinary synchronization. Its `next_action.command` is `git checkout --detach <pushed-sha>`, which needs no approval, moves no branch ref, and loses no work; the local branch stays where it was.
Under `--recover`, the possible worktree mutation is a strict fast-forward to the preserved pipeline head, or an adoption of a preserved head proven to carry every local change, both after relation-specific preservation checks. The bound-archive exception described below never changes the worktree at all.
A terminal run whose recorded head was never verified (for example a Review fix and a Test fix followed by a Document fetch failure) is verified by recovery itself only from fresh gate state: either the live gate branch is an equal-tree rewrite of the exact reviewed result, or the recorded head extends the live gate branch as the reviewed result plus the pipeline's own later commits while the clean local checkout already sits exactly at it. Recovery never moves a worktree onto an unverified head; a behind or dirty worktree, a rebased head, a missing review authority, or a moved gate branch stays `blocked_recover_unverified_head`.
Status reports that same refusal instead of offering `recover_custody`, so it never advertises a recovery that refuses.
When the only missing premise is that the clean branch sits behind the recorded head, the refusal carries `next_action.code: fast_forward_to_recorded_head` with the exact `git fetch no-mistakes <head> && git merge --ff-only <head>` command, which you run yourself before `no-mistakes axi sync --recover`.
When reaching the recorded head from a clean branch is not a fast-forward (a rebased branch, or local commits on top of the submitted head), the refusal names that recovery from this head is unsupported, names the local, recorded, reviewed, and gate heads, and carries no next action.
When the local gate branch is exactly at a newer same-branch pushed binding and Git proves that an older terminal run's unpublished preserved head is its ancestor, branch synchronization selects the newer binding; missing gate evidence, non-ancestor heads, or different or ambiguous target provenance remain blocked.
Synchronization verifies the run's push target and exact feature ref. The [Push step](/no-mistakes/reference/pipeline-steps/#push) owns target routing.
Dirty, in-progress, ahead, genuinely diverged, detached, wrong-branch, offline, changed-target, rewritten, deleted, legacy, or retired states fail closed without destructive recovery.
Run `axi sync` only when structured output offers `next_action.code: sync`; process any blocked state instead of substituting reset, stash, merge, rebase, force, or branch replacement.

### Rewritten push target recovery

When a fresh check finds the configured push target no longer equals the persisted push binding and the bound head is not its ancestor (the branch was force-rewritten outside the pipeline), it reports `state: remote_rewritten` and `safety: blocked_remote_rewritten` and never adopts the rewrite on its own. Unless the PR is merged or closed, the next action is `continue_active_run` while the owning run is active, or `next_action.code: recover_remote_rewritten` with the exact command `no-mistakes axi sync --recover` once that run is terminal. A merged or closed PR gets no recovery action for a rewritten remote.

That recovery re-reads the live target, anchors the superseded pipeline head under `refs/no-mistakes/recover-rewritten/<run>/<push_generation>` in the worktree or, when only the gate has it, the local gate, confirms the live head did not change again, and then compare-and-swaps the persisted push binding (`pushed_head`, the run head, and `push_generation`) to the verified live head. It reports `recovered: true` with `recovery.source: remote_rewritten`, never changes the worktree, a branch, the gate branch, or the remote, and does not return custody. `--keep-local`, a merged or closed PR with a rewritten remote (no action is offered there), a dirty or changed invoking worktree, an unanchorable superseded head, a live head that moved again, or a binding, run, or configured push target that changed during recovery refuse without rebinding. For any terminal run with a push binding (published or custody-returned), `--recover` reports `recovered: true` only when this rebind commits for the run that still owns the branch, or when a fresh live check proves the binding already equals the live head. The latter remains an idempotent no-op for a custody-returned run even if its PR is merged or closed. An offline, deleted, advanced, changed, or otherwise unverified target refuses with `recovered: false`. A successful rebind exits `0` without a top-level `error`; any relation to the new binding, such as divergence, is reported in `branch_sync.note` and `next_action`. Afterwards, follow the ordinary `next_action` reported against the new binding.

### Published-rebase gate recovery

A custody-returned branch can later be rebased and force-with-lease pushed to its configured target. Its local head then diverges from the preserved gate lane, so an ordinary gate push correctly rejects it as non-fast-forward. When that lane qualifies for adoption, status reports `state: custody_returned`, `relation: diverged`, and `next_action.code: adopt_published` instead of directing another rejected `axi run`.

`axi sync --adopt-published` is the explicit recovery. It requires a clean exact checked-out branch, a gate lane at either the run's recorded preserved head or its exact submitted head, and a live configured push target whose branch exactly equals local `HEAD`. It fetches that verified object into the local gate, keeps the preserved head under `refs/no-mistakes/recover/<run>` and a replaced submitted head under `refs/no-mistakes/recover-gate/<run>`, then compare-and-swaps only the current lane. It never pushes to the configured target or changes the worktree. A missing, changed, or different target head, a changed gate lane, or changed local assumptions refuses without replacing the lane.

The lane is at the submitted head when a run created commits but ended before its first push and you kept your local branch at that head with `--recover --keep-local`. If the lane is at any other head that the local head does not fast-forward, for example after you rebase commits you kept, adoption does not apply. Status reports `safety: gate_lane_run_reconciles` with `next_action.code: run_pipeline`, and `axi sync --check` exits `0`. The fresh run archives and replaces that lane when its work survives in the local head, and otherwise refuses without changing the lane. The note names the lane head and the Git command to inspect it with if the run refuses.

If the gate lane cannot be read, or an existing recovery ref conflicts with a head adoption must preserve, status reports `safety: blocked_gate_lane_not_adoptable` with `next_action.code: inspect_and_reconcile_manually` and a note naming the problem or the conflicting ref, and `axi sync --check` exits `1`. If the gate has no lane for the branch, or the lane is an ancestor of the local head, nothing is stale, so status offers `run_pipeline` and the fresh run creates or fast-forwards the lane. Status does not contact the push target, so adoption can still refuse until the local head is published there.

### Custody recovery

A run that goes terminal (cancelled, failed, handed off, or completed without a push stage) after moving the pipeline head leaves the branch `pipeline_owned`. Status offers `next_action.code: recover_custody` only when recovery can establish the same eligibility it will enforce: an equal or ahead local head proves the source locally and can create the local anchor when the gate is unavailable, but any existing gate recovery ref must still match the recorded head; importing a missing preserved head requires an exact run-specific gate anchor (or legacy commit evidence that can be anchored), a clean worktree, and either local ancestry or the content-preservation proof described below. The keep-local alternatives below have separate eligibility rules. An eligible state reports `safety: blocked_pipeline_owned_recoverable`, the run's terminal `pipeline.status`, and the exact `submitted_head`/`current_head`/`relation` ownership facts.
A run whose terminalization verifies that the managed worktree head never changed from the submitted head releases the branch instead: the terminal outcome, including cancellation, ends ownership; status reports `state: user_owned` with the same exact ownership facts and no `next_action`; the branch and head are immediately usable for any separately authorized delivery; and nothing blocks a direct push or PR.
A run that failed before recording any step or push and never recorded review authority holds no pipeline commit: when its recorded head is still the submitted head and the clean local branch is at or ahead of it, recovery anchors that head and returns custody even if the live gate branch has since moved elsewhere.

Without positive evidence that the submitted head stayed unchanged, custody is not guessed away. Conflicting evidence, import cases with a dirty worktree, and genuinely divergent history that does not qualify for a keep-local offer retain manual-reconciliation guidance instead of being labeled as a missing preserved head. When a verified recorded head is absent from both the invoking worktree and an accessible local gate, with compatible recovery refs, status reports `safety: blocked_recover_preserved_head_missing` with `next_action.code: recover_custody` and `no-mistakes axi sync --recover --keep-local`: that flag is the operator's explicit choice to keep the current local head and discard the missing preserved commits. An unavailable gate remains blocked because absence cannot be established there.
While a run is still active, it reports `state: pipeline_owned`, the exact submitted/current heads and their relation, and `next_action.code: continue_active_run` with `no-mistakes axi status`, even when its head has not moved yet.
`--recover` verifies the run is terminal, anchors the preserved head under `refs/no-mistakes/recover/<run>` in the invoking repository, and stamps custody returned so a fresh run can start.
For equal or ahead worktrees where the preserved head is already locally reachable, recovery writes that anchor locally without requiring gate access. If the gate is available, an existing symbolic, non-commit, or mismatched recovery ref is conflicting evidence and recovery refuses without overwriting it.
For behind or diverged worktrees, recovery verifies the preserved head at the run-specific recovery ref in the local gate and fetches it into the anchor before moving or refusing. Legacy recorded heads that remain available as unreferenced gate objects are anchored before recovery continues.
A clean behind worktree fast-forwards.
A diverged worktree is adopted only when the preserved head provably carries every local change, proven by an executable three-way merge whose result is exactly the preserved head's tree.
When the local head exists only in the worktree and the preserved head only in the gate, status proves the relationship without importing anything (the objects are read through a throwaway union of the two object stores) and offers plain `--recover` only when recovery will succeed. If instead the local head already carries every change the preserved head made (the same three-way merge with the roles swapped), recovery anchors the preserved head, leaves the branch and worktree where they are, and returns custody at the local head; the preserved commits stay reachable at `refs/no-mistakes/recover/<run>`. A genuinely divergent pair, unrelated histories, a dirty worktree, or a conflicting recovery ref still refuse plain `--recover` and keep both copies.
This covers a pipeline rebase onto a newer base without requiring the gate branch to advance to the preserved head.
Terminalization pins a verified unpublished pipeline head under a run-specific recovery ref, so recovery does not require the gate branch itself to have advanced. If the verified recorded head is absent from both the worktree and an accessible gate and the recovery refs are compatible, status still offers `recover_custody`, but the command is `--recover --keep-local` rather than taking that head. Plain `--recover` without `--keep-local` still refuses.
That adoption anchors the pre-recovery local head under `refs/no-mistakes/recover-local/<run>`, then moves the branch with Git operations that refuse on their own rather than after a preceding check: an atomic compare-and-swap on the branch ref, and a working-tree update that aborts instead of overwriting a modified or untracked file.
The proof is deliberately narrow and never uses patch identity, which discards hunk locations and whitespace and so cannot tell a genuine replay from a same-shaped edit elsewhere.
Anything it cannot decide - unlanded local commits, or a rebase whose fix rounds also rewrote your own lines - still refuses plain `--recover` with the anchor named, because only escalation can tell a deliberate pipeline fix apart from a dropped change. When the worktree is clean and that verified head is already pinned at `refs/no-mistakes/recover/<run>` in an accessible gate, status offers `no-mistakes axi sync --recover --keep-local`. The branch stays where it is. The pipeline commits stay at that ref and are not on the branch. An unverified terminal head is not offered that keep-local command.
A dirty worktree refuses with explicit choices.
When you explicitly keep a behind or diverged local head instead of taking the preserved head, `--keep-local` returns custody at the current head without touching the worktree and atomically points the gate branch at it. `--keep-local` is also the recovery when an accessible gate confirms that the verified recorded head is missing and the recovery refs are compatible: the operator is keeping the current local head and discarding those unpublished commits, so that missing object does not block the path. One `--keep-local` call releases the full stranded stack: genuinely missing heads are explicitly discarded, while still-available heads are anchored under their run-specific recovery refs first. Unverified or conflicting evidence on any run blocks the release before any custody stamp. If the gate branch moved independently, recovery first preserves that head under `refs/no-mistakes/recover-gate/<run>`; a conflicting pre-existing anchor makes recovery refuse, and a concurrent gate push wins the compare-and-swap and also makes recovery refuse.

If the verified terminal head still exists in the gate but has no recovery pin yet, status can offer `no-mistakes axi sync --recover --keep-local` with `recovery.source: available_head`. This narrower offer requires a clean branch at an exact submitted, reviewed, or successfully pushed head, compatible recovery refs, and a gate branch at either that local head or the preserved head. Inspection changes nothing. Explicit recovery creates the recovery pins before returning custody; it keeps the current local head and leaves the unpublished pipeline commits preserved off the branch. Missing objects, unverified heads, dirty worktrees, unrecorded local heads, and an independent third gate head do not qualify for this offer.

A narrower archive-backed path handles a divergent later validation head that must be preserved but must not become the working result. First create the archive ref through a trusted preservation workflow, then explicitly bind that already-existing ref with `--bind-archive-ref`. Binding writes only an append-only recovery-archive record; it never creates, moves, fetches, or deletes a Git ref. The record snapshots the repository ID, lookup and evidence run IDs, branch, exact required working head, exact preserved later head, archive ref, and creation time.

Status uses the same `recoverySourceAvailable` classification as recovery and accepts this path only when exactly one record matches the selected terminal run, the clean checked-out branch remains at an exact submitted, reviewed, or successfully pushed required head, the later recorded head genuinely diverges, the raw archive ref is a non-symbolic commit at that exact later head, and the gate's run-specific recovery ref independently still pins it. The gate branch itself must be at either the required head or the preserved head. It revalidates the repository, run, branch, both full SHAs, archive ref, gate branch, and every existing recovery anchor before each action. Missing, moved, replaced, symbolic, malformed, cross-repository, wrong-run, wrong-branch, stale, hash-mismatched, or multiple records fail closed with `next_action.code: inspect_and_reconcile_manually`; similarly named branches, reflogs, loose objects, remote-tracking refs, and tags are never scanned or inferred as proof.

A verified archive plan reports its evidence in `branch_sync.recovery`, keeps `next_action.code: recover_custody`, and sets the command to exactly `no-mistakes axi sync --recover --keep-local`. That action leaves the worktree and local branch at `recovery.required_head`, leaves the divergent archive at `recovery.preserved_head`, and never merges, replays, fast-forwards, resets to, or otherwise selects the archived history. Running plain `--recover` against this plan refuses without adding an anchor or moving a ref.

For the alternative validation path and its refusal conditions, see [`no-mistakes rerun`](#no-mistakes-rerun); it is not offered for the archive-backed keep-local plan.
A recovered never-pushed run reports `state: custody_returned`; a recovered pushed run reports its ordinary classification against the last push binding, typically `local_ahead`.
On a `user_owned` branch, `--recover` is an idempotent no-op success: nothing pipeline-created exists to recover, and no file, ref, or database row changes.

## no-mistakes axi logs

Show one pipeline step's recorded findings and log output, using the [read-only database access described for status](#no-mistakes-axi-status).

```sh
no-mistakes axi logs --step review
no-mistakes axi logs --step review --full
no-mistakes axi logs --step review --run <id>
no-mistakes axi logs --step gate.test.mutation-budget
```

| Flag     | Type     | Default            | Description                                                                          |
| -------- | -------- | ------------------ | ------------------------------------------------------------------------------------ |
| `--step` | `string` | (none)             | Step name; required                                                                  |
| `--run`  | `string` | current-branch run | Run ID to inspect                                                                    |
| `--full` | `bool`   | `false`            | Show the complete summary and the entire log instead of the bounded summary and tail |

When `--run` is omitted, the run is resolved the same way as [`axi status`](#no-mistakes-axi-status): this branch's run, never another branch's.
With `--run <id>`, logs are read from exactly that run regardless of branch.
An unknown explicit run ID exits nonzero with `error: run "<id>" not found` instead of reporting that the current branch has no run.
When the step recorded findings, the output leads with its `summary` and a `findings` table whose descriptions are always complete, including after the step's gate was resolved.
If the recorded findings cannot be parsed, a `findings_error` field reports the parse error in their place and the step log still renders.
Without `--full`, the summary is bounded like the gate's and long logs show the last 40 lines; when either is cut, a help hint names the `--full` command, retaining the run ID when `--run <id>` selected the log.
Step logs include native subprocess agent lifecycle lines such as `codex started pid=4242`, `codex exited pid=4242 status=success`, and transient retry messages when the selected agent supports lifecycle events.
They also include fix-loop markers such as `auto-fix round 1/3 starting after round 1` and `user-fix round starting after round 2`.
`--step` accepts the nine core step names and valid repository gate names such as `gate.test.mutation-budget`. Use the exact gate name shown by `axi status`.

## no-mistakes axi rounds

Read the stored findings and decisions for every execution round of one step, in ascending round order.
This is a read-only export for local tools that need round history without depending on the SQLite schema.
It does not start or contact the daemon, run migrations, change a gate, or emit telemetry.

```sh
no-mistakes axi rounds --step review
no-mistakes axi rounds --step review --run <id> --json
no-mistakes axi rounds --step gate.test.mutation-budget --json
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--step` | `string` | (none) | Required core step or repository gate name |
| `--run` | `string` | current-branch run | Inspect exactly this run, including from outside a checkout |
| `--json` | `bool` | `false` | Emit JSON instead of TOON |

Implicit run selection follows [`axi status`](#no-mistakes-axi-status): this branch's active run, then its most recent run, never another branch's.
A detached HEAD requires `--run`.
An unknown run, an unrecorded step, an unreadable database, or malformed stored findings or decisions exits 1 rather than reporting a clean history.
A missing or invalid `--step` exits 2.
Errors produced by the query use `error` in the selected encoding; JSON errors also carry `schema_version`.
An existing step without recorded rounds succeeds with `rounds: []`.
There is no fallback to the step's latest findings and no pagination or truncation.
An active run's export is a snapshot; a subsequent call may include more rounds or a newly recorded decision.

### JSON contract (version 1)

The top-level keys are `schema_version` (currently `1`), `run_id`, `step`, and `rounds` (an ordered array).
Each round has these fields:

- `round`: the step-local round number; identify a round by `(run_id, step, round)`, not by finding ID alone.
- `trigger`: the recorded execution trigger, such as `initial`, `auto_fix`, legacy `user_fix`, `coverage`, `answer`, or `retry`; consumers must allow new trigger values.
- `summary` and `findings`: the round's complete summary and array of finding objects, or `null` when absent.
  Finding fields are preserved, including optional fields and instructions; consumers must ignore unknown fields.
  TOON prints an integer outside ±(2^53−1) as a quoted decimal string to keep it exact; `--json` keeps it a number.
  An explicit empty findings array stays `[]` and does not mean that earlier findings were resolved.
- `selected_finding_ids`: IDs selected for fixing **after this round**, or `null` when no selection was recorded.
  `[]` is an explicit selection of nothing, distinct from no decision.
- `selection_source`: the recorded source (`user`, `auto_fix`, or `user_declined`), or `null`.
  An automatic selection does not mean the user declined the remaining findings.
  `user_declined` does not distinguish approve, skip, and abort; this export does not infer a verdict or whether a fix succeeded.
- `response_origin`: the recorded caller classification (`interactive`, `auto_yes`, or `unknown`).
- `user_findings`: the merged finding array dispatched after user edits or additions, or `null` when absent.
- `fix_summary`: the recorded fix result, or `null` when absent.
- `duration_ms` and `created_at`: recorded duration in milliseconds and creation time in Unix seconds.

Consumers should tolerate additive fields and new source/origin values; incompatible changes require a new `schema_version`.
The export excludes internal configuration snapshots and does not publish anything remotely, but finding descriptions and instructions can still contain private repository information.

## no-mistakes axi handoff

End the current branch's green CI monitor when handing its open PR to human reviewers:

```bash
no-mistakes axi handoff
```

The daemon accepts this only while the CI step is actively monitoring an open PR and has persisted `checks-passed` readiness (including trusted declared-no-CI readiness). Pending or failed checks, approval gates, and runs without an open PR are refused with guidance to continue with `axi run`. Successful handoff waits for the run to stop and records terminal `handed_off`, rendered as the `handed-off` drive outcome. It neither merges nor closes the PR, and it does not claim a merge occurred. The open/green check is a snapshot at the monitor evaluation. Like other branch-scoped mutations, it must be run from the repository's current branch.

Use `axi abort` to discard a run instead; its cancellation behavior is unchanged. Handoff is explicit and opt-in, not an automatic finish-on-green policy. If the run has already completed, no active monitor remains to hand off.

## no-mistakes axi abort

Cancel the active run for the current branch.
Active runs on other branches are left alone.

```sh
no-mistakes axi abort
```

If there is no active run, this succeeds as a no-op.

Pass `--run <id>` to cancel a specific run by its id instead of resolving the current branch:

```sh
no-mistakes axi abort --run <id>
```

`--run` does not need a repo, branch, or worktree, so it works from anywhere.
Use it to reap an orphaned CI monitor whose worktree was torn down before the PR merged - the run id is shown in `axi run` output and in the `axi` home view.
A `--run` id that is not currently active is resolved against the exact run's durable record rather than trusted blindly: a known already-terminal run returns an idempotent success carrying its terminal `run_status` with no fabricated new cancellation, a positively proven unknown id keeps the documented successful no-op with no fabricated state, and a run that is recorded as still nonterminal or cannot be read returns the nonzero terminal-unconfirmed contract.
When the daemon is not running, nothing can be cancelled and abort never starts one: the durable record alone decides the same three outcomes, and a recorded nonterminal run reports that cancellation could not be requested.
When the daemon is already running, `axi abort` can cancel an active run even if the global config file has become invalid, because it is not starting a fresh run.
Both abort surfaces report a completed cancellation only after the exact run positively confirms a terminal state within the bounded wait; success then includes the terminal `run_status`, and branch-scoped abort renders the refreshed `branch_sync` object and its exact next action, if any.
When terminal quiescence cannot be confirmed - the bounded wait expires, the wait is cancelled, or a status read fails - abort exits nonzero, states explicitly that cancellation was requested but terminal quiescence is unconfirmed, includes the last structured run state when one is available, and never claims `aborted: true` or presents user-owned or recoverable ownership guidance as authoritative; re-run the abort or watch `axi status --run <id>` until a terminal status is confirmed.
Pipeline-created commits remain preserved in the gate and a recoverable cancellation points directly to `no-mistakes axi sync --recover`; when the submitted head never moved, cancellation instead reports `state: user_owned` with no sync action.
While a run is active, do not use `axi abort` or `no-mistakes rerun` to go fix a finding yourself.
That cancels the pipeline's in-flight work and forces a full re-validation; use `axi respond --action fix` at the gate so the pipeline applies and re-checks the fix.

## no-mistakes axi retry

Continue a run that failed because an agent invocation itself failed, or a run that pushed and then failed in its PR or CI step, instead of starting the whole pipeline again.

```sh
no-mistakes axi retry --run <id>
```

An agent invocation failure is an error the agent call returned while its context was still live: a provider processing error, a usage or quota limit, a transport failure, or the agent process exiting.
The executor records that cause on the failed step when the step fails with that error.
A timeout, a cancellation, and every failure about the change itself - a review finding, a failing test or lint, a refused policy, a human decision at a gate - record no cause and are never retried before Push; use [`no-mistakes rerun`](#no-mistakes-rerun) or address them first.

The retry starts a new run at the failed run's preserved head, so every correction the pipeline already committed is kept:

- The steps before the failed step are carried from the failed run, with their outcome and, for a carried Review, the head that Review approved. Their findings and fixes appear in the new run's output and PR body as recorded in the failed run.
- The failed step restarts from the beginning, with round trigger `retry`. A failed agent turn is never replayed, so a Review that failed during a fix round reviews the resulting head again in full before Test runs. Fixer commits the failed run never re-reviewed are flagged to that review together with the failed run's rounds, exactly as for a rerun.
- Every later step runs normally. Per-run skips of steps that never ran are kept.

For a run that never pushed, the failed step must be Test or an earlier step, because Test's evidence and every later step's work are not kept after a run ends.

A run that already pushed continues only its delivery.
Its failed step must be PR or CI, and any failure there qualifies, such as a transient forge API error or a forge CLI call that timed out.
A PR or CI step that was skipped, for example because the forge CLI was not authenticated when the step started, leaves the run `completed` rather than `failed`, so it is not continued.
The new run carries every step through Push, so Review, Test, and the other validation steps never run again, and Push never runs: the continuation never pushes.
Instead, the remote branch is read fresh from the push target the run used, and it must still be exactly the run's `last_pushed_sha`. The new run records that verified head as its own push binding, and the PR and CI steps then run as usual.
A failed PR step runs again, which finds and updates the branch's existing PR rather than opening a second one; a failed CI step runs again against the inherited PR.
The new run reads the failed run's evidence directory, so the PR body keeps the carried Test artifacts.
The new run inherits the failed run's intent byte for byte with its provenance, PR base branch, intent omission, closing references, open PR URL, Pi profile, and [reviewer pin](/no-mistakes/reference/global-config/#per-run-reviewer-profiles); retry takes none of the flags that would change them.

`--run` names the failed run, as `axi status` shows it.
It does not select a run: the retried run is always the current branch's latest run, and a `--run` that names any other run is refused.
The retry refuses, changing nothing, unless every proof holds:

| Proof | Holds when |
| ----- | ---------- |
| `run identity` | `--run` names a run of the current repository and branch |
| `latest run` | no newer run exists on the branch |
| `no active run` | no run is active on the branch |
| `failed run` | the run's status is `failed`, not `cancelled` or `completed` |
| `durable checkpoint` | the run's record holds one row per step of its pinned pipeline: completed or skipped steps, exactly one failed step, then steps that never ran |
| `eligible failure` | for a run that never pushed, the failed step's recorded cause is an agent invocation failure; for a run that pushed, the failed step is PR or CI |
| `reusable evidence` | for a run that never pushed, the failed step is Test or an earlier step; for a run that pushed, a failed CI step ran no fix round, because the new run would restart its [`auto_fix.ci`](/no-mistakes/reference/repo-config/#auto_fix) budget |
| `preserved head` | a run that never pushed verified its final head when it failed, and the gate still keeps exactly that commit: its recovery ref when the pipeline moved the head, the submitted commit otherwise |
| `published head` | a run that pushed completed Push, its head is its `last_pushed_sha`, its recorded push target is the repository's current push target, and a fresh `git ls-remote` of that branch returns exactly `last_pushed_sha`. A remote that cannot be read, a deleted branch, and any other head refuse. The read is repeated when the new run launches, so a remote change between the two refuses the retry |
| `clean branch` | the working tree has no uncommitted changes |
| `matching head` | the local `HEAD` is exactly the run's head: its preserved head, or for a run that pushed, its pushed head; adopt a preserved head first with `no-mistakes axi sync --recover` |
| `compatible configuration` | the run has no verification plan, its Pi profile still resolves to the same model and effort, and the repository's gates, read from the freshly fetched trusted default branch, are the gates the run pinned. A carried Review also needs the same effective repository configuration as the trusted commit its rounds recorded, the same global configuration when its rounds recorded one, and the same agent and model that served each carried step (an `auto` agent is resolved first). The configuration is checked twice: once before the launch, and again against the configuration the new run actually loads, so a change between the two refuses the retry. The refusal names the changed setting |
| `review conversation` | a carried Review that recorded a question still has its question records on disk. They are copied into the new run, or read in place by a delivery continuation, so open and withdrawn questions reach the PR body; if they are gone, the retry is refused |

For the agent and model proof, configured reviewer fallbacks are eligible under
the base or later-round role that served the invocation, including coverage turns.
When an invocation recorded a configured model, that value must still match an
eligible candidate, including its provider prefix. Removing or changing that
candidate can therefore refuse the retry even when the reported model name is
unchanged.

Each refusal names the failed proof and points to `no-mistakes rerun`.
The new run records which run, step, and round it continues, the failed step's error, and the preserved head it started from.
Its run object shows that link as `retry_of`, and the failed run's run object names its continuation as `retried_by`; the new run's own outcome completes the trail.
A failed run is continued at most once.
Retry is never offered as an automatic next action: it runs only when you ask for it.
Like `axi run`, it then blocks until the next gate, CI-ready decision point, or final outcome, bounded by `--wait` (default `8m`).

| Flag | Type | Default | Description |
| ---- | ---- | ------- | ----------- |
| `--run` | `string` | (none) | ID of the failed run, which must be the current branch's latest run (required) |
| `--wait` | `duration` | `8m` | Maximum time to block before returning a structured reattach hint |

## no-mistakes eject

Remove the gate from the current repository.

```sh
no-mistakes eject
```

Removes the `no-mistakes` remote only when it has exactly one literal URL (as written in `.git/config`, before any `url.<base>.insteadOf` rewrite) inside this home's `repos` directory; any other remote, such as another no-mistakes home's gate in a shared `.git`, a remote you pointed elsewhere, or one with several URLs, is left in place.
In a linked worktree of a bare repository, it removes only that worktree's own wiring to its gate (plus a shared remote from an older version that names the same gate), so sibling worktrees keep theirs. It refuses when the gate recorded for this path belongs to a worktree that has since moved, and says what to run first.
It deletes the bare repo directory, cleans up worktrees, and deletes the database record (cascades to runs and steps).
It does not remove any legacy repo-local agent skill files left by older versions; current `init` installs the skill at user level instead.

## no-mistakes attach

Attach to the active pipeline run.

```sh
no-mistakes attach [--run <id>]
```

| Flag    | Type     | Default | Description                                           |
| ------- | -------- | ------- | ----------------------------------------------------- |
| `--run` | `string` | (none)  | Attach to a specific run ID instead of the active run |

Opens the TUI for the active run anywhere in the current repo. If `--run` is specified, attaches to that specific run regardless of branch. Unlike bare `no-mistakes`, this does not stay branch-scoped before falling back.

## no-mistakes rerun

Rerun the pipeline for the current branch.

```sh
no-mistakes rerun
no-mistakes rerun --intent "the revised user goal"
no-mistakes rerun --model openai-codex/gpt-5.4 --effort high
no-mistakes rerun --no-publish-intent
no-mistakes rerun --closes 95
no-mistakes rerun --pr-body-file ./pr.md
```

For selection, precedence, and inheritance rules, see [per-run Pi profiles](/no-mistakes/reference/global-config/#per-run-pi-profiles) and [per-run reviewer profiles](/no-mistakes/reference/global-config/#per-run-reviewer-profiles).

Starts a new pipeline run from the current gate branch, except when the latest
terminal run has a verified unpublished head whose custody has not been
returned: rerun then uses that preserved terminal head even if the gate branch
is stale. The command refuses instead of falling back to the gate branch when
the run-specific recovery ref is conflicting, invalid, or the recorded head is
unavailable. Use `no-mistakes axi status` and reconcile custody first in that
case.
When invoked from a clean worktree, `rerun` also refuses if that worktree's HEAD
differs from the selected gate or preserved head, before starting or superseding
any run. The error names both full commit SHAs;
inspect `no-mistakes axi status` and follow its custody guidance, then use
`no-mistakes axi run` to submit local commits. The refusal leaves both branches
unchanged; rerun never replaces its selected head with the caller's head.
The same check applies to `axi run`'s rerun fallback after an up-to-date push.
Dirty worktrees and callers without clean-head evidence, including TUI reruns,
retain the existing selection behavior.
If the selected prior run has explicit intent, rerun inherits it exactly by default;
otherwise it performs fresh intent inference. `--intent` supplies a new canonical
explicit intent in either case. Inherited intent keeps distinct rerun provenance;
an override is recorded as newly supplied explicit intent, while fresh inference
records the transcript source. Omission of the generated Intent section is always
inherited from the selected prior run; `--no-publish-intent` and an applicable
[`intent.publish_intent: false`](/no-mistakes/reference/global-config/#intent)
in your global config can only add omission, never remove it. If another run is active on that branch, rerun
cancels it before starting over. Treat rerun as a between-runs action after a
failed or cancelled outcome; use `axi run` for separate local fixes, and do not
use rerun to bypass a gate. When the run failed only because an agent invocation
failed, [`no-mistakes axi retry`](#no-mistakes-axi-retry) continues it from the
failed step instead of repeating every completed step. With the opt-in global
[`rerun_resume`](/no-mistakes/reference/global-config/#rerun_resume), rerun itself
continues a run that failed or was superseded in Review, Test, Document or Lint
from that step, for any cause, whenever the same-SHA fence holds, and validates
from step 1 otherwise.

| Flag | Type | Default | Description |
| ---- | ---- | ------- | ----------- |
| `--intent` | `string` | (none) | Explicit intent overriding inherited intent or fresh inference |
| `--caller-restrictions` | `string` | inherited | Capture a replacement [caller-restrictions record](#caller-restrictions) for the new run |
| `--no-publish-intent` | `bool` | `false` | Keep the generated `## Intent` section out of the PR body for this rerun (adds to the inherited decision; tighten-only) |
| `--closes` | `string`, repeatable | (none) | Issue the PR fully resolves; adds to the [closing references](#closing-issues) inherited from the selected prior run |
| `--pr-title` | `string` | (none) | Replace the inherited [supplied PR title](#supplied-pr-title-and-description); freshly passing it also updates an existing PR |
| `--pr-body-file` | `string` | (none) | Replace the inherited supplied PR description from a file, or `-` for stdin; freshly passing it also updates an existing PR |
| `--model` | `string` | (none) | Pi provider/model ID for an immutable [per-run profile](/no-mistakes/reference/global-config/#per-run-pi-profiles) |
| `--effort` | `string` | (none) | Pi reasoning effort for that profile; omitted fields inherit `agent_config.pi` |
| `--reviewer` | `string` | inherited | Reviewer harness for the new run; omission inherits the previous run's resolved reviewer pin |
| `--reviewer-model` | `string` | (none) | Reviewer model; requires `--reviewer`, defaults to its `agent_config` profile |
| `--reviewer-effort` | `string` | (none) | Reviewer effort; requires `--reviewer`, defaults to its `agent_config` profile |

## no-mistakes sync

Freshly verify and, with confirmation, safely move the invoking branch to an exact pipeline-owned push binding.

```sh
no-mistakes sync
no-mistakes sync --check
no-mistakes sync --yes
no-mistakes sync --recover
no-mistakes sync --recover --keep-local
no-mistakes sync --bind-archive-ref refs/heads/archive/<name>
no-mistakes sync --adopt-published
```

| Flag                 | Type     | Default | Description                                                     |
| -------------------- | -------- | ------- | --------------------------------------------------------------- |
| `--check`            | `bool`   | `false` | Verify and print the fresh plan without changing `HEAD`         |
| `-y`, `--yes`        | `bool`   | `false` | Apply an eligible guarded synchronization without an interactive prompt |
| `--recover`          | `bool`   | `false` | Return custody of a branch stranded by a terminal run with unpublished pipeline commits (a no-op when cancellation already released the branch), or perform `recover_remote_rewritten` |
| `--keep-local`       | `bool`   | `false` | With `--recover`: keep the current local head; never touches the worktree |
| `--bind-archive-ref` | `string` | (none)  | Bind one existing `refs/heads/archive/*` commit as exact keep-local recovery evidence without changing Git refs |
| `--adopt-published`  | `bool`   | `false` | Adopt a clean diverged local head into its stale gate lane only when the configured push target has that exact head |

Without `--yes`, apply prints the exact full-SHA plan and requires TTY confirmation; `--recover` and `--adopt-published` also prompt before their guarded changes. Rewritten-remote recovery confirms that it will anchor the superseded head and rebind the recorded push binding without moving the worktree. Archive binding is itself explicit, does not prompt, and cannot be combined with synchronization, recovery, or `--yes`.
A non-TTY apply or recovery refuses with a direct `--yes` hint.
The command uses the same service and safety contract as `no-mistakes axi sync`, including the guarded equivalent advance and custody recovery documented there; it never stashes, rebases, creates a merge commit, switches branches, deletes a branch, or updates an external remote.

## no-mistakes status

Show repo, daemon, active run, and relevant cached local-branch synchronization status.

```sh
no-mistakes status
```

Displays:

- Repo path, upstream URL, and fork URL when configured
- Gate path
- Daemon status (running/stopped, PID)
- Active run details: ID, branch, status, head SHA, start time

## no-mistakes runs

List recorded pipeline runs for the current repo.

```sh
no-mistakes runs [--limit <n>]
```

| Flag      | Type  | Default | Description                       |
| --------- | ----- | ------- | --------------------------------- |
| `--limit` | `int` | `10`    | Maximum number of runs to display |

Shows runs newest-first with branch, status (styled), short SHA, timestamp, and PR URL if set.

## no-mistakes eval

Inspect the locally collected review-case corpus before spending tokens, replay an explicit agent and model with isolated no-mistakes state and a throwaway worktree, and report finding-level scores, token cost, wall time, and the recall-versus-cost frontier. Eligible cases are collected automatically as runs finish; `eval capture <run-id>` collects one on demand; `eval miss ingest <run-id> --finding '<json>'` labels a confirmed post-PR miss (review passed green, later caught) as false-negative gold.

See [Evaluation toolkit](/no-mistakes/reference/eval/) for the local-only boundary, collection and retention, command flags, label policy, and reporting semantics.

## no-mistakes export

Export one run's stored delivery facts on demand, without a daemon or a Git checkout:

```sh
no-mistakes export --run <id> --json
```

Both flags are required. The command reads the existing `NM_HOME` database in a
single read-only snapshot. It never creates a database, migrates its schema, runs agents,
queries a forge, or sends telemetry. A missing run, damaged database, or schema
missing required columns returns a nonzero exit status and no JSON document.
SQLite may create its normal `-wal` and `-shm` sidecars while reading a WAL database.

The JSON document has `schema_version: 1` and these fields:

| Field | Stored facts |
| ----- | ------------ |
| `run` | `id`, `repo_id`, `branch`, `head_sha`, `base_sha`, `submitted_head_sha`, `pr_url`, `status`, `created_at`, `updated_at`, `parked_ms`, `awaiting_agent_since`, `ci_ready_at` |
| `steps[]` | `id`, `name`, `order`, `status`, `exit_code`, `started_at`, `completed_at`, `duration_ms`, `response_origin`, `ci_attempt`, `carried_from`, `rounds[]` |
| `steps[].rounds[]` | `id`, `round`, `trigger`, `created_at`, `duration_ms`, `reviewed_head_sha`, `selection_source`, `selected_finding_ids`, `response_origin`, `repair_published`, `gate` |
| `invocations[]` | `id`, `step_name`, `round`, `purpose`, `agent`, `model`, `model_provider`, `session_mode`, `started_at`, `completed_at`, `duration_ms`, `subprocess_wait_ms`, `exit_status`, `failure_category`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens`, `fresh_input_tokens`, `reasoning_tokens`, `delta_input_tokens`, `delta_output_tokens`, `delta_cache_read_tokens` |

`repo_id` is the exact local repository record's ID. Repository URLs and filesystem
paths are excluded. Steps belong to the enclosing run, rounds to the enclosing
step, and invocations bind to that run through their stored `step_name` and `round`.
Steps are ordered by stored order then ID, rounds by round number then ID, and
invocations by start time then ID. Empty collections are `[]`.

A reused step has `carried_from: {"run_id": "<source-run-id>", "step_id": "<source-step-id>"}`.
Its completed or skipped status and timing fields describe work performed in that
source run. Rounds and agent invocations remain scoped to the requested run, so
export the source with `no-mistakes export --run <source-run-id> --json` and locate
`<source-step-id>` to inspect the reused work's rounds and calls. The link uses the
stored source step reference, including the original source retained by repeated
retries. `carried_from` is `null` when no source reference was stored. If the
referenced row is unavailable, its `run_id` is `null` and the known `step_id` remains.

Timestamps are Unix seconds. Durations are stored milliseconds, never recomputed
from timestamps. Missing nullable facts are JSON `null`, including unreported
token counts for error or cancelled invocations. All invocation outcomes are
included. The raw token counters and per-round `delta_*` counters are distinct,
because resumed sessions can report cumulative usage.
Empty stored model names, failure categories and unrecorded selections are `null`.

Each round's `gate` object contains `first_parked_at`, `reason`, `owner`,
`notified_at`, `escalated_at`, `responded_at`, `responder_identity`, `action`, and
`resolution_evidence`. All are currently `null`: the database has no durable
per-gate history for these facts. The object does not assert that the round
parked. Round creation is not a park or response timestamp. The run's
`awaiting_agent_since` is only its current park stamp, and `parked_ms` is an
aggregate across waits. Neither reconstructs earlier gates.

`response_origin` records `interactive`, `auto_yes`, or `unknown` as stored. It
does not identify a person. `selection_source` is separate and can be `user`,
`user_declined`, `auto_fix`, or `null`. `user_declined` does not prove human action
or distinguish approve, skip and abort. `selected_finding_ids: []` records an
explicit empty selection, while `null` means no stored selection.

The `ci` step and its repair rounds describe no-mistakes monitoring, repair and
wait work. `repair_published` records publication of a local repair round.
`ci_attempt` is currently `null`: no authoritative hosted-job attempt ID is stored
on a step. Local round numbers are not GitHub attempt numbers. Hosted job queue
and execution times are unavailable and are not inferred from local durations.

The export uses an explicit field list. Prompts, findings prose, config snapshots,
session identities, intent, logs, raw terminal text, errors and private paths are
excluded. There is no option to include those payloads. Output stays local unless
you explicitly share it. Repeating an export of unchanged storage produces the
same document. Consumers must tolerate additive fields and new source/origin
values. Incompatible shape or unit changes require a new `schema_version`.

## no-mistakes stats

Show historical usage stats across all repos.

```sh
no-mistakes stats
```

Displays total changes, rescued changes, rescue rate, reported and fixed mistakes, fixes by pipeline step, and the top repos by rescue activity.

Runs with [quota-aware routing](/no-mistakes/reference/global-config/#quota_routing) records also show the chosen agent order, candidate evidence, routing reason, and recorded mid-run switches. `--run <id>` limits that output to one run.

Use `--agents` for local, per-purpose agent performance aggregates: duration and the subprocess-vs-model time split, session mode, errors, the token totals (input, output, cache-read, cache-creation, fresh input, reasoning), and the model round-trip and tool-category activity histogram, with a `METRICS` coverage count that tells a real zero apart from missing instrumentation.
Use `--run <id>` to inspect the individual agent invocations for one run - including each invocation's per-round token deltas next to the adapter counters, tool-category breakdown, workload size, finding count, and fallback reason - plus the total time parked at approval gates; it implies `--agents`.
Pinned runs also print the requested [Pi profile](/no-mistakes/reference/global-config/#per-run-pi-profiles) and independent [reviewer profile](/no-mistakes/reference/global-config/#per-run-reviewer-profiles), when present, above that table. When both are present, the Pi profile is labeled as the primary selection and the reviewer is listed separately. `MODEL` in the invocation table is served evidence, not the pin.
The combined Document/Lint invocation is labeled `housekeeping (document+lint)` and attributed to `document+lint`, making its shared duration and tokens explicit without adding a second agent call.
See [local telemetry](/no-mistakes/reference/environment/#what-stays-local-and-what-leaves-the-machine) for token definitions and missing-value semantics.
A `--agents` token total is all-or-nothing: it reads `-` for the whole purpose unless every invocation in it reported that field, so one failed round that reported no usage leaves the group's total unknown instead of silently under-counted.

```sh
no-mistakes stats --agents
no-mistakes stats --run <id>
```

This detailed performance evidence stays local in `state.sqlite`; it is not sent to telemetry.
The field definitions and their local/remote split are owned by [the environment reference](/reference/environment/#what-stays-local-and-what-leaves-the-machine).

## no-mistakes doctor

Check system health and dependencies.

```sh
no-mistakes doctor
```

Checks:

- `git` binary
- `gh` CLI (optional, needed for GitHub PR and CI steps)
- `az` CLI (optional, needed for Azure DevOps PR and CI steps)
- Data directory (`~/.no-mistakes/`)
- SQLite database
- Daemon status
- Agent runners: native binaries `claude`, `codex`, `grok`, `acli`, `opencode`, `pi`, `copilot`, and `agy` (Antigravity), plus the optional ACP bridge `acpx`
- ACP alias default binaries: `cursor-agent` plus `acpx` for `cursor`, and `devin` plus `acpx` for `devin`
- Effective global agent configuration, reported as `gate validation`; an unavailable configured runner is a failed check because the gate cannot validate without it
- Every configured [`forge_profiles`](/no-mistakes/reference/global-config/#forge_profiles) entry, reported as `forge <key>` (for example `forge github.com` or `forge github.com/owner`): the profile resolves and validates, its provider CLI is installed, and that CLI is authenticated for the profile's host
- Every configured [`provider_plugins`](/no-mistakes/reference/global-config/#provider_plugins) entry, reported as `plugin <name>`: that its command executable resolves

Uses indicators: `✓` (available), `–` (not found, optional), `✗` (problem detected).

The standalone runner rows inspect default binary names; each ACP alias row (`cursor`, `devin`) reports whichever of its command binary and `acpx` are missing.
The [Global Config Reference](/no-mistakes/reference/global-config/) owns ACP gate-validation availability and probing semantics.
Each validation run performs the authoritative agent resolution again after applying any trusted repository-level override.

`doctor` checks `gh`, `az`, and `origin` (Cursor Origin) availability, and that each configured [provider plugin](/no-mistakes/reference/global-config/#provider_plugins) command resolves (it does not run the plugin's handshake). [Provider Integration](/no-mistakes/guides/provider-integration/) owns the separate setup checks for GitLab, Forgejo, Bitbucket Cloud, Gitea, and the Azure DevOps extension and PAT.

`tea` stays docs-only like `glab`, `forgejo-axi`, and Bitbucket's env vars, rather than an active `doctor` check like `gh`/`az`: Gitea is almost always self-hosted, so a bare "`tea` not found" row would be a near-universal, low-value warning for the vast majority of users who have no Gitea instance at all.

## no-mistakes update

Update the installed binary and reset the daemon.

```sh
no-mistakes update
no-mistakes update --beta
no-mistakes update -y
no-mistakes update --force
no-mistakes update --when-idle
```

Downloads the latest release, verifies the SHA-256 checksum, atomically replaces the running binary, and resets the daemon when it is running or stale daemon artifacts exist so the new executable is picked up, preferring the managed service path (on macOS and Linux the newly installed binary's `daemon start` rewrites the service definition) and falling back to a detached daemon if service startup is unavailable or fails.
By default this installs the latest stable release.
Pass `--beta` to include prereleases and install the latest beta when one is newer than the current stable release.
Version discovery reads a `channels.json` manifest from the GitHub release-asset CDN (`releases/download/channels/channels.json`) so it does not consume the unauthenticated REST API rate limit. If the manifest is unavailable or invalid, the update fails without falling back to the REST API.
If the daemon is running from a different executable path, update still prompts before replacing it; pass `-y`/`--yes` to answer that prompt non-interactively.
If the daemon executable path cannot be determined, the update aborts before replacement.
If the daemon does not come back cleanly after a successful replacement, the command reports that failure.
With `--when-idle`, update installs the new binary and schedules the daemon restart for when no run is executing, instead of resetting it now.
When the running binary resolves into `/nix/store`, update prints that self-update is unavailable for Nix installs and exits without a version check; upgrade through Nix instead (see [Installation](/no-mistakes/start-here/installation/#nix)).
On macOS, removes the quarantine extended attribute.
[Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping)
owns the active-run guard, the scope of `--force` and `--yes`, and recursive
validation-step containment.

Because `update` installs the latest official release binary, the replacement binary includes the default self-hosted telemetry host and website ID. Disable telemetry with `NO_MISTAKES_TELEMETRY=0`, or override the host and website ID with `NO_MISTAKES_UMAMI_HOST` and `NO_MISTAKES_UMAMI_WEBSITE_ID`.

Background update checks run automatically on each CLI invocation (except `update` itself and version queries `--version` / `-v`, which stay side-effect-free). If a newer version is available, a notification is printed to stderr. Suppressed for dev builds, for Nix-store installs, or when `NO_MISTAKES_NO_UPDATE_CHECK=1` is set.

## no-mistakes daemon start

Start the daemon, installing or refreshing the managed service when possible.

```sh
no-mistakes daemon start
no-mistakes daemon start --force
```

Prefers the managed service path and falls back to a detached daemon if service install or startup is unavailable or fails; [`daemon.service_manager: never`](/no-mistakes/reference/global-config/#daemonservice_manager) skips the service entirely. If the daemon is already running, the command refreshes a stale macOS `launchd` or Linux `systemd` service definition and restarts through the managed service; if the definition is unchanged, it reports that the daemon is already running. That restart passes the same active-run guard as `daemon restart`, so `--force` is needed to refresh a definition while pipeline runs are active. [Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping) owns the active-run guard, the scope of `--force`, and the startup readiness, timeout, fallback cleanup, and singleton lifecycle details.

## no-mistakes daemon stop

Stop the running daemon process.

```sh
no-mistakes daemon stop
no-mistakes daemon stop --force
```

[Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping)
owns the active-run guard, the scope of `--force`, and recursive
validation-step containment.

This does not remove the managed service. A later `no-mistakes`, `no-mistakes daemon start`, `init`, `attach`, `rerun`, or `update` can start the daemon again through the same service manager when available, or as a detached daemon otherwise.
On macOS, the retained LaunchAgent starts the daemon again at the next login; the stop output names its plist and points to `daemon uninstall`.

## no-mistakes daemon uninstall

Stop and remove the macOS LaunchAgent for the current `NM_HOME` instance.

```sh
no-mistakes daemon uninstall
no-mistakes daemon uninstall --force
```

Removes the LaunchAgent plist and names it in the output. If no LaunchAgent is installed, it succeeds with a message saying so. On other platforms it changes nothing, prints that no service removal is available there, and exits 0. It preserves application data and does not stop a detached daemon when no managed service exists. A later `daemon start` or a command that ensures the daemon is running can install the service again.

[Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping) owns the active-run guard, the scope of `--force`, and recursive validation-step containment.

## no-mistakes daemon restart

Restart the daemon.

```sh
no-mistakes daemon restart
no-mistakes daemon restart --force
no-mistakes daemon restart --when-idle
```

Stops the current daemon and starts it again. This works whether the daemon is currently running or not.
With `--when-idle` and a running daemon, schedules the restart for when no run is executing instead, holding new gate pushes until then.
[Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping)
owns the active-run guard, the scope of `--force`, and recursive
validation-step containment.

## no-mistakes daemon status

Check whether the daemon is running.

```sh
no-mistakes daemon status
```

Shows the PID if the daemon is running.
