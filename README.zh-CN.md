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

<h3 align="center">干掉所有 slop，开出干净的 PR。</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <strong><a href="README.zh-CN.md">简体中文</a></strong> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="no-mistakes 演示" width="800" />
</p>

## 安装

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows、Go、Nix 和源码安装](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

然后，在你的仓库里运行：

先切换到已经提交改动的工作分支。把下面的 `my-branch` 换成该分支的名称，并在同一分支上执行这三条命令。

```sh
no-mistakes init                    # 每个仓库只需运行一次
git push no-mistakes my-branch      # 代替 git push origin
no-mistakes                         # 查看进度，并决定如何处理发现的问题
```

也可以全部交给你的智能体：

```text
从 https://github.com/kunchenguid/no-mistakes 安装 no-mistakes，
在这个仓库里运行 `no-mistakes init`，
然后用 /no-mistakes 验证我当前的分支。
```

## 你能获得什么

把分支推送到 `no-mistakes`，而不是 `origin`。
你的分支会在独立的工作树里接受审查、测试、文档更新和 lint 检查。全部通过后，才会开出一个干净的拉取请求。

支持 Claude Code、Codex、Grok、Rovo Dev、OpenCode、Pi、Copilot 和 Antigravity，也可通过 `acpx` 使用 Cursor 或 Devin。

- **手头的工作不受影响**：流水线在独立的工作树里运行，你可以继续写代码。
- **安全的修复会自动应用**：凡是涉及你原本意图的改动，都会等你决定批准、修复或跳过。
- **自动创建并跟踪拉取请求**：流水线推送分支、打开 PR、跟踪 CI，并修复失败。
- **没验证完就不会推送**：所有本地检查都通过后，改动才会发往远端。

## 它会用到什么

流水线在你的电脑上运行，使用你自己的编程智能体及其额度。
发布版本会发送匿名使用次数统计，不会发送提示词、差异或命令参数。设置 `NO_MISTAKES_TELEMETRY=0` 即可关闭。

如果守护进程已在运行，请按[各平台的遥测设置说明](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry)应用设置并重启守护进程。

## 工作原理

```
        你的分支
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ 临时工作树 — 手头的工作不受影响                │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  所有检查通过
            ▼
        自动打开干净的 PR
```

CI 修复只有基于你已经审查过的版本才会发布；否则必须重新审查。
[完整的流水线说明](https://kunchenguid.github.io/no-mistakes/)

## 三种启动方式

- **`git push no-mistakes`**：将已提交改动的分支推送到验证网关。
- **`no-mistakes`**：终端界面会引导你从本地改动走到推送分支。`no-mistakes -y` 会不经询问直接执行。
- **`/no-mistakes <task>`**：编程智能体完成任务后运行验证网关。`no-mistakes init` 会安装这个技能。

如果使用 fork，请保持 `origin` 指向父仓库，并运行 `no-mistakes init --fork-url <your-fork-url>`。

## 参与贡献

[CONTRIBUTING.md](CONTRIBUTING.md) 介绍贡献流程，`Makefile` 列出了所有目标。

[详细操作指南](docs/readme-details.zh-CN.md)包含初始化输出、审批选项、CI 修复规则和开发命令。

## Star 历史

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Star 历史图表" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
