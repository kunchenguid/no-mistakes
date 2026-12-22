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

<h3 align="center">Schluss mit KI-Pfusch. Erstelle saubere PRs.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <strong><a href="README.de.md">Deutsch</a></strong> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Demo von no-mistakes" width="800" />
</p>

## Installation

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix und Quellcode](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Führe dann in deinem Repository Folgendes aus:

Wechsle zuerst zu deinem Feature-Branch mit den bereits erstellten Commits. Ersetze unten `my-branch` durch seinen Namen und bleibe für alle drei Befehle auf diesem Branch.

```sh
no-mistakes init                    # einmal pro Repository
git push no-mistakes my-branch      # statt git push origin
no-mistakes                         # Fortschritt verfolgen und über Befunde entscheiden
```

Oder lass deinen Agenten alles erledigen:

```text
Installiere no-mistakes von https://github.com/kunchenguid/no-mistakes,
führe `no-mistakes init` in diesem Repository aus
und prüfe dann meinen aktuellen Branch mit /no-mistakes.
```

## Was du bekommst

Pushe zu `no-mistakes` statt zu `origin`.
Dein Branch wird in einem eigenen Worktree geprüft, getestet, dokumentiert und gelintet. Erst wenn alle Prüfungen bestanden sind, entsteht daraus ein sauberer Pull Request.

Funktioniert mit Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot und Antigravity sowie über `acpx` mit Cursor oder Devin.

- **Deine Arbeit bleibt unangetastet** – die Pipeline läuft in einem separaten Worktree, damit du weiterarbeiten kannst.
- **Sichere Korrekturen erfolgen automatisch** – bei allem, was deine Absicht berührt, entscheidest du: freigeben, beheben oder überspringen.
- **Der Pull Request wird erstellt und überwacht** – die Pipeline pusht den Branch, öffnet den PR, verfolgt die CI und behebt Fehler.
- **Nichts Halbgeprüftes geht raus** – Änderungen erreichen das Remote erst, wenn alle lokalen Prüfungen grün sind.

## Worauf es zugreift

Die Pipeline läuft auf deinem Computer, mit deinem eigenen Coding-Agenten und dessen Kontingent.
Release-Builds senden anonyme Nutzungszahlen, niemals Prompts, Diffs oder Befehlsargumente. Mit `NO_MISTAKES_TELEMETRY=0` schaltest du das ab.

Wenn der Daemon bereits läuft, übernimm die Einstellung und starte ihn neu, wie in der [Telemetrie-Anleitung für dein Betriebssystem](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry) beschrieben.

## So funktioniert es

```
        dein Branch
            │  git push no-mistakes
            ▼
   ┌──────────────────────────────────────────────────┐
   │ temporärer Worktree — deine Arbeit bleibt intakt │
   │ review → test → docs → lint → push → PR → CI     │
   └──────────────────────────────────────────────────┘
            │  alle Prüfungen grün
            ▼
        sauberer PR, für dich geöffnet
```

Eine CI-Korrektur wird nur veröffentlicht, wenn sie auf der bereits von dir geprüften Version aufbaut. Andernfalls wird sie erneut geprüft.
[Die vollständige Pipeline](https://kunchenguid.github.io/no-mistakes/)

## Drei Möglichkeiten zum Starten

- **`git push no-mistakes`** – pusht einen Branch mit Commits zum Gate.
- **`no-mistakes`** – eine Terminaloberfläche führt dich von deinen Änderungen bis zum gepushten Branch. `no-mistakes -y` erledigt das ohne Rückfragen.
- **`/no-mistakes <task>`** – dein Coding-Agent erledigt die Aufgabe und startet dann das Gate. `no-mistakes init` installiert den Skill.

Bei einem Fork lässt du `origin` auf das übergeordnete Repository zeigen und führst `no-mistakes init --fork-url <your-fork-url>` aus.

## Mitwirken

[CONTRIBUTING.md](CONTRIBUTING.md) beschreibt den Ablauf. Das `Makefile` listet alle Ziele auf.

Die [ausführliche Anleitung](docs/readme-details.md) erklärt die Ausgabe beim Einrichten, Freigabeoptionen, Regeln für CI-Korrekturen und Entwicklungsbefehle.

## Verlauf der GitHub-Sterne

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Diagramm zum Verlauf der GitHub-Sterne" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
