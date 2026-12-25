<h1 align="center"><code>git push no-mistakes</code></h1>
<p align="center">
  <a href="https://github.com/kunchenguid/no-mistakes/actions/workflows/release.yml"
    ><img
      alt="Release"
      src="https://img.shields.io/github/actions/workflow/status/kunchenguid/no-mistakes/release.yml?style=flat-square&label=release"
  /></a>
  <a href="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-blue?style=flat-square"
    ><img
      alt="Platform"
      src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-blue?style=flat-square"
  /></a>
  <a href="https://x.com/kunchenguid"
    ><img
      alt="X"
      src="https://img.shields.io/badge/X-@kunchenguid-black?style=flat-square"
  /></a>
  <a href="https://discord.gg/Wsy2NpnZDu"
    ><img
      alt="Discord"
      src="https://img.shields.io/discord/1439901831038763092?style=flat-square&label=discord"
  /></a>
</p>

<p align="center">
  <a href="https://trendshift.io/repositories/27829?utm_source=repository-badge&amp;utm_medium=badge&amp;utm_campaign=badge-repository-27829" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/repositories/27829" alt="kunchenguid%2Fno-mistakes | Trendshift" width="250" height="55"/></a>
</p>

<h3 align="center">Kill all the slop. Raise clean PR.</h3>

<p align="center"><strong><a href="README.md">English</a></strong> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="no-mistakes demo" width="800" />
</p>

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix and source](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Then, in your repository:

First, check out your committed feature branch. Replace `my-branch` below with its name, and stay on that branch for all three commands.

```sh
no-mistakes init                    # once per repository
git push no-mistakes my-branch      # instead of git push origin
no-mistakes                         # watch it, and decide on what it finds
```

Or let your agent do all of it:

```text
Install no-mistakes from https://github.com/kunchenguid/no-mistakes,
run `no-mistakes init` in this repository,
then gate my current branch with /no-mistakes.
```

## What you get

Push to `no-mistakes` instead of `origin`.
Your branch is reviewed, tested, documented and linted in its own worktree, and only when every check passes does it become a clean pull request.

Works with Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot and Antigravity, and with Cursor or Devin through `acpx`.

- **Your work stays put** - the pipeline runs in a separate worktree, so you keep coding.
- **Safe fixes are made for you** - anything that touches what you meant waits for you to approve, fix or skip.
- **The pull request is written and watched** - it pushes, opens the PR, follows CI and repairs failures.
- **Nothing half-checked gets out** - your remote sees the change only after every local check is green.

## What it touches

The pipeline runs on your computer, with your own coding agent and its allowance.
Release builds send anonymous usage counts, never prompts, diffs or command arguments; `NO_MISTAKES_TELEMETRY=0` turns that off.

If the daemon is already running, apply the setting and restart it as described in the [platform-specific telemetry instructions](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## How it works

```
        your branch
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │  disposable worktree — your work stays put     │
   │  review → test → docs → lint → push → PR → CI  │
   └────────────────────────────────────────────────┘
            │  every check green
            ▼
        clean PR, opened for you
```

A CI repair is published only when it builds on the version you already reviewed; otherwise it goes through review again.
[The pipeline in full](https://kunchenguid.github.io/no-mistakes/)

## Three ways to start it

- **`git push no-mistakes`** - push a committed branch to the gate.
- **`no-mistakes`** - a terminal screen that takes you from changes to a pushed branch. `no-mistakes -y` does it without asking.
- **`/no-mistakes <task>`** - your coding agent does the task, then runs the gate. `no-mistakes init` installs the skill.

For a fork, keep `origin` on the parent repository and run `no-mistakes init --fork-url <your-fork-url>`.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) has the workflow, and the `Makefile` lists every target.

Read the [detailed walkthrough](docs/readme-details.md) for setup output, approval choices, CI repair rules and development commands.

## Star history

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
