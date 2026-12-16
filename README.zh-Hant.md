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

<h3 align="center">擋下粗製濫造的程式碼，開出乾淨的 PR。</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <strong><a href="README.zh-Hant.md">繁體中文</a></strong></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="no-mistakes 示範" width="800" />
</p>

## 安裝

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows、Go、Nix 與原始碼安裝](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

接著，在你的儲存庫中執行：

先切換到已提交變更的工作分支。將下方的 `my-branch` 換成該分支的名稱，並在同一分支上執行這三個指令。

```sh
no-mistakes init                    # 每個儲存庫只需執行一次
git push no-mistakes my-branch      # 取代 git push origin
no-mistakes                         # 查看進度，決定如何處理發現的問題
```

也可以全部交給你的代理程式：

```text
從 https://github.com/kunchenguid/no-mistakes 安裝 no-mistakes，
在這個儲存庫執行 `no-mistakes init`，
接著用 /no-mistakes 驗證我目前的分支。
```

## 你能獲得什麼

將分支推送到 `no-mistakes`，而不是 `origin`。
你的分支會在獨立的工作樹中接受審查、測試、文件更新與 lint 檢查。全部通過後，才會開出乾淨的提取請求。

支援 Claude Code、Codex、Grok、Rovo Dev、OpenCode、Pi、Copilot 和 Antigravity，也能透過 `acpx` 使用 Cursor 或 Devin。

- **手邊的工作不受影響**：流程在獨立的工作樹中執行，你可以繼續寫程式。
- **安全的修正會自動套用**：凡是涉及你原本意圖的變更，都會等你決定核准、修正或略過。
- **自動建立並追蹤提取請求**：流程會推送分支、開啟 PR、追蹤 CI，並修正失敗項目。
- **驗證完成才會送出**：所有本機檢查通過後，變更才會送到遠端。

## 它會用到什麼

流程在你的電腦上執行，使用你自己的程式開發代理程式及其用量額度。
發行版本會傳送匿名使用次數統計，不會傳送提示詞、差異或指令引數。設定 `NO_MISTAKES_TELEMETRY=0` 即可關閉。

如果背景服務已在執行，請依照[各平台的遙測設定說明](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry)套用設定並重新啟動背景服務。

## 運作方式

```
        你的分支
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ 暫時工作樹 — 手邊的工作不受影響                │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  所有檢查通過
            ▼
        自動開啟乾淨的 PR
```

CI 修正只有在以你已審查的版本為基礎時才會發布；否則必須重新審查。
[完整的流程說明](https://kunchenguid.github.io/no-mistakes/)

## 三種啟動方式

- **`git push no-mistakes`**：將已提交變更的分支推送到驗證關卡。
- **`no-mistakes`**：終端機介面會引導你從本機變更一路到推送分支。`no-mistakes -y` 會略過詢問並直接執行。
- **`/no-mistakes <task>`**：程式開發代理程式完成工作後會執行驗證關卡。`no-mistakes init` 會安裝這項技能。

如果使用 fork，請讓 `origin` 繼續指向上游儲存庫，並執行 `no-mistakes init --fork-url <your-fork-url>`。

## 參與貢獻

[CONTRIBUTING.md](CONTRIBUTING.md) 說明貢獻流程，`Makefile` 列出所有目標。

[詳細操作指南](docs/readme-details.md)包含初始設定輸出、核准選項、CI 修正規則及開發指令。

## 星星歷史

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="星星歷史圖表" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
