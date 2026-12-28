---
title: Troubleshooting
description: Common problems and how to debug them.
---

Most problems fall into one of three buckets: daemon not running, agent not
found, or push not triggering the pipeline. This page walks each one.

First stop for anything: `no-mistakes doctor`.

## Debug in this order

```mermaid
flowchart TD
  problem["Something is wrong"] --> doctor["Run no-mistakes doctor"]
  doctor --> daemon{"Daemon issue?"}
  daemon -- "yes" --> daemonpath["Check daemon status and daemon.log"]
  daemon -- "no" --> triggered{"Did the push trigger a run?"}
  triggered -- "no" --> gate["Check remote, hook, and socket"]
  triggered -- "yes" --> provider["Check agent or provider setup"]
```

That order matches the actual boundaries in the system:

- local environment and binaries
- daemon and gate wiring
- provider-specific PR or CI integration

## Daemon won't start

Symptoms: `no-mistakes daemon status` shows stopped, or `no-mistakes` exits with "daemon not running."

### Start it manually

```sh
no-mistakes daemon start
```

By default, this installs or refreshes the managed service (launchd, systemd user service, or Task Scheduler), then starts it. If service install or startup fails, it falls back to a detached daemon.

### The daemon runs on the host instead of in my container

In a distrobox or toolbox container, `systemctl --user` reaches the host's service manager, so the daemon runs on the host and may not find tools installed only in the container (for example `gh: No such file` at the push step). Set [`daemon.service_manager: never`](/no-mistakes/reference/global-config/#daemonservice_manager) in `~/.no-mistakes/config.yaml`, then run `no-mistakes daemon restart` inside the container.

### Check logs

```sh
tail -f ~/.no-mistakes/logs/daemon.log
```

### Check for stale artifacts

A leftover socket and PID file from an unclean exit clear themselves: once the recorded daemon process is provably gone, status checks report the daemon as not running and remove both files (see [Daemon & Worktrees](/no-mistakes/concepts/daemon/)).
If a command still reports `connect to daemon socket: ... connection refused`, the PID file names a process that is still alive or cannot be verified:

```sh
ls -la ~/.no-mistakes/daemon.pid ~/.no-mistakes/socket
```

Check that process, then run `no-mistakes daemon start`.

### "a no-mistakes daemon is already running for this NM_HOME"

This error always means a genuinely live daemon: the lock it reports cannot go stale (see [Daemon & Worktrees](/no-mistakes/concepts/daemon/) for the singleton-lock model).
Manage that daemon with `no-mistakes daemon status` and `no-mistakes daemon stop` instead of deleting the lock file - deleting the file does not release the lock and only weakens the guard.

If the socket exists and the process is running but stuck or unresponsive, `no-mistakes` bounds the connection wait with [`daemon_connect_timeout`](/no-mistakes/reference/global-config/#daemon_connect_timeout) and fails fast with an error naming the socket path instead of silently starting a second daemon. Restart the stuck daemon:

```sh
no-mistakes daemon stop
no-mistakes daemon start
```

If the socket file exists but nothing answers at all (a dead socket left behind by an unclean exit, e.g. a crash or `SIGKILL`), commands that ensure the daemon is running (`no-mistakes`, `init`, `attach`, `rerun`, `axi run`, `axi respond`) now fail fast with a `connect to daemon socket` error instead of silently starting a replacement daemon. The error message itself includes a `(run 'no-mistakes daemon start' to recover)` hint - run `no-mistakes daemon start` directly to recover, since it self-heals past a dead socket and starts a fresh daemon.

### "configured worktree placement is unusable"

The daemon refuses to start while any [`worktree_roots`](/no-mistakes/reference/global-config/#worktree_roots) entry names a directory it cannot create run worktrees in, and `~/.no-mistakes/logs/daemon.log` names the offending entry.
Because every command starts the daemon, that takes the whole CLI down until the entry is fixed: point it at a directory outside `NM_HOME` and outside every gated checkout, or remove it, then run `no-mistakes daemon start`.

### Managed service logs

- **macOS (launchd):** `launchctl list | grep no-mistakes` and check `~/Library/LaunchAgents/com.kunchenguid.no-mistakes.daemon.*.plist`
- **Linux (systemd):** `systemctl --user status no-mistakes-daemon-*` and `journalctl --user -u no-mistakes-daemon-* -f`
- **Windows (Task Scheduler):** `schtasks /query /tn "no-mistakes-daemon-*"`

### `NM_HOME` collisions

If you have multiple installs with different `NM_HOME` roots, each gets its own scoped service name (with a short suffix derived from the path). Make sure you're looking at the right one - `no-mistakes daemon status` reports which.

## `no-mistakes update` refuses or aborts

Symptom: `update` refuses because active pipeline runs are in progress (`--when-idle` lets them finish instead, unless the running daemon is too old to wait), prompts because the daemon is running from a different executable path, or aborts because the daemon executable path cannot be determined.

`update`, `daemon stop`, and `daemon restart` all refuse by default while pipeline runs are active and list the affected runs; [Daemon & Worktrees](/no-mistakes/concepts/daemon/#starting-and-stopping) owns the guard's exact rules, including why `-y`/`--yes` does not bypass it.

First inspect each listed run with `no-mistakes axi status --run <id>`.
A parked CI gate can clear itself after its PR becomes terminal, including after a daemon restart.
The [`ci_timeout` reference](/no-mistakes/reference/global-config/#ci_timeout) owns the exact fail-closed reconciliation rules, and [Daemon & Worktrees](/no-mistakes/concepts/daemon/#crash-recovery) owns restart behavior.

After upgrading from an older release, starting the daemon automatically completes stale active rows that already have a persisted merged or closed PR state.
Do not edit `state.sqlite` directly.

Only when you have confirmed it is acceptable for every remaining listed active run to fail, force the lifecycle operation:

```sh
no-mistakes daemon stop --force
no-mistakes update
```

## Agent binary not detected

Symptom: `doctor` reports that gate validation is unavailable, or a run fails before its first pipeline step because no runnable agent was found.

This is a hard failure, not a degraded validation mode.
`no-mistakes` will not silently skip review, test evidence, documentation, or agent-assisted lint and report the remaining work as a passed gate.

### Check PATH

The daemon uses the same binary-discovery order described in [Choosing an Agent](/no-mistakes/guides/agents/). Its effective `PATH` comes from the startup process described in [Environment the daemon sees](/no-mistakes/reference/environment/#environment-the-daemon-sees).

If a native agent is installed in a version-manager shim directory or another nonstandard location, set an explicit override in `~/.no-mistakes/config.yaml`:

```yaml
agent_path_override:
  claude: /Users/you/.local/bin/claude
```

For explicit ACP targets and [ACP aliases](/no-mistakes/reference/global-config/#agent), set `acpx_path` for the bridge.
If the raw target command is also outside `PATH`, set its target key in `acp_registry_overrides`; `agent_path_override` applies only to native agents:

```yaml
acpx_path: /Users/you/.local/bin/acpx
acp_registry_overrides:
  cursor: /Users/you/.local/bin/cursor-agent acp
```

For Antigravity or Gemini-based driving agents, install a supported native agent CLI separately or configure a working ACP target such as `agent: acp:gemini` with `acpx` installed.
The calling agent is the AXI driver, not an implicit pipeline-agent backend.

The daemon logs its effective `PATH` at startup in `~/.no-mistakes/logs/daemon.log` with the message `daemon environment ready`. A `login shell environment resolution failed` or `login shell environment resolution returned no entries` warning means the fallback `PATH` may omit version-manager tools. A `login shell binary is missing` warning means the configured shell was absent and the daemon waited for it. Restart the daemon to pick up a shell that appeared or changed later; reinstalling the service is not a substitute. The [environment reference](/no-mistakes/reference/environment/#environment-the-daemon-sees) owns the retry, fallback, and service bootstrap details.

### Restart the daemon after installing a new agent

```sh
no-mistakes daemon stop
no-mistakes daemon start
```

## Agents fail with "403 Request not allowed" behind a proxy

Symptom: runs fail and the step log shows agents (for example `claude --print`) unable to reach the network, often with `403 Request not allowed`.

A managed daemon started by launchd or systemd inherits only a minimal environment, so it does not see the `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` / `ALL_PROXY` variables from your shell. `no-mistakes` bakes any proxy variables that are set when you install or refresh the service into the generated service definition. If you set up the proxy after installing, re-run the installer or `no-mistakes daemon restart` (with the proxy variables exported) so they get baked in, then confirm them in `~/.config/systemd/user/no-mistakes-daemon-*.service` on Linux or `~/Library/LaunchAgents/com.kunchenguid.no-mistakes.daemon.*.plist` on macOS. Once baked in, the values survive later restarts and binary upgrades even from a shell that does not export them, so you only need the variables exported the first time. Windows Task Scheduler inherits your logon environment and needs no forwarding.

## macOS App Management prompts during agent runs

Pipeline prompts steer agents to keep intentional writes inside the disposable worktree and avoid mutating system locations such as `/Applications`, Homebrew-managed packages, or global tool configuration.
This reduces macOS App Management prompts from agent-invoked commands, but it is not an OS sandbox.

If you still see prompts, check the step log for commands that intentionally write outside the worktree and move that setup into your normal development environment or an explicit repo-local command.
Requested test evidence may still be written outside the worktree under the [managed evidence directory](/no-mistakes/reference/global-config/#testevidence), even when you [opt out of publication](/no-mistakes/reference/global-config/#keeping-evidence-on-this-machine).
Normal tool temp or cache writes can still happen outside the worktree.
Testing prompts ask agents to remove transient working-tree artifacts they created, such as downloaded models, caches, build outputs, large binaries, or generated data directories, before completion.

## A pipeline step failed

Symptom: a run stops with a failed step.

Check the per-step log at `~/.no-mistakes/logs/<runID>/<step>.log`.
Fatal step errors are appended to that log, so failures such as rejected pushes include the returned error output there instead of only appearing in `daemon.log`.

### A run failed on a provider error, usage limit, or agent exit

When the failed step is Test or an earlier step and its error came from the agent invocation itself, continue the run instead of starting over:

```sh
no-mistakes axi sync --recover   # when the run left unpublished pipeline commits
no-mistakes axi retry --run <id>
```

The retry keeps every committed correction, carries the steps before the failed one, and restarts the failed step from the beginning.
It refuses, naming the proof that failed, when the failure is about the change itself, the branch or head moved, or the configuration changed; use `no-mistakes rerun` then.
See [`no-mistakes axi retry`](/no-mistakes/reference/cli/#no-mistakes-axi-retry) for every proof.

### A run pushed, then failed in PR or CI

When Push succeeded and the PR or CI step then failed, for example on a transient forge API error, continue only the delivery:

```sh
no-mistakes axi retry --run <id>
```

The new run carries every validation step and Push, runs only PR and CI, and never pushes.
It refuses when the remote branch cannot be read or no longer has the run's pushed head; use `no-mistakes rerun` then.

### Push fails with `refusing to force-push`

This means the live remote branch changed after the pipeline's last observed head and contains commit(s) the validated worktree did not incorporate.
`no-mistakes` refuses the push instead of overwriting that remote work.

Fetch and inspect the configured push target, then rebase or merge the remote work into your branch before pushing through `no-mistakes` again.
If the overwrite is intentional, push manually to the actual remote after reviewing the commits that would be discarded.

### Push fails with `refusing to allow an OAuth App to create or update workflow ... without workflow scope`

This means the branch touches a `.github/workflows/*.yml` or `*.yaml` file and the push credential (a GitHub OAuth token or PAT stored for the push target's host) lacks the `workflow` scope.
GitHub rejects the push before the pipeline can open or update the PR.

Resolve it by adding the `workflow` scope to your GitHub credential before pushing through `no-mistakes` again:

```sh
# If you authenticated gh via OAuth (web browser):
gh auth refresh -s workflow

# If you authenticated gh with a classic PAT, its scopes are immutable —
# create a new classic PAT that includes the workflow scope at
# https://github.com/settings/tokens, then re-authenticate:
gh auth login --with-token < new-pat.txt

# If you authenticated gh with a fine-grained PAT, its repository
# permissions are editable — set Workflows to Read and write at
# https://github.com/settings/personal-access-tokens (the token value
# stays the same, so no re-authentication is needed).

# Then configure git to use the refreshed credential:
gh auth setup-git
```

If your push target's HTTPS remote embeds the PAT in its URL (for example `https://<token>@github.com/...`), `gh auth setup-git` updates only the credential helper — no-mistakes pushes using the token in the remote URL, so that URL must be refreshed too.

no-mistakes keeps its own copy of the push target's URL on the gate's bare repo, so updating the URL in your checkout alone is not enough: re-run `no-mistakes init` afterward so the gate picks up the refreshed URL.

```sh
git remote set-url origin https://<new-token>@github.com/<owner>/<repo>.git
no-mistakes init
```

If you push to a fork (see [GitHub fork contributions](/no-mistakes/guides/provider-integration/#github-fork-contributions)), the fork URL is stored separately and a bare `no-mistakes init` preserves it. Pass the refreshed URL explicitly:

```sh
no-mistakes init --fork-url https://<new-token>@github.com/<fork-owner>/<repo>.git
```

Prefer authenticating through the credential helper (`gh auth setup-git`) over embedding a PAT in the URL — a clean URL with no embedded token needs no `init` after a credential refresh.

This only affects branches that modify workflow files.
A branch that touches no `.github/workflows/*.yml` or `*.yaml` pushes normally with a standard `repo`-scoped token.

### Rebase pauses because the branch carries unpushed default-branch commits

The branch may contain unrelated local-default work. The [Rebase reference](/no-mistakes/reference/pipeline-steps/#rebase) owns the exact conditions for this pause.

Publish those commits to the run's integration base if they belong in the shared base, or rebuild the feature branch from that base to remove the unrelated work before running the gate again.
Approve the finding only when you have confirmed the local default-branch work belongs in the delivery branch.

## `git push no-mistakes` doesn't start a pipeline

Symptom: push succeeds but `no-mistakes` shows no active run.

### Check the remote

```sh
git remote -v | grep no-mistakes
```

If it's missing, run `no-mistakes init` again.
Re-running init refreshes an existing gate and repairs the `no-mistakes` remote when it is missing.
If init instead refuses because the remote already exists with another URL, it leaves that remote alone; when the `.git` is shared with another no-mistakes home, follow the `url.<base>.insteadOf` rewrite the refusal prints (see [`no-mistakes init`](/no-mistakes/reference/cli/#no-mistakes-init)).
It also reattaches an existing gate after you rename or move the repo directory, as long as the old path no longer exists.

### Check the receive hooks

The gate's bare repo has a `pre-receive` hook that authorizes ref updates before mutation and a `post-receive` hook that notifies the daemon after an admitted push. Look at the gate path:

```sh
no-mistakes status
# gate path is shown in the output

ls -la <gate-path>/hooks/pre-receive <gate-path>/hooks/post-receive
```

Both hooks should be executable. If either is missing or non-executable, `no-mistakes init` will reinstall it for an existing no-mistakes-managed gate.
For validated registered gates and strictly named legacy gates, `no-mistakes daemon restart` also installs missing no-mistakes-managed hooks and refreshes legacy managed hooks. An existing custom pre-receive hook is preserved behind the managed admission wrapper.
Current managed hooks resolve the gate as an absolute bare-repo path before notifying the daemon, so a shell with a bad `PWD` value cannot accidentally report the gate as `.`.
If `notify-push.log` mentions `invalid gate path: .`, refresh the managed hook with `no-mistakes init` or `no-mistakes daemon restart`, then push again.

Also check `<gate-path>/notify-push.log`. The hook now appends daemon notification failures there and prints the same error back to the pushing client.

A daemon refuses a gate that does not sit under [its own root](/no-mistakes/reference/environment/#nm_home) with `gate ... does not belong to this daemon's home`. The managed hooks derive the owning root from the gate path, so they cannot produce this; it means a caller handed a daemon a gate belonging to a different root - a hand-run `no-mistakes daemon admit-push` / `notify-push`, or a client talking to the socket directly. Point the call at the gate under that daemon's own root, or push through the gate's own remote.

### Check the daemon socket

Both receive hooks talk to the daemon over `~/.no-mistakes/socket`. If the daemon is not running, pre-receive admission fails closed and the push is rejected before any gate ref changes. Start the daemon and push again.

If the gate is older, re-running `no-mistakes init` or restarting the daemon also reapplies hook-path isolation when Git supports `config --worktree`.
That protects the gate hook if a tool such as Husky wrote `core.hookspath` into shared git config from inside a linked worktree. [Crash recovery](/no-mistakes/concepts/daemon/#crash-recovery) owns the gate validation and migration rules used during restart.

## PR step is skipped

Symptom: pipeline completes but the PR step shows `skipped`.

Check the [Provider Integration](/no-mistakes/guides/provider-integration/) requirements. Most common causes:

- `gh`, `glab`, `forgejo-axi`, or `tea` not installed (or, for GitHub, not on `PATH`)
- The provider CLI reports that it is not authenticated; on GitHub, a timed-out or interrupted `gh auth status` is reported separately from auth failure
- Bitbucket env vars not set in the daemon's environment
- Upstream is not one of the hosts listed in Provider Integration (and no [provider plugin](/no-mistakes/reference/provider-plugin-protocol/) claims it)
- A provider plugin claims the host, but its command cannot be found or its `status` handshake exited non-zero
- Self-hosted GitHub Enterprise on a hostname that is not `github.com` isn't detected because `gh` isn't configured for the host; run `gh auth login --hostname your-ghe.example.com` so detection finds it. Once detection succeeds, the availability check is host-scoped (`gh auth status --hostname your-ghe.example.com`), so a stale token on `github.com` or any other configured gh host can no longer falsely mark the GHE repo as unauthenticated.
- Self-hosted GitLab on a hostname with no `gitlab` marker isn't detected because `glab` isn't configured for the host; run `glab auth login --hostname your-gitlab.example.com` so detection finds it. Once detection succeeds, the availability check is host-scoped (`glab auth status --hostname your-gitlab.example.com`), so a stale token on `gitlab.com` or any other configured glab host can no longer falsely mark the self-hosted repo as unauthenticated.
- Self-hosted Gitea isn't detected because `tea` has no login configured for the host; run `tea logins add --url https://your-gitea.example.com --token <token> --name <name>` (tea 0.x) or `tea auth login --host https://your-gitea.example.com --with-token < token-file` (tea 1.0) so detection finds it. tea 1.0 does not read tea 0.x logins, so after upgrading tea the PR step is skipped with `no tea 1.0 account configured` until you log in again. See [Self-hosted Gitea](/no-mistakes/guides/provider-integration/#self-hosted-gitea).
- The integration remote isn't recognized as Forgejo. Check [`FORGEJO_BASE_URL`](/no-mistakes/reference/environment/#forgejo_base_url) and, for a separate SSH hostname, [`FORGEJO_SSH_DOMAIN`](/no-mistakes/reference/environment/#forgejo_ssh_domain).
- `FORGEJO_SSH_DOMAIN` is set, but a `tea` login for the same host, such as one left from an earlier split-host workaround, is matched first and routes the repository to Gitea; with `tea` not installed or not logged in, the PR step is skipped with `tea CLI is not installed` or `tea CLI is not authenticated`. Remove the login with `tea logins delete <name>` (tea 0.x) or `tea auth logout --host <url>` (tea 1.0). See [`FORGEJO_SSH_DOMAIN`](/no-mistakes/reference/environment/#forgejo_ssh_domain).
- A non-GitHub repo record has a fork URL set; fork MR/PR routing is currently GitHub-only
- You pushed the effective PR base branch (see the [PR step's skip rules](/no-mistakes/reference/pipeline-steps/#pr))

## CI step stuck or timed out

Symptom: CI step keeps monitoring an open PR longer than expected, or pauses after the idle timeout.

By default, the run keeps monitoring the pull request after CI readiness is established, and ends when the PR is merged or closed, or when you explicitly hand it to human reviewers with [`no-mistakes axi handoff`](/no-mistakes/reference/cli/#no-mistakes-axi-handoff); handoff ends monitoring without cancelling, merging, or closing the PR. Ending it at readiness instead requires [`ci.release_after_checks_pass`](/no-mistakes/reference/repo-config/#cirelease_after_checks_pass). If the run has not finished, consult the [CI readiness rules](/no-mistakes/reference/pipeline-steps/#ci), including unresolved mergeability and checks missing from the PR rollup.

How long the monitor runs is controlled by `ci_timeout` in `~/.no-mistakes/config.yaml`, an idle timeout that re-arms whenever the upstream default branch advances; the [`ci_timeout` field reference](/no-mistakes/reference/global-config/#ci_timeout) owns the default, the `unlimited` keyword and its aliases, and the exact re-arm semantics.
Older config files may still contain an explicit `ci_timeout: "4h"` value; update it if you want the newer default behavior.

If the PR is still open at the timeout, the step pauses for approval with findings for the open monitoring state or any known unresolved failures.
You can approve, fix, skip, or abort from the TUI or `no-mistakes axi respond`.

A park that happens **before** the timeout, with a finding that CI checks could not be read from the provider, means the check read itself is failing (after 6 consecutive failed polls, the step stops waiting instead of spinning to `ci_timeout`). The finding is provider-neutral and the step log shows the underlying provider error; for GitHub, the finding adds a `gh >= 2.50` hint only when `gh` itself rejected the `pr checks --json` flag (a `gh` older than 2.50 does), and any other error is reported without a version diagnosis. The same park on GitLab, Forgejo, Bitbucket Cloud, Azure DevOps, Gitea, or a provider plugin points at that provider's CLI, credentials, or plugin instead. For GitLab's "waiting for the delivered commit's own checks" message, see [CI source-commit binding](/no-mistakes/reference/pipeline-steps/#ci).
Use `no-mistakes axi abort` only when you mean to cancel the whole active run.

## Step looks quiet or wedged

Symptom: `no-mistakes axi status` shows an active step with status `stalled` and `last_activity` prefixed by `quiet`; the TUI replaces the step's spinner with `stalled <duration>` (when the daemon supports live activity updates); or a review/test/lint step appears to run for longer than expected.

`stalled` and `quiet` mean the step has not recorded activity (a step-log line or native-agent lifecycle event) for longer than [`step_quiet_warning`](/no-mistakes/reference/global-config/#step_quiet_warning).
It is only a liveness signal.
It does not cancel the step, fail the run, or mean the pipeline is safe to bypass.
New activity clears the stalled presentation.

A quiet Review step still ends on its own: each fixer or reviewer invocation is independently bounded by [`review_agent_timeout`](/no-mistakes/reference/global-config/#review_agent_timeout).
A silent invocation is cancelled at that budget. A still-working one continues only until its configured still-working cap, and otherwise stops at this budget. With an eligible default-budget cut and [`agent_crash_retries`](/no-mistakes/reference/global-config/#agent_crash_retries) enabled, the same live run may retry the validation step; otherwise, or after retry proof fails or the budget is exhausted, the run fails with a timeout diagnostic in the step log.
An invocation that emitted output reports measured last-activity evidence, while a no-output invocation reports its measured no-output duration.
`step_quiet_warning` remains status-only; the idle window after the stall budget is a fixed 10 minutes (or the budget itself when shorter).
A quiet Test step is bounded the same way by [`test_agent_timeout`](/no-mistakes/reference/global-config/#test_agent_timeout), covering the post-test evidence-gathering agent and a Test-repair turn.
An expired Test budget parks for a decision rather than failing the run as a code defect; raise that setting when targeted tests or evidence gathering routinely stay quiet longer than the stall budget, and set [`test_agent_working_timeout`](/no-mistakes/reference/global-config/#test_agent_working_timeout) when a turn that was still working is cut there.
A Review cut deliberately still fails the run rather than parking when no eligible same-run crash retry remains, because an approved Review park would let Push ship a half-finished, unreviewed fix; parking Review cuts as well is left to a separate follow-up.
Document and Lint are likewise bounded by [`agent_timeout`](/no-mistakes/reference/global-config/#agent_timeout) and may use an eligible [`agent_crash_retries`](/no-mistakes/reference/global-config/#agent_crash_retries) retry. Rebase conflict repair, PR drafting, and CI auto-fix retain their normal agent-error handling instead of remaining active until you abort: most mutation steps fail, PR drafting continues with deterministic fallback content, and CI auto-fix parks for a user decision as described in the [CI step reference](/no-mistakes/reference/pipeline-steps/#ci).

Start by reading the active run and the step log:

```sh
no-mistakes axi status
no-mistakes axi logs --step <step> --full
```

See the [`axi status` reference](/no-mistakes/reference/cli/#no-mistakes-axi-status) for active-step timing, activity, PID, and round fields.
The step log records native subprocess start, exit, and retry lines plus markers for automatic and user-triggered fix rounds.
If the step is parked at a gate, use `no-mistakes axi respond` instead of waiting.
If the run is genuinely stuck and you want to discard it, use `no-mistakes axi abort`.
Start a new run only after abort confirms the terminal state; see the [abort command contract](/no-mistakes/reference/cli/#no-mistakes-axi-abort).

## Worktree won't clean up

Symptom: `~/.no-mistakes/worktrees/<repoID>/<runID>/` - or `<root>/<runID>` when the repository has a [configured worktree root](/no-mistakes/reference/global-config/#worktree_roots) - sticks around after a run ends.

The daemon's [retention rules](/no-mistakes/concepts/daemon/#what-it-does) and [crash-recovery checks](/no-mistakes/concepts/daemon/#crash-recovery) can deliberately keep a worktree after a run ends. Inspect retained work before considering removal; for a protected-path refusal, follow the [resolution guidance](/no-mistakes/reference/repo-config/#protected_paths). Only remove a leftover after deciding its contents can be discarded:

```sh
# From inside the repo the worktree belongs to:
git worktree list
git worktree remove --force <path>
```

Otherwise, eligible orphan worktrees are cleaned on the next startup, subject to those same retention rules:

```sh
no-mistakes daemon stop
no-mistakes daemon start
```

## Reset everything

When state is genuinely wedged:

```sh
no-mistakes daemon stop --force
rm -rf ~/.no-mistakes/worktrees ~/.no-mistakes/servers ~/.no-mistakes/socket ~/.no-mistakes/daemon.pid ~/.no-mistakes/daemon.lock
no-mistakes daemon start
```

If [`worktree_roots`](/no-mistakes/reference/global-config/#worktree_roots) places a repository's runs outside `NM_HOME`, delete the leftover `<root>/<run id>` directories there as well - only those; the root is your own directory and holds nothing else of no-mistakes'.

This keeps your gate repos, database, and config but clears transient state. For a full wipe, see the [Uninstall section](/no-mistakes/start-here/installation/#uninstall).
Wedged state often means a run is stuck `pending` or `running`, so `daemon stop` refuses without `--force`; only force through once you've confirmed it's fine for the listed runs to fail.

## Still stuck

- Check `~/.no-mistakes/logs/daemon.log` at `log_level: debug`
- File an issue: <https://github.com/kunchenguid/no-mistakes/issues>
- Discord: <https://discord.gg/Wsy2NpnZDu>
