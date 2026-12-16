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

<h3 align="center">Fini le code bâclé. Ouvrez des PR propres.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <strong><a href="README.fr.md">Français</a></strong> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Démonstration de no-mistakes" width="800" />
</p>

## Installation

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix et code source](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Puis, dans votre dépôt :

Placez-vous d’abord sur votre branche de travail contenant les commits à vérifier. Remplacez `my-branch` par son nom et restez sur cette branche pour les trois commandes.

```sh
no-mistakes init                    # une fois par dépôt
git push no-mistakes my-branch      # au lieu de git push origin
no-mistakes                         # suivre le déroulement et décider quoi faire des constats
```

Ou laissez votre agent tout faire :

```text
Installe no-mistakes depuis https://github.com/kunchenguid/no-mistakes,
exécute `no-mistakes init` dans ce dépôt,
puis valide ma branche actuelle avec /no-mistakes.
```

## Ce que vous y gagnez

Poussez vers `no-mistakes` plutôt que vers `origin`.
Votre branche est relue, testée, documentée et analysée par le linter dans son propre arbre de travail. Elle ne donne lieu à une pull request propre qu’une fois tous les contrôles passés.

Compatible avec Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot et Antigravity, ainsi qu’avec Cursor ou Devin via `acpx`.

- **Votre travail reste en place** : le pipeline s’exécute dans un arbre de travail distinct. Vous pouvez continuer à coder.
- **Les corrections sûres sont automatiques** : si quelque chose touche à votre intention, le pipeline attend que vous décidiez de l’approuver, de le corriger ou de l’ignorer.
- **La pull request est créée et suivie** : le pipeline pousse la branche, ouvre la PR, surveille la CI et corrige les échecs.
- **Rien ne part à moitié vérifié** : les changements n’arrivent au dépôt distant qu’une fois tous les contrôles locaux passés.

## Ce à quoi il accède

Le pipeline s’exécute sur votre ordinateur, avec votre propre agent de développement et son quota.
Les versions publiées envoient des statistiques d’utilisation anonymes, jamais vos instructions, vos diffs ni vos arguments de commande. `NO_MISTAKES_TELEMETRY=0` désactive ces envois.

Si le daemon est déjà en cours d’exécution, appliquez le réglage puis redémarrez-le comme indiqué dans les [instructions de télémétrie propres à chaque plateforme](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## Fonctionnement

```
        votre branche
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ arbre de travail jetable — travail préservé    │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  tous les contrôles passent
            ▼
        PR propre, ouverte pour vous
```

Une correction de CI n’est publiée que si elle s’appuie sur la version que vous avez déjà relue. Sinon, elle est de nouveau soumise à une revue.
[Le pipeline en détail](https://kunchenguid.github.io/no-mistakes/)

## Trois façons de le lancer

- **`git push no-mistakes`** : envoie au contrôle une branche qui contient les commits à vérifier.
- **`no-mistakes`** : une interface dans le terminal vous accompagne de vos modifications à l’envoi de la branche. `no-mistakes -y` le fait sans vous poser de questions.
- **`/no-mistakes <task>`** : votre agent de développement fait le travail, puis lance la validation. `no-mistakes init` installe la compétence.

Pour un fork, laissez `origin` pointer vers le dépôt parent et exécutez `no-mistakes init --fork-url <your-fork-url>`.

## Contribuer

[CONTRIBUTING.md](CONTRIBUTING.md) décrit le processus. Le `Makefile` répertorie toutes les cibles.

Le [guide détaillé](docs/readme-details.md) contient la sortie de l’initialisation, les choix d’approbation, les règles de correction de la CI et les commandes de développement.

## Historique des étoiles

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Graphique de l’historique des étoiles" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
