# helm-menu

[English](README.md) | **Українська** | [Русский](README.ru.md)

<p align="center">
  <a href="https://github.com/extoor/helm-menu/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/extoor/helm-menu/actions/workflows/images.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/images.yml/badge.svg?branch=main" alt="Docker images"></a>
  <a href="https://github.com/extoor/helm-menu/pkgs/container/helm-menu"><img src="https://img.shields.io/badge/ghcr.io-extoor%2Fhelm--menu-2496ed?logo=docker&logoColor=white" alt="ghcr.io/extoor/helm-menu"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License: MIT"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/extoor/helm-menu?logo=go" alt="Go">
</p>

Термінальний інтерфейс (у стилі btop / lazygit) для **встановлення й оновлення Helm-релізів, описаних у Git-репозиторії**,
і ті самі дані у вигляді **вебсторінки статусу лише для читання**, яка працює в кластері.

- Кожен `<тека>/helm.yaml` і `<група>/<тека>/helm.yaml` репозиторію — це реліз (група — тека верхнього рівня
  без `helm.yaml`, наприклад `infra/`, `apps/`). Додали теку — вона з'явилася в списку, код змінювати не потрібно.
- Для кожного релізу: **встановлена** версія чарта, **закріплена** в `helm.yaml`, **остання** в репозиторії
  чартів (`↑` — є оновлення), запущені образи та чи збігається образ застосунку з чартом.
- Дія йде **за етапами**: repo update → попередній перегляд (diff) → підтвердження `y` → кроки pre →
  `helm upgrade --install --wait` → кроки post → status, з живою консоллю та лог-файлом. До натискання `y` нічого не застосовується.

![helm-menu у терміналі](docs/tui.svg)

`helm-menu --serve` показує релізи, готовність їхніх подів, вузли та їхню версію K3s порівняно зі stable-каналом K3s.
Сторінка лише читає: нічого не встановлює.

![сторінка статусу helm-menu --serve](docs/status-page.svg)

На скриншотах вигадані дані.

## Встановлення

До кожного [релізу](https://github.com/extoor/helm-menu/releases) додані архіви для macOS і Linux (arm64, amd64)
та `SHA256SUMS`:

```bash
v=0.14.0; f=helm-menu_${v}_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz
curl -fLO https://github.com/extoor/helm-menu/releases/download/v$v/$f
curl -fL https://github.com/extoor/helm-menu/releases/download/v$v/SHA256SUMS | grep " $f\$" | shasum -a 256 -c
tar -xzf $f helm-menu && install -m 755 helm-menu ~/bin/helm-menu && rm helm-menu $f
helm-menu --set-root ~/src/<repo>   # один раз
```

Кожен архів має атестацію походження збірки (зібраний workflow цього репозиторію з цього тегу):
`gh attestation verify $f -R extoor/helm-menu`.

## Запуск TUI

```bash
make build                      # bin/helm-menu (статичний, потрібен лише Go)
bin/helm-menu --root ~/src/<repo>
bin/helm-menu --list            # проста таблиця, без TUI, у терміналі кольорова
bin/helm-menu --list --color=always | less -R
```

Прапорці: `--root <dir>`, `--set-root <dir>`, `--logs <dir>`, `--list`, `--color auto|always|never` (для `--list`; `auto`
розфарбовує лише термінал і враховує `NO_COLOR`), `--version`, [прапорці журналу](#журнал) і прапорці `--serve` нижче.

Клавіші: `↑↓`/`jk` вибір • `enter` дії • `r` оновити версії • `R` `helm repo update` + оновити • `q` вихід.
Розмір панелей: перетягнути межу мишею або `<` `>` ширина, `{` `}` висота деталей, `=` скидання. Розміри
зберігаються між запусками в `~/.config/helm-menu/layout` (записуються при виході).
Під час запуску: `y` застосувати / `n` скасувати на кроці підтвердження, `ctrl+c` перервати, `enter` назад.
Консоль: коліщатко миші, `↑↓`/`jk`, `pgup`/`pgdn`, `ctrl+u`/`ctrl+d`, `g`/`G` початок / кінець, `f` стежити / не стежити.
Миша захоплена TUI: щоб виділити текст, тримайте `Option` (термінали macOS) або `Shift`; весь вивід є в лог-файлі
(`<repo>/logs/helm-menu/<час>-<ns>-<реліз>.log`).

Під час роботи потрібні: `helm` з доданими репозиторіями чартів і kubeconfig. Необов'язково: плагін
[helm-diff](https://github.com/databus23/helm-diff) для етапу diff; без нього етап пропускається.

### Який репозиторій сканується

Перемагає перший із варіантів:

| # | Джерело | Приклад |
|---|---|---|
| 1 | прапорець `--root <dir>` | `helm-menu --root ~/src/<repo>` |
| 2 | змінна `HELM_MENU_ROOT` | `export HELM_MENU_ROOT=~/src/<repo>` |
| 3 | файл `~/.config/helm-menu/config` (`root=…`) | `helm-menu --set-root ~/src/<repo>` (один раз) |
| 4 | корінь git поточної теки, якщо в ньому є `<тека>/helm.yaml` або `<група>/<тека>/helm.yaml` | запуск усередині репозиторію |
| 5 | репозиторій, у якому лежить бінарник (`<repo>/tools/helm-menu/bin/helm-menu`) | інструмент підключений сабмодулем |

Звідки взято шлях, видно в шапці TUI, у `--list` і `--version`.

## helm.yaml

```yaml
releases:
  - name: velero                  # ім'я релізу helm             (обов'язково)
    namespace: velero             #                               (обов'язково)
    chart: vmware-tanzu/velero    # repo/chart або oci://…       (обов'язково)
    repo: https://vmware-tanzu.github.io/helm-charts  # URL репозиторію чартів; --serve додасть його сам
    version: 11.1.1               # закріплена версія; пункт "Upgrade → pinned"
    values: [values.yml]          # відносно теки; за замовчуванням усі values*.y(a)ml у ній
    createNamespace: true         # додає --create-namespace
    args: ["--set", "foo=bar"]    # додаткові аргументи helm upgrade
    wait: true                    # --wait (за замовчуванням true)
    timeout: 15m                  # --timeout для --wait (за замовчуванням 15m)
    pre:                          # shell-кроки до helm, запускаються в теці (sh -c)
      - name: kustomize
        run: kustomize build . | kubectl apply -f -
        diff: kustomize build . | kubectl diff -f -
    post:                         # shell-кроки після helm
      - name: CronJob
        run: kubectl apply -f cleanup.yml
        diff: kubectl diff -f cleanup.yml
```

Кілька релізів в одній теці — кілька елементів у `releases:`.
Дії: *Upgrade → pinned*, *Upgrade → latest* (після успішного запуску `version:` у `helm.yaml` оновлюється — закомітьте),
*Re-apply values* (лишити встановлену версію), *Diff only*. Попередній перегляд ніколи не зупиняє запуск:
`kubectl diff` виходить з кодом 1, коли є відмінності; рішення ухвалюєте ви на кроці `y` / `n`. `run` виконується з
`set -o pipefail`.

Кроки `pre` / `post` отримують `HELM_MENU_RELEASE`, `HELM_MENU_NAMESPACE`, `HELM_MENU_CHART` і `HELM_MENU_VERSION`
(цільова версія чарта в цьому запуску; порожньо — версія чарта за замовчуванням). Наприклад, CRD, які Helm не оновлює:

```yaml
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" ${HELM_MENU_VERSION:+--version "$HELM_MENU_VERSION"} | kubectl apply --server-side --force-conflicts -f -
```

**Образ застосунку та версія чарта.** Багато values-файлів закріплюють образ застосунку (`image.tag`); тоді оновлення
чарта не змінює запущений застосунок. У *Details* такий образ позначено ⚠, а меню пропонує
*App image X → Y in values.yml, then upgrade*: піднімає цей один рядок `tag:` до версії застосунку з чарта (суфікси
на кшталт `-slim` зберігаються, пониження не буває), показує diff і оновлює. Якщо відповісти `n` або запуск впаде,
values-файл відновлюється.

### Релізи, які розгортає Argo CD

Реліз може розгортати Application [Argo CD](https://argo-cd.readthedocs.io/) замість `helm upgrade` — наприклад, щоб
нові образи викочував сам Argo CD Image Updater, а chart і кроки `pre` / `post` і далі оновлював helm-menu:

```yaml
releases:
  - name: traefik
    namespace: traefik
    chart: traefik/traefik
    repo: https://traefik.github.io/charts
    version: 43.1.0
    argocd:
      application: argocd-application.yaml   # маніфест Application у теці (одне джерело — Helm chart)
      wait: true                             # чекати Synced + Healthy на новій версії (типово true)
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" --version "$HELM_MENU_VERSION" | kubectl apply --server-side -f -
```

Версія chart, values (`valuesObject`) і політика синхронізації живуть в Application; файли `values` не
використовуються. Запуск створює закриту копію маніфесту з `targetRevision` цільової версії (поруч із журналом
запуску), показує `kubectl diff --server-side`, після `y` застосовує її через `kubectl apply --server-side
--field-manager=helm-menu` (поля, якими володіють інші, наприклад параметри helm від Image Updater, лишаються) і чекає,
поки Argo CD покаже цю версію, `Synced` і `Healthy` (`timeout`, типово 15m; без `syncPolicy.automated` очікування
пропускається). Після успішного запуску оновлюються і `version:` у `helm.yaml`, і `targetRevision` у маніфесті:
закомітьте їх. Список показує стан Application: встановлену версію, `deployed` при Synced і Healthy, інакше
`argocd <sync>/<health>`, його образи й навантаження. `--serve` потрібен доступ на читання до
`applications.argoproj.io` (у ClusterRole chart він є).

## Сторінка статусу (`--serve`)

```bash
helm-menu --serve :8080 --root ~/src/<repo>
# або читати helm.yaml прямо з репозиторію Forgejo / Gitea, без клону:
HELM_MENU_FORGEJO_TOKEN=<token> helm-menu --serve :8080 \
  --forgejo https://git.example.org --forgejo-repo org/infra --forgejo-ref main
```

| Шлях | |
|---|---|
| `/` | сторінка (сама перезавантажується раз на `--refresh`, так само часто, як збираються дані) |
| `/api/status` | ті самі дані в JSON (лише стовпці й нотатки сторінки: без `args`, кроків `pre` / `post` і шляхів) |
| `/healthz` | liveness / readiness |

| Прапорець | За замовчуванням | |
|---|---|---|
| `--refresh` | `1m` | перечитати репозиторій і кластер |
| `--latest-every` | `30m` | дізнатися останні версії чартів і stable-канал K3s (мережа) |
| `--access-log` | `true` | рядок на кожен запит у форматі Apache Combined у stdout (`/healthz` не пишеться) |
| `--trust-proxy` | `false` | адреса клієнта з останнього запису `X-Forwarded-For`; лише за проксі (Traefik) |
| `--forgejo` | | базовий URL Forgejo / Gitea; токен (scope `read:repository`) у `HELM_MENU_FORGEJO_TOKEN` |
| `--forgejo-repo` | | `owner/name` |
| `--forgejo-ref` | `main` | гілка, тег або коміт |
| `--forgejo-path` | | тека всередині репозиторію, де лежать теки релізів |
| `--forgejo-dir` | `$TMPDIR/helm-menu-forgejo` | куди зберігаються завантажені `helm.yaml` |

З `--forgejo` завантажуються лише файли `helm.yaml` і маніфест Application Argo CD, вказаний релізом в
`argocd.application`. Values-файли видно лише за іменами, їхній вміст не завантажується. Файли завантажуються лише
тоді, коли гілка переходить на новий коміт. Якщо API недоступний, сторінка тримає останню копію й показує помилку.
Репозиторії чартів беруться з поля `repo:` кожного релізу (`helm repo add --force-update`).

### У кластері

Образ `ghcr.io/extoor/helm-menu` (linux/amd64 + linux/arm64) містить `helm-menu`, `helm` і `kubectl` на
`distroless/static:nonroot`. Чарт у [deploy/helm/helm-menu](deploy/helm/helm-menu):

- читає репозиторій через API Forgejo (`forgejo.*`) або, для будь-якого Git-сервера, через git-sync (`git.*`);
- ClusterRole лише для читання: `get` / `list` на Secrets (у них Helm зберігає релізи), PVC, вузли та workloads;
- rootless (UID 65532), коренева ФС лише для читання, усі capabilities скинуто, Pod Security `restricted`;
- нічого не пишеться на диск вузла: `/tmp` і клон git-sync — `emptyDir` з `medium: Memory` і лімітом розміру;
- за бажанням Traefik `IngressRoute` з middlewares (наприклад, список дозволених IP) і `Certificate` cert-manager.

Деплой через Argo CD. Репозиторій публічний, тому реальні значення (хост, Git-репозиторій, імена Secret) і токен
лежать у `deploy/local/`, яка в `.gitignore`:

```bash
mkdir -p deploy/local
cp deploy/argocd/application.yaml deploy/local/argocd-application.yaml   # і вписати реальні значення у valuesObject
(umask 077; cat > deploy/local/forgejo-api-token)                         # вставити токен, потім Ctrl-D

kubectl create namespace status
kubectl label namespace status pod-security.kubernetes.io/enforce=restricted
kubectl -n status create secret generic forgejo-api-token --from-file=token=deploy/local/forgejo-api-token
kubectl apply -f deploy/local/argocd-application.yaml
kubectl apply -f deploy/argocd/image-updater.yaml
```

[deploy/argocd/application.yaml](deploy/argocd/application.yaml) — приклад із заглушками;
[deploy/argocd/image-updater.yaml](deploy/argocd/image-updater.yaml) змушує Argo CD Image Updater стежити за
digest тегу `latest` (запис через API Argo CD, у Git нічого не пишеться).

### Безпека

- Сторінка лише читає. Єдиний скрипт показує час у часовому поясі браузера; `Content-Security-Policy`
  дозволяє рівно його за хешем SHA-256 і більше нічого (ні інших вбудованих чи зовнішніх скриптів, ні `eval`). Без
  скриптів час лишається в поясі сервера. Заборона вбудовування у фрейми, `nosniff`, `no-referrer`, `no-store`; лише
  `GET` / `HEAD`; таймаути сервера й ліміт розміру заголовків.
- **Тримайте її за списком дозволених IP.** На ній видно імена релізів, версії, образи, вузли й тексти помилок.
- **RBAC читає всі Secret.** Helm зберігає релізи в Secret, а RBAC Kubernetes не вміє обмежити `list` типом Secret,
  тому ClusterRole має `get` / `list` на всі Secret. Хто захопить под, зможе їх прочитати: тому под
  максимально закритий (rootless, коренева ФС лише для читання, без capabilities, образ distroless, NetworkPolicy
  увімкнена за замовчуванням: вхідні лише від Traefik; вихідні лише на DNS, HTTPS, сервер API і порт джерела Git.
  Останні два звузити до їхніх адрес: `networkPolicy.apiServer.cidrs` і `networkPolicy.git.to`).
- **Токен Forgejo:** створіть його для окремого користувача, який може читати лише цей репозиторій, зі
  scope лише `read:repository`. Values-файли ніколи не завантажуються, лише `helm.yaml`.
- Імена й паролі в URL (`https://user:pass@charts.example.org`) замінюються на `redacted` в усіх помилках на сторінці,
  в `/api/status` і в журналі; значення `--set*`, `--password`, `--username` і `--token` у записаній команді
  пишуться як `***`. Токен Forgejo передається заголовком і в журнал не потрапляє.
- Завантаження в образі (helm, kubectl) звіряються із закріпленими SHA-256; CI запускає `govulncheck`, gitleaks по всій
  історії, а Dependabot оновлює actions, модулі та базові образи.

## Журнал

Журнал структурований (`log/slog`): один запис на подію, рівень задається для кожного компонента:

| Прапорець | Змінна | За замовчуванням | |
|---|---|---|---|
| `--log-level` | `HELM_MENU_LOG_LEVEL` | `info` | `debug`, `info`, `warn` або `error`, і для компонента: `info,forgejo=debug` |
| `--log-format` | `HELM_MENU_LOG_FORMAT` | `text` | `text` (key=value) або `json` |

| Компонент | `info` | `debug` додає |
|---|---|---|
| `main` | запуск TUI | який репозиторій вибрано й звідки |
| `serve` | запуск із налаштуваннями, пошук останніх версій (скільки, оновлень, час), помилка збору, коли з'явилася (`warn`) і коли зникла | кожен цикл збору (релізи, вузли, помилки, час), запит каналу K3s |
| `forgejo` | синхронізація на новий коміт (коміт, файли, час) | кожен запит API (шлях, статус, байти, час), «без змін» |
| `helm` | невдалі команди (`warn`) | кожна команда з часом і розміром виводу, чарти без знайденої останньої версії |
| `kubectl` | невдалі команди (`warn`) | кожна команда з часом і розміром виводу |
| `http` | помилки сервера (`warn`), помилки відображення сторінки | |

`--serve` і `--list` пишуть журнал у stderr (журнал запитів `--serve` лишається в stdout); TUI займає термінал,
тому пише в `<logs>/helm-menu.log` (права 0600). У чарті: `log.level` і `log.format`.

```bash
helm-menu --serve :8080 --log-level info,forgejo=debug,helm=debug --log-format json
```

## Збірка

Потрібен лише Go ≥ 1.27. Збірка статична (`CGO_ENABLED=0`, `-trimpath`, без налагоджувальної інформації).

```bash
make build    # bin/helm-menu для цієї машини
make dist     # dist/helm-menu-{darwin,linux}-{arm64,amd64}
make install  # go install у $GOBIN
make test vet
```

Архіви релізів збирає лише GitHub Actions з GoReleaser ([release.yml](.github/workflows/release.yml),
[.goreleaser.yaml](.goreleaser.yaml)) за тегом `vX.Y.Z`; `goreleaser release --snapshot --clean` — локальний пробний прогін.
Образи контейнерів збирає лише GitHub Actions ([images.yml](.github/workflows/images.yml)): `sha-<commit>` і
`latest` з `main`, `X.Y.Z` / `X.Y` з тегів `vX.Y.Z` і щотижнева перезбірка заради виправлень у базовому образі.

## Версії

Semver у [VERSION](VERSION), зміни в [CHANGELOG.md](CHANGELOG.md). `helm-menu --version` виводить
`helm-menu 0.12.0 (commit 1a2b3c4, built 2026-12-04)`. Кожна зміна піднімає `VERSION` і додає запис у
CHANGELOG; CI перевіряє, що вони збігаються.

## Ліцензія

[MIT](LICENSE)
