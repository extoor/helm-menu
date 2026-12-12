# Changelog

Versions follow [semver](https://semver.org): the number is in [VERSION](VERSION) and is compiled into the binary
(`helm-menu --version`, TUI header). Every change bumps it and adds an entry here.

## 0.17.2 — 2026-12-12

- Fix: with `--forgejo`, a release deployed by Argo CD failed with "argocd.application: open
  …/current/<folder>/argocd-application.yaml: no such file". The Forgejo mirror downloaded only `helm.yaml`. It now
  also downloads the Application manifest that `argocd.application` names. Only a file in the same folder that exists
  in the commit is downloaded; anything else is still reported by the list as before. Chart 0.6.2 (appVersion only).

## 0.17.1 — 2026-12-12

- Dependencies: bubbles 1.0.1, bubbletea 1.3.11, lipgloss 1.1.1, x/ansi 0.12.0, termenv 0.16.0 (no behaviour change;
  TUI checked by hand). CI: actions/setup-go v7, azure/setup-helm v5, docker/setup-buildx-action v4 (Node 24).
  Chart 0.6.1 (appVersion only).

## 0.17.0 — 2026-12-12

- Releases deployed by Argo CD: `argocd: {application: <file>}` in `helm.yaml`. The chart, its version and values
  live in that Application manifest; a run renders a private copy with `targetRevision` set to the target version,
  diffs it (`kubectl diff --server-side`), applies it after `y` (`kubectl apply --server-side
  --field-manager=helm-menu`, so the helm parameters written by Argo CD Image Updater stay) and waits until Argo CD
  reports that version, Synced and Healthy. After a successful run `version:` in `helm.yaml` and `targetRevision` in
  the manifest are updated. `pre` / `post` steps run as before.
- The list, details and the status page show such a release from its Application: installed version, `deployed`
  when synced and healthy (else `argocd <sync>/<health>`), images and workloads.
- Chart 0.6.0: the ClusterRole may read `applications.argoproj.io`.
- A finished in-process step no longer assumes a values-file change (no crash on steps without one).
- Go 1.27.5 (`toolchain` in go.mod; fixes GO-2026-7038 / 7049 / 7051 / 7052 in net/http and encoding/json); the build
  images (`golang:1.27.5-alpine`, `alpine:3.25`, distroless `static-debian13:nonroot`) are pinned by digest.

## 0.16.0 — 2026-12-09

- Chart 0.5.0: the cert-manager `Certificate` takes `ingressRoute.tls.certManager.privateKey`, default ECDSA P-256
  with `rotationPolicy: Always` (was the cert-manager default, RSA 2048); `null` keeps the cert-manager default.

## 0.15.2 — 2026-12-07

- CI builds only from what changed: `images.yml` no longer follows `VERSION` (a version / changelog bump alone
  builds no image; a code change raises VERSION with it), `ci.yml` runs on pushes that touch code, modules, the
  chart or the workflow. The secrets scan, the binaries check and the VERSION / CHANGELOG check moved to
  `checks.yml`, which runs on every push; gitleaks runs as its container (the action breaks on a push that starts at
  the root commit).

## 0.15.1 — 2026-12-07

- README in Ukrainian (`README.uk.md`), language switch in all three; the install example uses the latest release,
  v0.14.0 (it named v0.12.1).

## 0.15.0 — 2026-12-04

- Status page: "updated" and "latest versions" are shown in the browser's time zone (a `<time datetime>` with the UTC
  value, rewritten by a small inline script that the `Content-Security-Policy` allows by its SHA-256 hash only).
  Without scripts the page shows the server's zone instead of a fixed UTC.
- Status page: it reloads itself every `--refresh` (it was a fixed 60 s, so with `--refresh 15m` it reloaded 15 times
  per data update) and says so in its header ("refreshes every 15m" instead of a fixed "every minute"); at least 10 s.
- TUI: panel sizes (list width, details height, stages width of a run) are kept between runs in
  `~/.config/helm-menu/layout`, written on exit; `=` still resets to the defaults.
- Run log file names carry the zone offset (`20261204-232800+0200-<ns>-<release>.log`).
- Chart 0.4.0, NetworkPolicy egress narrowed: `networkPolicy.egressPorts` is now only `[443]` (any address);
  the API server port goes to `networkPolicy.apiServer.cidrs` (default `6443`, any address when empty); the Git
  source gets one rule with its own port, taken from `forgejo.url` / `git.repo` (ssh 22, https 443, http 80, or the
  port in the URL), to `networkPolicy.git.to`. Port 22 is no longer open with `forgejo.url`, 3000 no longer with
  git-sync. Values that set `egressPorts` keep working (the new rules are added).

## 0.14.0 — 2026-12-04

- Structured logs (`log/slog`) with a level per component: `--log-level` / `HELM_MENU_LOG_LEVEL`
  (`info,forgejo=debug`; components `main`, `serve`, `forgejo`, `helm`, `kubectl`, `http`) and `--log-format` /
  `HELM_MENU_LOG_FORMAT` (`text` or `json`). In `debug`: every helm / kubectl command with its time, every Forgejo
  API request, every collect cycle. A collect error is logged once when it appears and once when it is gone. The TUI
  logs to `<logs>/helm-menu.log`.
- `--list` is coloured like the TUI on a terminal; `--color auto|always|never` (`auto` honours `NO_COLOR`).
- Security: `/api/status` showed every field of a release, including `args`, the `pre` / `post` commands and the
  folder paths; it now shows only the page's columns and notes. User names and passwords in URLs (a `repo:` with
  `https://user:pass@…`) are replaced with `redacted` in errors on the page, in the JSON and in the log; secret flag
  values in logged command lines are written as `***`.
- A locally built binary committed by mistake in 0.12.2 is removed from the tree and ignored; CI fails on binary or
  large files. kubeconform in CI is pinned (v0.8.0).
- Chart 0.3.0: `log.level` (`info`), `log.format` (`text`).

## 0.13.0 — 2026-12-04

- `--serve` access log in the Apache Combined Log Format on stdout (`--access-log`, on by default; `/healthz` is not
  logged). Quotes, backslashes and control characters in the request line, Referer and User-Agent are escaped, so a
  request cannot break or fake a log line. `--trust-proxy` takes the client address from the last `X-Forwarded-For`
  entry (the one the proxy added).
- Chart 0.2.0: `serve.accessLog` (true), `serve.trustProxy` (true: the pod sits behind Traefik, its NetworkPolicy lets
  only Traefik in).

## 0.12.2 — 2026-12-04

- `--serve` no longer runs out of memory in a small pod: one helm process at a time (`helm get manifest`, version
  lookups), chart repositories refreshed one by one (`helm repo update <name>`), and one `helm search repo <repo>/`
  per repository with a repositories file that lists only that repository. The TUI keeps 6 parallel helm calls.
- Chart 0.1.1: memory limit 512Mi (was 384Mi, the pod was OOMKilled), request 128Mi.

## 0.12.1 — 2026-12-04

- Releases are built by [GoReleaser](https://goreleaser.com) (`.goreleaser.yaml`): archives
  `helm-menu_<version>_<os>_<arch>.tar.gz` with the binary, LICENSE, READMEs and CHANGELOG, `SHA256SUMS` over the
  archives, reproducible builds (commit date as the build date and file time). Each archive has a build provenance
  attestation: `gh attestation verify <archive> -R extoor/helm-menu`.
- CI: govulncheck v1.10.0 (v1.1.4 panicked on the Go 1.27 standard library).

## 0.12.0 — 2026-12-04

- `--serve <addr>`: a read-only web status page in terminal style (`/`), the same data as JSON (`/api/status`) and
  `/healthz`. It shows the releases (installed, pinned and latest chart versions, status, ready pods of their
  Deployments / StatefulSets / DaemonSets), the nodes and their K3s version against the K3s stable channel, values
  folders without `helm.yaml`, app images that differ from the chart, and errors. `--refresh` (1m) re-reads the
  repository and the cluster, `--latest-every` (30m) looks up the latest versions.
- `--forgejo <url> --forgejo-repo owner/name [--forgejo-ref] [--forgejo-path]`: with `--serve`, read the `helm.yaml`
  files from a Forgejo / Gitea repository through its API instead of a local checkout (token in
  `HELM_MENU_FORGEJO_TOKEN`). Only `helm.yaml` is downloaded, only when the branch moves; the last copy is kept when
  the API fails.
- `repo:` in `helm.yaml`: the chart repository URL; `--serve` adds and updates the repositories by itself.
- Container image (`ghcr.io/extoor/helm-menu`, amd64 + arm64, distroless, UID 65532) with `helm` and `kubectl`;
  Helm chart in `deploy/helm/helm-menu` (Forgejo API or git-sync, read-only RBAC, in-memory volumes only, Traefik
  IngressRoute + cert-manager Certificate) and Argo CD examples in `deploy/argocd`.
- Hardening: the page sends CSP (no scripts), `nosniff`, `X-Frame-Options: DENY`, `no-referrer`, `no-store`; only
  GET / HEAD; server read / write / idle timeouts and a header size limit; the Forgejo token is trimmed. The chart
  has a NetworkPolicy, on by default (ingress only from Traefik, egress only to the ports it needs).
- The TUI header writes the repository path under the home folder as `~/…`.
  `golang.org/x/sys` 0.44.0 (GO-2026-5024, Windows only); Go 1.27.
- Release binaries: a `vX.Y.Z` tag publishes static macOS / Linux binaries (arm64, amd64) with `SHA256SUMS` as a
  GitHub Release (`release.yml`).
- First public release. Earlier versions (0.1.0 – 0.11.0) were developed in a private repository: the TUI, release
  discovery in `<folder>/` and `<group>/<folder>/`, staged runs with previews and logs, `pre` / `post` steps with
  `HELM_MENU_*` variables, app image vs chart version checks, resizable panels, repository detection.
