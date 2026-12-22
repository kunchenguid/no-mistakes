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

<h3 align="center">Fuera el código basura. Abre PR limpios.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <strong><a href="README.es.md">Español</a></strong> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Demostración de no-mistakes" width="800" />
</p>

## Instalación

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix y código fuente](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Después, en tu repositorio:

Primero, cámbiate a la rama de trabajo donde ya hayas hecho commit de tus cambios. Sustituye `my-branch` por su nombre y quédate en esa rama al ejecutar los tres comandos.

```sh
no-mistakes init                    # una vez por repositorio
git push no-mistakes my-branch      # en lugar de git push origin
no-mistakes                         # sigue el progreso y decide qué hacer con los hallazgos
```

O deja que tu agente se ocupe de todo:

```text
Instala no-mistakes desde https://github.com/kunchenguid/no-mistakes,
ejecuta `no-mistakes init` en este repositorio
y valida mi rama actual con /no-mistakes.
```

## Qué obtienes

Envía los cambios a `no-mistakes` en vez de a `origin`.
Tu rama se revisa, prueba, documenta y analiza con un linter en su propio árbol de trabajo. Solo cuando supera todas las comprobaciones se convierte en un pull request limpio.

Funciona con Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot y Antigravity, y con Cursor o Devin a través de `acpx`.

- **Tu trabajo queda intacto**: el proceso se ejecuta en un árbol de trabajo separado para que puedas seguir programando.
- **Las correcciones seguras se aplican por ti**: si algo afecta a lo que querías hacer, el proceso espera a que decidas si lo apruebas, lo corriges o lo omites.
- **El pull request se crea y se supervisa**: el proceso sube la rama, abre el PR, sigue la CI y corrige los fallos.
- **No sale nada a medio comprobar**: los cambios solo llegan al remoto cuando pasan todas las comprobaciones locales.

## A qué accede

El proceso se ejecuta en tu ordenador con tu propio agente de programación y su cuota.
Las versiones publicadas envían recuentos de uso anónimos, nunca instrucciones, diffs ni argumentos de comandos. Para desactivarlo, usa `NO_MISTAKES_TELEMETRY=0`.

Si el daemon ya está en ejecución, aplica el ajuste y reinícialo según las [instrucciones de telemetría para tu plataforma](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## Cómo funciona

```
        tu rama
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ árbol temporal — tu trabajo queda intacto      │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  todas las comprobaciones superadas
            ▼
        PR limpio, abierto para ti
```

Una corrección de CI solo se publica si parte de la versión que ya revisaste. De lo contrario, se vuelve a revisar.
[El proceso completo](https://kunchenguid.github.io/no-mistakes/)

## Tres formas de iniciarlo

- **`git push no-mistakes`**: envía una rama con cambios confirmados a la puerta de validación.
- **`no-mistakes`**: una interfaz de terminal te guía desde tus cambios hasta el envío de la rama. `no-mistakes -y` lo hace sin preguntar.
- **`/no-mistakes <task>`**: tu agente de programación hace la tarea y luego ejecuta la validación. `no-mistakes init` instala la habilidad.

Si trabajas en un fork, deja que `origin` apunte al repositorio original y ejecuta `no-mistakes init --fork-url <your-fork-url>`.

## Cómo contribuir

[CONTRIBUTING.md](CONTRIBUTING.md) explica el flujo de trabajo y el `Makefile` enumera todos los objetivos.

La [guía detallada](docs/readme-details.md) recoge la salida de configuración, las opciones de aprobación, las reglas para corregir la CI y los comandos de desarrollo.

## Historial de estrellas

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Gráfico del historial de estrellas" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
