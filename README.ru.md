# helm-menu

[English](README.md) | [Українська](README.uk.md) | **Русский**

<p align="center">
  <a href="https://github.com/extoor/helm-menu/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/extoor/helm-menu/actions/workflows/images.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/images.yml/badge.svg?branch=main" alt="Docker images"></a>
  <a href="https://github.com/extoor/helm-menu/pkgs/container/helm-menu"><img src="https://img.shields.io/badge/ghcr.io-extoor%2Fhelm--menu-2496ed?logo=docker&logoColor=white" alt="ghcr.io/extoor/helm-menu"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License: MIT"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/extoor/helm-menu?logo=go" alt="Go">
</p>

Терминальный интерфейс (в стиле btop / lazygit) для **установки и обновления Helm-релизов, описанных в Git-репозитории**,
и те же данные в виде **веб-страницы статуса только для чтения**, которая работает в кластере.

- Каждый `<папка>/helm.yaml` и `<группа>/<папка>/helm.yaml` репозитория — это релиз (группа — папка верхнего уровня
  без `helm.yaml`, например `infra/`, `apps/`). Добавили папку — она появилась в списке, код менять не нужно.
- Для каждого релиза: **установленная** версия чарта, **закреплённая** в `helm.yaml`, **последняя** в репозитории
  чартов (`↑` — есть обновление), запущенные образы и совпадает ли образ приложения с чартом.
- Действие идёт **по этапам**: repo update → предпросмотр (diff) → подтверждение `y` → шаги pre →
  `helm upgrade --install --wait` → шаги post → status, с живой консолью и лог-файлом. До нажатия `y` ничего не применяется.

![helm-menu в терминале](docs/tui.svg)

`helm-menu --serve` показывает релизы, готовность их подов, узлы и их версию K3s в сравнении со stable-каналом K3s.
Страница только читает: ничего не устанавливает.

![страница статуса helm-menu --serve](docs/status-page.svg)

На скриншотах выдуманные данные.

## Установка

К каждому [релизу](https://github.com/extoor/helm-menu/releases) приложены архивы для macOS и Linux (arm64, amd64)
и `SHA256SUMS`:

```bash
v=0.14.0; f=helm-menu_${v}_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz
curl -fLO https://github.com/extoor/helm-menu/releases/download/v$v/$f
curl -fL https://github.com/extoor/helm-menu/releases/download/v$v/SHA256SUMS | grep " $f\$" | shasum -a 256 -c
tar -xzf $f helm-menu && install -m 755 helm-menu ~/bin/helm-menu && rm helm-menu $f
helm-menu --set-root ~/src/<repo>   # один раз
```

У каждого архива есть подпись происхождения сборки (собран workflow этого репозитория из этого тега):
`gh attestation verify $f -R extoor/helm-menu`.

## Запуск TUI

```bash
make build                      # bin/helm-menu (статический, нужен только Go)
bin/helm-menu --root ~/src/<repo>
bin/helm-menu --list            # простая таблица, без TUI, в терминале цветная
bin/helm-menu --list --color=always | less -R
```

Флаги: `--root <dir>`, `--set-root <dir>`, `--logs <dir>`, `--list`, `--color auto|always|never` (для `--list`; `auto`
раскрашивает только терминал и учитывает `NO_COLOR`), `--version`, [флаги журнала](#журнал) и флаги `--serve` ниже.

Клавиши: `↑↓`/`jk` выбор • `enter` действия • `r` обновить версии • `R` `helm repo update` + обновить • `q` выход.
Размер панелей: перетащить границу мышью или `<` `>` ширина, `{` `}` высота деталей, `=` сброс. Размеры
сохраняются между запусками в `~/.config/helm-menu/layout` (записываются при выходе).
Во время запуска: `y` применить / `n` отменить на шаге подтверждения, `ctrl+c` прервать, `enter` назад.
Консоль: колесо мыши, `↑↓`/`jk`, `pgup`/`pgdn`, `ctrl+u`/`ctrl+d`, `g`/`G` начало / конец, `f` следить / не следить.
Мышь захвачена TUI: чтобы выделить текст, держите `Option` (терминалы macOS) или `Shift`; весь вывод есть в лог-файле
(`<repo>/logs/helm-menu/<время>-<ns>-<релиз>.log`).

Во время работы нужны: `helm` с добавленными репозиториями чартов и kubeconfig. Необязательно: плагин
[helm-diff](https://github.com/databus23/helm-diff) для этапа diff; без него этап пропускается.

### Какой репозиторий сканируется

Побеждает первый из вариантов:

| # | Источник | Пример |
|---|---|---|
| 1 | флаг `--root <dir>` | `helm-menu --root ~/src/<repo>` |
| 2 | переменная `HELM_MENU_ROOT` | `export HELM_MENU_ROOT=~/src/<repo>` |
| 3 | файл `~/.config/helm-menu/config` (`root=…`) | `helm-menu --set-root ~/src/<repo>` (один раз) |
| 4 | корень git текущей папки, если в нём есть `<папка>/helm.yaml` или `<группа>/<папка>/helm.yaml` | запуск внутри репозитория |
| 5 | репозиторий, в котором лежит бинарник (`<repo>/tools/helm-menu/bin/helm-menu`) | инструмент подключён сабмодулем |

Откуда взят путь, видно в шапке TUI, в `--list` и `--version`.

## helm.yaml

```yaml
releases:
  - name: velero                  # имя релиза helm             (обязательно)
    namespace: velero             #                               (обязательно)
    chart: vmware-tanzu/velero    # repo/chart или oci://…       (обязательно)
    repo: https://vmware-tanzu.github.io/helm-charts  # URL репозитория чартов; --serve добавит его сам
    version: 11.1.1               # закреплённая версия; пункт "Upgrade → pinned"
    values: [values.yml]          # относительно папки; по умолчанию все values*.y(a)ml в ней
    createNamespace: true         # добавляет --create-namespace
    args: ["--set", "foo=bar"]    # дополнительные аргументы helm upgrade
    wait: true                    # --wait (по умолчанию true)
    timeout: 15m                  # --timeout для --wait (по умолчанию 15m)
    pre:                          # shell-шаги до helm, запускаются в папке (sh -c)
      - name: kustomize
        run: kustomize build . | kubectl apply -f -
        diff: kustomize build . | kubectl diff -f -
    post:                         # shell-шаги после helm
      - name: CronJob
        run: kubectl apply -f cleanup.yml
        diff: kubectl diff -f cleanup.yml
```

Несколько релизов в одной папке — несколько элементов в `releases:`.
Действия: *Upgrade → pinned*, *Upgrade → latest* (после успешного запуска `version:` в `helm.yaml` обновляется — закоммитьте),
*Re-apply values* (оставить установленную версию), *Diff only*. Предпросмотр никогда не останавливает запуск:
`kubectl diff` выходит с кодом 1, когда есть различия; решение принимаете вы на шаге `y` / `n`. `run` выполняется с
`set -o pipefail`.

Шаги `pre` / `post` получают `HELM_MENU_RELEASE`, `HELM_MENU_NAMESPACE`, `HELM_MENU_CHART` и `HELM_MENU_VERSION`
(целевая версия чарта в этом запуске; пусто — версия чарта по умолчанию). Например, CRD, которые Helm не обновляет:

```yaml
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" ${HELM_MENU_VERSION:+--version "$HELM_MENU_VERSION"} | kubectl apply --server-side --force-conflicts -f -
```

**Образ приложения и версия чарта.** Многие values-файлы закрепляют образ приложения (`image.tag`); тогда обновление
чарта не меняет запущенное приложение. В *Details* такой образ помечен ⚠, а меню предлагает
*App image X → Y in values.yml, then upgrade*: поднимает эту одну строку `tag:` до версии приложения из чарта (суффиксы
вроде `-slim` сохраняются, понижения не бывает), показывает diff и обновляет. Если ответить `n` или запуск упадёт,
values-файл восстанавливается.

### Релизы, которые разворачивает Argo CD

Релиз может разворачивать Application [Argo CD](https://argo-cd.readthedocs.io/) вместо `helm upgrade` — например,
чтобы новые образы выкатывал сам Argo CD Image Updater, а chart и шаги `pre` / `post` по-прежнему обновлял helm-menu:

```yaml
releases:
  - name: traefik
    namespace: traefik
    chart: traefik/traefik
    repo: https://traefik.github.io/charts
    version: 43.1.0
    argocd:
      application: argocd-application.yaml   # манифест Application в папке (один источник — Helm chart)
      wait: true                             # ждать Synced + Healthy на новой версии (по умолчанию true)
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" --version "$HELM_MENU_VERSION" | kubectl apply --server-side -f -
```

Версия chart, values (`valuesObject`) и политика синхронизации живут в Application; файлы `values` не используются.
Запуск создаёт закрытую копию манифеста с `targetRevision` целевой версии (рядом с логом запуска), показывает
`kubectl diff --server-side`, после `y` применяет её через `kubectl apply --server-side --field-manager=helm-menu`
(поля, которыми владеют другие, например параметры helm от Image Updater, остаются) и ждёт, пока Argo CD покажет эту
версию, `Synced` и `Healthy` (`timeout`, по умолчанию 15m; без `syncPolicy.automated` ожидание пропускается). После
успешного запуска обновляются и `version:` в `helm.yaml`, и `targetRevision` в манифесте: закоммитьте их. Список
показывает состояние Application: установленную версию, `deployed` при Synced и Healthy, иначе
`argocd <sync>/<health>`, его образы и нагрузки. `--serve` нужен доступ на чтение к `applications.argoproj.io`
(в ClusterRole chart он есть).

## Страница статуса (`--serve`)

```bash
helm-menu --serve :8080 --root ~/src/<repo>
# или читать helm.yaml прямо из репозитория Forgejo / Gitea, без клона:
HELM_MENU_FORGEJO_TOKEN=<token> helm-menu --serve :8080 \
  --forgejo https://git.example.org --forgejo-repo org/infra --forgejo-ref main
```

| Путь | |
|---|---|
| `/` | страница (сама перезагружается раз в `--refresh`, так же часто, как собираются данные) |
| `/api/status` | те же данные в JSON (только столбцы и заметки страницы: без `args`, шагов `pre` / `post` и путей) |
| `/healthz` | liveness / readiness |

| Флаг | По умолчанию | |
|---|---|---|
| `--refresh` | `1m` | перечитать репозиторий и кластер |
| `--latest-every` | `30m` | узнать последние версии чартов и stable-канал K3s (сеть) |
| `--access-log` | `true` | строка на каждый запрос в формате Apache Combined в stdout (`/healthz` не пишется) |
| `--trust-proxy` | `false` | адрес клиента из последней записи `X-Forwarded-For`; только за прокси (Traefik) |
| `--forgejo` | | базовый URL Forgejo / Gitea; токен (scope `read:repository`) в `HELM_MENU_FORGEJO_TOKEN` |
| `--forgejo-repo` | | `owner/name` |
| `--forgejo-ref` | `main` | ветка, тег или коммит |
| `--forgejo-path` | | папка внутри репозитория, где лежат папки релизов |
| `--forgejo-dir` | `$TMPDIR/helm-menu-forgejo` | куда сохраняются скачанные `helm.yaml` |

С `--forgejo` скачиваются только файлы `helm.yaml` и манифест Application Argo CD, указанный релизом в
`argocd.application`. Values-файлы видны только по именам, их содержимое не скачивается. Файлы скачиваются, только когда
ветка переходит на новый коммит. Если API недоступен, страница держит последнюю копию и показывает ошибку.
Репозитории чартов берутся из поля `repo:` каждого релиза (`helm repo add --force-update`).

### В кластере

Образ `ghcr.io/extoor/helm-menu` (linux/amd64 + linux/arm64) содержит `helm-menu`, `helm` и `kubectl` на
`distroless/static:nonroot`. Чарт в [deploy/helm/helm-menu](deploy/helm/helm-menu):

- читает репозиторий через API Forgejo (`forgejo.*`) или, для любого Git-сервера, через git-sync (`git.*`);
- ClusterRole только для чтения: `get` / `list` на Secrets (в них Helm хранит релизы), PVC, узлы и workloads;
- rootless (UID 65532), корневая ФС только для чтения, все capabilities сброшены, Pod Security `restricted`;
- ничего не пишется на диск узла: `/tmp` и клон git-sync — `emptyDir` с `medium: Memory` и лимитом размера;
- по желанию Traefik `IngressRoute` с middlewares (например, список разрешённых IP) и `Certificate` cert-manager.

Деплой через Argo CD. Репозиторий публичный, поэтому реальные значения (хост, Git-репозиторий, имена Secret) и токен
лежат в `deploy/local/`, которая в `.gitignore`:

```bash
mkdir -p deploy/local
cp deploy/argocd/application.yaml deploy/local/argocd-application.yaml   # и вписать реальные значения в valuesObject
(umask 077; cat > deploy/local/forgejo-api-token)                         # вставить токен, затем Ctrl-D

kubectl create namespace status
kubectl label namespace status pod-security.kubernetes.io/enforce=restricted
kubectl -n status create secret generic forgejo-api-token --from-file=token=deploy/local/forgejo-api-token
kubectl apply -f deploy/local/argocd-application.yaml
kubectl apply -f deploy/argocd/image-updater.yaml
```

[deploy/argocd/application.yaml](deploy/argocd/application.yaml) — пример с заглушками;
[deploy/argocd/image-updater.yaml](deploy/argocd/image-updater.yaml) заставляет Argo CD Image Updater следить за
digest тега `latest` (запись через API Argo CD, в Git ничего не пишется).

### Безопасность

- Страница только читает. Единственный скрипт показывает время в часовом поясе браузера; `Content-Security-Policy`
  разрешает ровно его по хешу SHA-256 и больше ничего (ни других встроенных или внешних скриптов, ни `eval`). Без
  скриптов время остаётся в поясе сервера. Запрет встраивания во фреймы, `nosniff`, `no-referrer`, `no-store`; только
  `GET` / `HEAD`; таймауты сервера и лимит размера заголовков.
- **Держите её за списком разрешённых IP.** На ней видны имена релизов, версии, образы, узлы и тексты ошибок.
- **RBAC читает все Secret.** Helm хранит релизы в Secret, а RBAC Kubernetes не умеет ограничить `list` типом Secret,
  поэтому у ClusterRole есть `get` / `list` на все Secret. Кто захватит под, сможет их прочитать: поэтому под
  максимально закрыт (rootless, корневая ФС только для чтения, без capabilities, образ distroless, NetworkPolicy
  включена по умолчанию: входящие только от Traefik; исходящие только на DNS, HTTPS, сервер API и порт источника Git.
  Последние два сузить до их адресов: `networkPolicy.apiServer.cidrs` и `networkPolicy.git.to`).
- **Токен Forgejo:** создайте его для отдельного пользователя, который может читать только этот репозиторий, со
  scope только `read:repository`. Values-файлы никогда не скачиваются, только `helm.yaml`.
- Имена и пароли в URL (`https://user:pass@charts.example.org`) заменяются на `redacted` во всех ошибках на странице,
  в `/api/status` и в журнале; значения `--set*`, `--password`, `--username` и `--token` в записанной команде
  пишутся как `***`. Токен Forgejo передаётся заголовком и в журнал не попадает.
- Загрузки в образе (helm, kubectl) сверяются с закреплёнными SHA-256; CI запускает `govulncheck`, gitleaks по всей
  истории, а Dependabot обновляет actions, модули и базовые образы.

## Журнал

Журнал структурированный (`log/slog`): одна запись на событие, уровень задаётся для каждого компонента:

| Флаг | Переменная | По умолчанию | |
|---|---|---|---|
| `--log-level` | `HELM_MENU_LOG_LEVEL` | `info` | `debug`, `info`, `warn` или `error`, и для компонента: `info,forgejo=debug` |
| `--log-format` | `HELM_MENU_LOG_FORMAT` | `text` | `text` (key=value) или `json` |

| Компонент | `info` | `debug` добавляет |
|---|---|---|
| `main` | запуск TUI | какой репозиторий выбран и откуда |
| `serve` | запуск с настройками, поиск последних версий (сколько, обновлений, время), ошибка сбора, когда появилась (`warn`) и когда ушла | каждый цикл сбора (релизы, узлы, ошибки, время), запрос канала K3s |
| `forgejo` | синхронизация на новый коммит (коммит, файлы, время) | каждый запрос API (путь, статус, байты, время), «без изменений» |
| `helm` | неудачные команды (`warn`) | каждая команда со временем и размером вывода, чарты без найденной последней версии |
| `kubectl` | неудачные команды (`warn`) | каждая команда со временем и размером вывода |
| `http` | ошибки сервера (`warn`), ошибки отрисовки страницы | |

`--serve` и `--list` пишут журнал в stderr (журнал запросов `--serve` остаётся в stdout); TUI занимает терминал,
поэтому пишет в `<logs>/helm-menu.log` (права 0600). В чарте: `log.level` и `log.format`.

```bash
helm-menu --serve :8080 --log-level info,forgejo=debug,helm=debug --log-format json
```

## Сборка

Нужен только Go ≥ 1.27. Сборка статическая (`CGO_ENABLED=0`, `-trimpath`, без отладочной информации).

```bash
make build    # bin/helm-menu для этой машины
make dist     # dist/helm-menu-{darwin,linux}-{arm64,amd64}
make install  # go install в $GOBIN
make test vet
```

Архивы релизов собирает только GitHub Actions с GoReleaser ([release.yml](.github/workflows/release.yml),
[.goreleaser.yaml](.goreleaser.yaml)) по тегу `vX.Y.Z`; `goreleaser release --snapshot --clean` — локальный пробный прогон.
Образы контейнеров собирает только GitHub Actions ([images.yml](.github/workflows/images.yml)): `sha-<commit>` и
`latest` из `main`, `X.Y.Z` / `X.Y` из тегов `vX.Y.Z` и еженедельная пересборка ради исправлений в базовом образе.

## Версии

Semver в [VERSION](VERSION), изменения в [CHANGELOG.md](CHANGELOG.md). `helm-menu --version` выводит
`helm-menu 0.12.0 (commit 1a2b3c4, built 2026-12-04)`. Каждое изменение поднимает `VERSION` и добавляет запись в
CHANGELOG; CI проверяет, что они совпадают.

## Лицензия

[MIT](LICENSE)
