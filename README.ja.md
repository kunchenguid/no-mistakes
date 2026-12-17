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

<h3 align="center">雑なコードをなくし、きれいな PR を出す。</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <strong><a href="README.ja.md">日本語</a></strong> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="no-mistakes のデモ" width="800" />
</p>

## インストール

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows、Go、Nix、ソースからのインストール](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

続いて、リポジトリで次を実行します。

まず、変更をコミット済みの作業ブランチに切り替えます。以下の `my-branch` をそのブランチ名に置き換え、3 つのコマンドをすべて同じブランチで実行します。

```sh
no-mistakes init                    # リポジトリごとに一度だけ
git push no-mistakes my-branch      # git push origin の代わりに実行
no-mistakes                         # 進行状況を確認し、検出事項への対応を決める
```

エージェントにまとめて頼むこともできます。

```text
https://github.com/kunchenguid/no-mistakes から no-mistakes をインストールし、
このリポジトリで `no-mistakes init` を実行してから、
/no-mistakes で現在のブランチを検証してください。
```

## できること

`origin` ではなく `no-mistakes` にプッシュします。
専用の作業ツリーでブランチのレビュー、テスト、ドキュメント整備、リントが行われます。すべてのチェックに通ってから、きれいなプルリクエストになります。

Claude Code、Codex、Grok、Rovo Dev、OpenCode、Pi、Copilot、Antigravity に対応しています。`acpx` 経由で Cursor や Devin も使えます。

- **作業中の環境はそのまま**：パイプラインは別の作業ツリーで動くので、コーディングを続けられます。
- **安全な修正は自動で適用**：意図に関わる変更は、承認、修正、スキップのいずれかを選ぶまで待機します。
- **プルリクエストの作成から監視まで**：ブランチをプッシュし、PR を開き、CI を監視して失敗を修正します。
- **チェック途中の変更は送らない**：ローカルのチェックがすべて通ってから、リモートに変更を送ります。

## 使用するもの

パイプラインは手元のコンピューター上で、普段使っているコーディングエージェントとその利用枠で動きます。
リリースビルドは匿名の利用回数を送信します。プロンプト、差分、コマンドの引数は送信しません。`NO_MISTAKES_TELEMETRY=0` で送信を無効にできます。

デーモンがすでに動いている場合は、[OS 別のテレメトリー設定手順](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry)に従って設定を反映し、デーモンを再起動してください。

## 仕組み

```
        作業ブランチ
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ 一時作業ツリー — 作業中の環境はそのまま        │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  すべてのチェックに合格
            ▼
        きれいな PR を自動作成
```

CI の修正は、レビュー済みのバージョンを土台にしている場合にだけ公開されます。それ以外は再度レビューされます。
[パイプラインの詳細](https://kunchenguid.github.io/no-mistakes/)

## 起動する 3 つの方法

- **`git push no-mistakes`**：コミット済みのブランチを検証ゲートへプッシュします。
- **`no-mistakes`**：ターミナルの画面が変更からブランチのプッシュまで案内します。`no-mistakes -y` なら確認なしで進みます。
- **`/no-mistakes <task>`**：コーディングエージェントが作業を行い、続いて検証ゲートを実行します。スキルは `no-mistakes init` でインストールされます。

フォークを使う場合は、`origin` を親リポジトリのままにして `no-mistakes init --fork-url <your-fork-url>` を実行します。

## コントリビュート

手順は [CONTRIBUTING.md](CONTRIBUTING.md) に、すべてのターゲットは `Makefile` に記載されています。

セットアップの出力、承認時の選択肢、CI 修正のルール、開発コマンドは[詳しい手順](docs/readme-details.md)を参照してください。

## スターの推移

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="スターの推移グラフ" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
