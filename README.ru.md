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

<h3 align="center">Без небрежного кода. Только чистые PR.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <strong><a href="README.ru.md">Русский</a></strong> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Демонстрация no-mistakes" width="800" />
</p>

## Установка

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix и сборка из исходников](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Затем в своём репозитории выполните:

Сначала переключитесь на рабочую ветку, в которой уже созданы коммиты с вашими изменениями. Вместо `my-branch` укажите имя этой ветки и выполните все три команды, не переключаясь на другую.

```sh
no-mistakes init                    # один раз на репозиторий
git push no-mistakes my-branch      # вместо git push origin
no-mistakes                         # следите за ходом работы и решайте, что делать с замечаниями
```

Или поручите всё агенту:

```text
Установи no-mistakes из https://github.com/kunchenguid/no-mistakes,
выполни `no-mistakes init` в этом репозитории,
затем проверь мою текущую ветку через /no-mistakes.
```

## Что вы получаете

Отправляйте изменения в `no-mistakes` вместо `origin`.
Ветка проходит ревью, тесты, обновление документации и линтинг в отдельном рабочем дереве. Только после всех проверок из неё получается чистый пул-реквест.

Работает с Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot и Antigravity, а через `acpx` — с Cursor или Devin.

- **Текущая работа остаётся на месте**: конвейер работает в отдельном рабочем дереве, и вы можете продолжать писать код.
- **Безопасные исправления применяются автоматически**: если что-то затрагивает ваш замысел, конвейер ждёт, пока вы одобрите, исправите или пропустите это.
- **Пул-реквест создаётся и отслеживается**: конвейер отправляет ветку, открывает PR, следит за CI и исправляет сбои.
- **Недопроверенные изменения не отправляются**: изменения попадают в удалённый репозиторий только после прохождения всех локальных проверок.

## Какие ресурсы и данные используются

Конвейер работает на вашем компьютере с вашим агентом для программирования и расходует его лимит.
Релизные сборки отправляют анонимные счётчики использования, но не отправляют промпты, диффы или аргументы команд. Это можно отключить через `NO_MISTAKES_TELEMETRY=0`.

Если демон уже запущен, примените настройку и перезапустите его по [инструкции по телеметрии для вашей платформы](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## Как это работает

```
        ваша ветка
            │  git push no-mistakes
            ▼
   ┌─────────────────────────────────────────────────┐
   │ временное рабочее дерево — ваша работа на месте │
   │ review → test → docs → lint → push → PR → CI    │
   └─────────────────────────────────────────────────┘
            │  все проверки пройдены
            ▼
        чистый PR открыт за вас
```

Исправление CI публикуется только тогда, когда оно основано на уже проверенной вами версии. Иначе оно проходит ревью заново.
[Полное описание конвейера](https://kunchenguid.github.io/no-mistakes/)

## Три способа запуска

- **`git push no-mistakes`** — отправляет ветку с коммитами на проверку.
- **`no-mistakes`** — интерфейс в терминале проводит вас от изменений до отправки ветки. `no-mistakes -y` делает это без вопросов.
- **`/no-mistakes <task>`** — агент для программирования выполняет задачу, затем запускает проверку. `no-mistakes init` устанавливает навык.

При работе с форком оставьте `origin` направленным на родительский репозиторий и выполните `no-mistakes init --fork-url <your-fork-url>`.

## Как внести вклад

Порядок работы описан в [CONTRIBUTING.md](CONTRIBUTING.md), а все цели перечислены в `Makefile`.

В [подробном руководстве](docs/readme-details.md) приведены вывод настройки, варианты одобрения, правила исправления сбоев CI и команды разработки.

## История звёзд

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="График истории звёзд" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
