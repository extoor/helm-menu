# helm-menu

**English** | [Українська](README.uk.md) | [Русский](README.ru.md)

<p align="center">
  <a href="https://github.com/extoor/helm-menu/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/extoor/helm-menu/actions/workflows/images.yml?query=branch%3Amain"><img src="https://github.com/extoor/helm-menu/actions/workflows/images.yml/badge.svg?branch=main" alt="Docker images"></a>
  <a href="https://github.com/extoor/helm-menu/pkgs/container/helm-menu"><img src="https://img.shields.io/badge/ghcr.io-extoor%2Fhelm--menu-2496ed?logo=docker&logoColor=white" alt="ghcr.io/extoor/helm-menu"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License: MIT"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/extoor/helm-menu?logo=go" alt="Go">
</p>

A terminal UI (btop / lazygit style) to **install and upgrade the Helm releases described in a Git repository**,
and the same data as a **read-only web status page** that runs in the cluster.

- Every `<folder>/helm.yaml` and `<group>/<folder>/helm.yaml` of the repository is a release (a group is a top-level
  folder without `helm.yaml`, e.g. `infra/`, `apps/`). Add a folder and it shows up; no code changes.
- For each release: the **installed** chart version, the **pinned** one from `helm.yaml`, the **latest** one in the
  chart repository (`↑` = upgrade available), the deployed images and whether the app image matches the chart.
- An action runs in **stages**: repo update → previews (diffs) → confirm `y` → pre steps → `helm upgrade --install --wait`
  → post steps → status, with a live console and a log file. Nothing is applied before you press `y`.

![helm-menu in a terminal](docs/tui.svg)

`helm-menu --serve` shows the releases, the readiness of their pods, the nodes and their K3s version against the K3s
stable channel. It is read only: it never installs anything.

![helm-menu --serve status page](docs/status-page.svg)

The screenshots use made-up data.

## Install

Archives for macOS and Linux (arm64, amd64) are attached to every
[release](https://github.com/extoor/helm-menu/releases), with `SHA256SUMS`:

```bash
v=0.14.0; f=helm-menu_${v}_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz
curl -fLO https://github.com/extoor/helm-menu/releases/download/v$v/$f
curl -fL https://github.com/extoor/helm-menu/releases/download/v$v/SHA256SUMS | grep " $f\$" | shasum -a 256 -c
tar -xzf $f helm-menu && install -m 755 helm-menu ~/bin/helm-menu && rm helm-menu $f
helm-menu --set-root ~/src/<repo>   # once
```

Each archive has a build provenance attestation (built by this repository's workflow from that tag):
`gh attestation verify $f -R extoor/helm-menu`.

## Run the TUI

```bash
make build                      # bin/helm-menu (static, Go only)
bin/helm-menu --root ~/src/<repo>
bin/helm-menu --list            # plain table, no TUI, coloured on a terminal
bin/helm-menu --list --color=always | less -R
```

Flags: `--root <dir>`, `--set-root <dir>`, `--logs <dir>`, `--list`, `--color auto|always|never` (`--list`; `auto`
colours only a terminal and honours `NO_COLOR`), `--version`, the [log flags](#logs) and the `--serve` flags below.

Keys: `↑↓`/`jk` select • `enter` actions • `r` refresh versions • `R` `helm repo update` + refresh • `q` quit.
Resize panels: drag a border with the mouse, or `<` `>` width, `{` `}` details height, `=` reset. The sizes are kept
between runs in `~/.config/helm-menu/layout` (written on exit).
In a run: `y` apply / `n` cancel at the confirmation step, `ctrl+c` abort, `enter` back.
Console: mouse wheel, `↑↓`/`jk`, `pgup`/`pgdn`, `ctrl+u`/`ctrl+d`, `g`/`G` top / bottom, `f` follow on / off.
The mouse is captured by the TUI: to select text hold `Option` (macOS terminals) or `Shift`; the full output is in the
log file (`<repo>/logs/helm-menu/<time>-<ns>-<release>.log`).

Needs at runtime: `helm` with the chart repositories added, and a kubeconfig. Optional: the
[helm-diff](https://github.com/databus23/helm-diff) plugin for the diff stage; without it the stage is skipped.

### Which repository it scans

The first of these wins:

| # | Source | Example |
|---|---|---|
| 1 | flag `--root <dir>` | `helm-menu --root ~/src/<repo>` |
| 2 | environment `HELM_MENU_ROOT` | `export HELM_MENU_ROOT=~/src/<repo>` |
| 3 | config file `~/.config/helm-menu/config` (`root=…`) | `helm-menu --set-root ~/src/<repo>` (once) |
| 4 | git root of the current directory, if it has `<folder>/helm.yaml` or `<group>/<folder>/helm.yaml` | run inside the repo |
| 5 | the repository the binary is in (`<repo>/tools/helm-menu/bin/helm-menu`) | the tool kept as a submodule |

The TUI header, `--list` and `--version` show where the path came from.

## helm.yaml

```yaml
releases:
  - name: velero                  # helm release name           (required)
    namespace: velero             #                               (required)
    chart: vmware-tanzu/velero    # repo/chart or oci://…        (required)
    repo: https://vmware-tanzu.github.io/helm-charts  # chart repository URL; --serve adds it by itself
    version: 11.1.1               # pinned chart version; offered as "Upgrade → pinned"
    values: [values.yml]          # relative to the folder; default: all values*.y(a)ml in it
    createNamespace: true         # adds --create-namespace
    args: ["--set", "foo=bar"]    # extra helm upgrade args
    wait: true                    # --wait (default true)
    timeout: 15m                  # --timeout for --wait (default 15m)
    pre:                          # shell steps before helm, run in the folder (sh -c)
      - name: kustomize
        run: kustomize build . | kubectl apply -f -
        diff: kustomize build . | kubectl diff -f -
    post:                         # shell steps after helm
      - name: CronJob
        run: kubectl apply -f cleanup.yml
        diff: kubectl diff -f cleanup.yml
```

Several releases in one folder: several items under `releases:`.
Actions: *Upgrade → pinned*, *Upgrade → latest* (after a successful run `version:` in `helm.yaml` is updated; commit it),
*Re-apply values* (keep the installed version), *Diff only*. A preview never blocks: `kubectl diff` exits 1 when there
are differences; you decide at the `y` / `n` step. `run` is executed with `set -o pipefail`.

`pre` / `post` steps get `HELM_MENU_RELEASE`, `HELM_MENU_NAMESPACE`, `HELM_MENU_CHART` and `HELM_MENU_VERSION` (the
target chart version of this run; empty for the chart default). For example, CRDs that Helm does not upgrade:

```yaml
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" ${HELM_MENU_VERSION:+--version "$HELM_MENU_VERSION"} | kubectl apply --server-side --force-conflicts -f -
```

**App image vs chart version.** Many values files pin the app image (`image.tag`); then a chart upgrade does not change
the running app. *Details* marks such an image with ⚠, and the menu offers *App image X → Y in values.yml, then upgrade*:
it bumps that one `tag:` line to the chart's app version (suffixes such as `-slim` kept, never a downgrade), shows the
diff and upgrades. If you answer `n` or the run fails, the values file is restored.

### Releases deployed by Argo CD

A release can be deployed by an [Argo CD](https://argo-cd.readthedocs.io/) Application instead of `helm upgrade`, e.g.
so that Argo CD Image Updater rolls out new images by itself, while helm-menu still upgrades the chart and runs the
`pre` / `post` steps:

```yaml
releases:
  - name: traefik
    namespace: traefik
    chart: traefik/traefik
    repo: https://traefik.github.io/charts
    version: 43.1.0
    argocd:
      application: argocd-application.yaml   # Application manifest in the folder (one Helm chart source)
      wait: true                             # wait for Synced + Healthy at the new version (default true)
    pre:
      - name: CRDs
        run: helm show crds "$HELM_MENU_CHART" --version "$HELM_MENU_VERSION" | kubectl apply --server-side -f -
```

The chart version, values (`valuesObject`) and sync policy live in the Application; `values` files are not used.
A run renders a private copy of the manifest with `targetRevision` set to the target version (next to the run log),
shows `kubectl diff --server-side`, and after `y` applies it with `kubectl apply --server-side
--field-manager=helm-menu` (fields that others own, such as the Image Updater's helm parameters, stay) and waits until
Argo CD reports that version, `Synced` and `Healthy` (`timeout`, default 15m; skipped without `syncPolicy.automated`).
After a successful run both `version:` in `helm.yaml` and `targetRevision` in the manifest are updated: commit them.
The list shows the state of the Application: installed version, `deployed` when synced and healthy, else
`argocd <sync>/<health>`, its images and workloads. `--serve` needs read access to `applications.argoproj.io`
(the chart's ClusterRole has it).

## Status page (`--serve`)

```bash
helm-menu --serve :8080 --root ~/src/<repo>
# or read helm.yaml straight from a Forgejo / Gitea repository, no checkout:
HELM_MENU_FORGEJO_TOKEN=<token> helm-menu --serve :8080 \
  --forgejo https://git.example.org --forgejo-repo org/infra --forgejo-ref main
```

| Path | |
|---|---|
| `/` | the page (reloads itself every `--refresh`, as often as the data is collected) |
| `/api/status` | the same data as JSON (the page's columns and notes only: no `args`, `pre` / `post` steps or paths) |
| `/healthz` | liveness / readiness |

| Flag | Default | |
|---|---|---|
| `--refresh` | `1m` | re-read the repository and the cluster |
| `--latest-every` | `30m` | look up the latest chart versions and the K3s stable channel (network) |
| `--access-log` | `true` | one line per request in the Apache Combined Log Format on stdout (`/healthz` is not logged) |
| `--trust-proxy` | `false` | client address from the last `X-Forwarded-For` entry; only behind a proxy (Traefik) |
| `--forgejo` | | Forgejo / Gitea base URL; the token (scope `read:repository`) in `HELM_MENU_FORGEJO_TOKEN` |
| `--forgejo-repo` | | `owner/name` |
| `--forgejo-ref` | `main` | branch, tag or commit |
| `--forgejo-path` | | folder inside the repository that holds the release folders |
| `--forgejo-dir` | `$TMPDIR/helm-menu-forgejo` | where the downloaded `helm.yaml` files go |

With `--forgejo` only the `helm.yaml` files are downloaded, plus the Argo CD Application manifest a release names in
`argocd.application`. Values files are listed by name and never downloaded. Files are downloaded only when the branch
moves to a new commit. If the API is down, the page keeps the last copy and lists the error.
The chart repositories come from the `repo:` field of each release (`helm repo add --force-update`).

### In the cluster

The image `ghcr.io/extoor/helm-menu` (linux/amd64 + linux/arm64) holds `helm-menu`, `helm` and `kubectl` on
`distroless/static:nonroot`. The chart in [deploy/helm/helm-menu](deploy/helm/helm-menu):

- reads the repository through the Forgejo API (`forgejo.*`) or, for any Git server, through git-sync (`git.*`);
- a read-only ClusterRole: `get` / `list` on Secrets (Helm keeps releases there), PVCs, nodes and workloads;
- rootless (UID 65532), read-only root filesystem, all capabilities dropped, Pod Security `restricted`;
- nothing on the node's disk: `/tmp` and the git-sync checkout are `emptyDir` with `medium: Memory` and a size limit;
- optional Traefik `IngressRoute` with middlewares (e.g. an IP allow list) and a cert-manager `Certificate`.

Deploy with Argo CD. The repository is public, so the real values (host, Git repository, Secret names) and the token
go to `deploy/local/`, which is in `.gitignore`:

```bash
mkdir -p deploy/local
cp deploy/argocd/application.yaml deploy/local/argocd-application.yaml   # then put the real values in valuesObject
(umask 077; cat > deploy/local/forgejo-api-token)                         # paste the token, then Ctrl-D

kubectl create namespace status
kubectl label namespace status pod-security.kubernetes.io/enforce=restricted
kubectl -n status create secret generic forgejo-api-token --from-file=token=deploy/local/forgejo-api-token
kubectl apply -f deploy/local/argocd-application.yaml
kubectl apply -f deploy/argocd/image-updater.yaml
```

[deploy/argocd/application.yaml](deploy/argocd/application.yaml) is the example with placeholders;
[deploy/argocd/image-updater.yaml](deploy/argocd/image-updater.yaml) makes Argo CD Image Updater follow the digest of
`latest` (write-back through the Argo CD API, nothing written to Git).

### Security

- The page is read only. Its only script shows the times in the browser's time zone; `Content-Security-Policy`
  allows exactly that script by its SHA-256 hash and nothing else (no other inline or external script, no `eval`).
  Without scripts the times stay in the server's zone. No framing, `nosniff`, `no-referrer`, `no-store`; only
  `GET` / `HEAD`; server timeouts and a header size limit.
- **Keep it behind an access list.** It shows release names, versions, images, nodes and error messages.
- **RBAC reads every Secret.** Helm keeps releases in Secrets, and Kubernetes RBAC cannot narrow `list` to a Secret
  type, so the ClusterRole has `get` / `list` on all Secrets. Whoever takes over the pod can read them: that is why
  the pod is locked down (rootless, read-only root filesystem, no capabilities, distroless image, NetworkPolicy
  enabled by default: ingress only from Traefik; egress only to DNS, HTTPS, the API server and the Git source's
  port. Narrow the last two to their addresses with `networkPolicy.apiServer.cidrs` and `networkPolicy.git.to`).
- **Forgejo token:** create it for a dedicated user that can read only this one repository, scope
  `read:repository` only. Values files are never downloaded, only `helm.yaml`.
- User names and passwords in URLs (`https://user:pass@charts.example.org`) are replaced with `redacted` in every error
  on the page, in `/api/status` and in the log; the values of `--set*`, `--password`, `--username` and `--token` in a
  logged command line are written as `***`. The Forgejo token is sent as a header and never logged.
- Downloads in the image (helm, kubectl) are checked against pinned SHA-256 sums; CI runs `govulncheck`, gitleaks over
  the whole history and Dependabot keeps actions, modules and base images current.

## Logs

Logs are structured (`log/slog`), one record per event, with a level per component:

| Flag | Environment | Default | |
|---|---|---|---|
| `--log-level` | `HELM_MENU_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`, and per component: `info,forgejo=debug` |
| `--log-format` | `HELM_MENU_LOG_FORMAT` | `text` | `text` (key=value) or `json` |

| Component | `info` | `debug` adds |
|---|---|---|
| `main` | TUI start | which repository was picked and why |
| `serve` | start with its settings, latest-version lookups (count, upgrades, time), a collect error when it appears (`warn`) and when it is gone | every collect cycle (releases, nodes, errors, time), the K3s channel request |
| `forgejo` | a sync to a new commit (commit, files, time) | every API request (path, status, bytes, time), "unchanged" |
| `helm` | failed commands (`warn`) | every command with its time and output size, charts whose latest version was not found |
| `kubectl` | failed commands (`warn`) | every command with its time and output size |
| `http` | server errors (`warn`), page render errors | |

`--serve` and `--list` log to stderr (the `--serve` access log stays on stdout); the TUI owns the terminal, so it logs
to `<logs>/helm-menu.log` (mode 0600). In the chart: `log.level` and `log.format`.

```bash
helm-menu --serve :8080 --log-level info,forgejo=debug,helm=debug --log-format json
```

## Build

Only Go ≥ 1.27 is needed. Builds are static (`CGO_ENABLED=0`, `-trimpath`, stripped).

```bash
make build    # bin/helm-menu for this machine
make dist     # dist/helm-menu-{darwin,linux}-{arm64,amd64}
make install  # go install into $GOBIN
make test vet
```

Release archives are built only by GitHub Actions with GoReleaser ([release.yml](.github/workflows/release.yml),
[.goreleaser.yaml](.goreleaser.yaml)) on a `vX.Y.Z` tag; `goreleaser release --snapshot --clean` is a local dry run.
Container images are built only by GitHub Actions ([images.yml](.github/workflows/images.yml)): `sha-<commit>` and
`latest` from `main`, `X.Y.Z` / `X.Y` from `vX.Y.Z` tags, and a weekly rebuild for base image fixes.

## Versions

Semver in [VERSION](VERSION), changes in [CHANGELOG.md](CHANGELOG.md). `helm-menu --version` prints
`helm-menu 0.12.0 (commit 1a2b3c4, built 2026-12-04)`. Every change bumps `VERSION` and adds a CHANGELOG entry;
CI checks that they match.

## License

[MIT](LICENSE)
