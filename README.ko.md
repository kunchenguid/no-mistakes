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

<h3 align="center">엉성한 코드는 걸러내고, 깔끔한 PR을 여세요.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <strong><a href="README.ko.md">한국어</a></strong><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="no-mistakes 데모" width="800" />
</p>

## 설치

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix 및 소스 코드](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

그다음 저장소에서 다음을 실행하세요.

먼저 변경 사항을 커밋한 작업 브랜치로 전환하세요. 아래의 `my-branch`를 그 브랜치 이름으로 바꾸고, 세 명령을 모두 같은 브랜치에서 실행하세요.

```sh
no-mistakes init                    # 저장소당 한 번
git push no-mistakes my-branch      # git push origin 대신 실행
no-mistakes                         # 진행 상황을 보고 발견 사항의 처리 방법을 결정
```

또는 에이전트에게 전부 맡기세요.

```text
다음 주소에서 no-mistakes를 설치해 주세요: https://github.com/kunchenguid/no-mistakes
그다음 이 저장소에서 `no-mistakes init`을 실행한 뒤
/no-mistakes로 현재 브랜치를 검증해 주세요.
```

## 주요 기능

`origin` 대신 `no-mistakes`에 푸시하세요.
브랜치는 별도의 작업 트리에서 리뷰, 테스트, 문서화, 린트 검사를 거칩니다. 모든 검사를 통과한 뒤에야 깔끔한 풀 리퀘스트가 됩니다.

Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot, Antigravity와 함께 사용할 수 있으며, `acpx`를 통해 Cursor나 Devin도 지원합니다.

- **하던 작업은 그대로**: 파이프라인은 별도의 작업 트리에서 실행되므로 코딩을 계속할 수 있습니다.
- **안전한 수정은 자동으로**: 작업 의도에 영향을 주는 사항은 승인, 수정 또는 건너뛰기를 선택할 때까지 기다립니다.
- **풀 리퀘스트 작성부터 모니터링까지**: 브랜치를 푸시하고 PR을 연 다음 CI를 지켜보고 실패를 수정합니다.
- **검증이 끝난 변경만 전송**: 모든 로컬 검사가 통과한 뒤에만 변경 사항이 원격 저장소에 도달합니다.

## 사용하는 리소스와 데이터

파이프라인은 내 컴퓨터에서 내 코딩 에이전트와 그 사용량 한도를 사용해 실행됩니다.
릴리스 빌드는 익명의 사용 횟수를 전송하지만 프롬프트, diff, 명령 인수는 보내지 않습니다. `NO_MISTAKES_TELEMETRY=0`으로 전송을 끌 수 있습니다.

데몬이 이미 실행 중이라면 [플랫폼별 텔레메트리 설정 안내](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry)에 따라 설정을 적용하고 데몬을 재시작하세요.

## 작동 방식

```
        작업 브랜치
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ 임시 작업 트리 — 하던 작업은 그대로            │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  모든 검사 통과
            ▼
        깔끔한 PR을 대신 생성
```

CI 수정은 이미 리뷰한 버전을 기반으로 할 때만 게시됩니다. 그렇지 않으면 다시 리뷰를 거칩니다.
[파이프라인 전체 설명](https://kunchenguid.github.io/no-mistakes/)

## 시작하는 세 가지 방법

- **`git push no-mistakes`**: 커밋한 브랜치를 검증 게이트에 푸시합니다.
- **`no-mistakes`**: 터미널 화면에서 변경 사항이 있는 상태부터 브랜치 푸시까지 안내합니다. `no-mistakes -y`는 묻지 않고 진행합니다.
- **`/no-mistakes <task>`**: 코딩 에이전트가 작업을 마친 뒤 검증 게이트를 실행합니다. `no-mistakes init`이 스킬을 설치합니다.

포크를 쓰는 경우 `origin`은 상위 저장소를 가리키게 둔 채 `no-mistakes init --fork-url <your-fork-url>`을 실행하세요.

## 기여하기

[CONTRIBUTING.md](CONTRIBUTING.md)에서 작업 흐름을 확인할 수 있으며, `Makefile`에 모든 타깃이 나와 있습니다.

초기 설정 출력, 승인 선택지, CI 수정 규칙, 개발 명령은 [자세한 안내](docs/readme-details.md)를 참고하세요.

## 스타 추이

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="스타 추이 그래프" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
