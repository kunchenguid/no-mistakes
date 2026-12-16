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

<h3 align="center">Chega de código feito de qualquer jeito. Abra PRs limpos.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<strong><a href="README.pt-BR.md">Português (Brasil)</a></strong> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Demonstração do no-mistakes" width="800" />
</p>

## Instalação

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix e código-fonte](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Depois, no seu repositório:

Primeiro, mude para a branch de trabalho que já contém seus commits. Troque `my-branch` pelo nome dela e fique nessa branch para executar os três comandos.

```sh
no-mistakes init                    # uma vez por repositório
git push no-mistakes my-branch      # em vez de git push origin
no-mistakes                         # acompanhe a execução e decida o que fazer com os apontamentos
```

Ou deixe seu agente fazer tudo:

```text
Instale o no-mistakes a partir de https://github.com/kunchenguid/no-mistakes,
execute `no-mistakes init` neste repositório
e valide minha branch atual com /no-mistakes.
```

## O que você ganha

Envie suas alterações para `no-mistakes`, em vez de `origin`.
Sua branch passa por revisão, testes, documentação e lint em uma árvore de trabalho própria. Só se torna um pull request limpo quando todas as verificações passam.

Funciona com Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot e Antigravity, além de Cursor ou Devin via `acpx`.

- **Seu trabalho fica como está**: o pipeline roda em uma árvore de trabalho separada para você continuar programando.
- **As correções seguras são aplicadas automaticamente**: se algo afetar sua intenção, o pipeline espera você aprovar, corrigir ou pular.
- **O pull request é criado e acompanhado**: o pipeline envia a branch, abre o PR, monitora a CI e corrige falhas.
- **Nada sai sem ser validado por inteiro**: as mudanças só chegam ao remoto depois que todas as verificações locais passam.

## O que ele acessa

O pipeline roda no seu computador, usando seu próprio agente de programação e a cota dele.
As versões publicadas enviam contagens de uso anônimas, nunca prompts, diffs ou argumentos de comandos. `NO_MISTAKES_TELEMETRY=0` desativa esse envio.

Se o daemon já estiver em execução, aplique a configuração e reinicie-o conforme as [instruções de telemetria da sua plataforma](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## Como funciona

```
        sua branch
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ árvore descartável — seu trabalho fica intacto │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  todas as verificações passaram
            ▼
        PR limpo, aberto para você
```

Uma correção da CI só é publicada quando parte da versão que você já revisou. Caso contrário, ela passa pela revisão de novo.
[O pipeline completo](https://kunchenguid.github.io/no-mistakes/)

## Três maneiras de iniciar

- **`git push no-mistakes`**: envia uma branch com commits para a etapa de validação.
- **`no-mistakes`**: uma interface de terminal orienta você desde as alterações até o envio da branch. `no-mistakes -y` faz isso sem perguntar.
- **`/no-mistakes <task>`**: seu agente de programação faz a tarefa e depois roda a validação. `no-mistakes init` instala a skill.

Para um fork, mantenha `origin` apontando para o repositório original e execute `no-mistakes init --fork-url <your-fork-url>`.

## Como contribuir

[CONTRIBUTING.md](CONTRIBUTING.md) descreve o fluxo de trabalho e o `Makefile` lista todos os alvos.

O [guia detalhado](docs/readme-details.md) cobre a saída da configuração, as opções de aprovação, as regras para correções da CI e os comandos de desenvolvimento.

## Histórico de estrelas

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Gráfico do histórico de estrelas" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
