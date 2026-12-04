package main

// --serve: a read-only web status page of the cluster, styled like a terminal.
// It shows every release of the repo (installed / pinned / latest chart version, helm status, pod readiness),
// the nodes with their K3s version against the latest stable K3s, and the warnings --list prints.
// Nothing can be changed from the page.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// NodeInfo is one cluster node.
type NodeInfo struct {
	Name    string `json:"name"`
	Roles   string `json:"roles"`
	Ready   bool   `json:"ready"`
	Kubelet string `json:"kubelet"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Snapshot is what the page shows.
type Snapshot struct {
	Updated       time.Time  `json:"updated"`
	LatestUpdated time.Time  `json:"latestUpdated"`
	Commit        string     `json:"commit"` // repo commit, if the root is a git-sync worktree
	Releases      []Release  `json:"releases"`
	Missing       []Missing  `json:"missing"`
	Nodes         []NodeInfo `json:"nodes"`
	K3sLatest     string     `json:"k3sLatest"`
	K3sErr        string     `json:"k3sErr,omitempty"`
	Errors        []string   `json:"errors"`
}

type latestEntry struct {
	version, err string
}

type server struct {
	root        string
	src         *ForgejoSource // nil: root is a local folder
	refresh     time.Duration
	latestEvery time.Duration

	lastErrs map[string]bool // errors of the previous cycle: only new and cleared ones are logged

	mu     sync.RWMutex
	snap   Snapshot
	latest map[string]latestEntry // by chart reference
	k3s    latestEntry
}

// Serve runs the status page until the process is stopped. With src set, the release descriptions come from
// the Forgejo API (synced before every refresh) instead of the local folder root.
// ServeOptions are the --serve settings besides the address and the source.
type ServeOptions struct {
	Refresh, LatestEvery time.Duration
	AccessLog            bool // Combined Log Format lines on stdout
	TrustProxy           bool // client address from X-Forwarded-For (a proxy in front, e.g. Traefik)
}

func Serve(root string, src *ForgejoSource, addr string, opt ServeOptions) error {
	refresh, latestEvery := opt.Refresh, opt.LatestEvery
	if src != nil {
		root = src.Root()
	}
	helmJobs = 1 // one helm process at a time: the pod has a small memory limit
	s := &server{root: root, src: src, refresh: refresh, latestEvery: latestEvery, latest: map[string]latestEntry{}}
	go s.loop()
	handler := s.handler()
	if opt.AccessLog {
		handler = accessLog(handler, os.Stdout, opt.TrustProxy, time.Now)
	}
	srv := &http.Server{Addr: addr, Handler: handler,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		ErrorLog: slog.NewLogLogger(lg("http").Handler(), slog.LevelWarn)}
	lg("serve").Info("serving", "version", version, "commit", commit, "addr", addr, "root", root,
		"forgejo", src != nil, "refresh", refresh, "latest_every", latestEvery,
		"access_log", opt.AccessLog, "trust_proxy", opt.TrustProxy)
	err := srv.ListenAndServe()
	lg("serve").Error("server stopped", "err", err)
	return err
}

// localTimeJS rewrites every <time datetime> of the page in the browser's time zone. It is the only script the
// page may run: the CSP allows exactly its hash. Without it the server's own zone stays (the text of the element).
const localTimeJS = `for(const t of document.querySelectorAll("time[datetime]")){const d=new Date(t.dateTime);if(isNaN(d))continue;` +
	`const o={year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",hourCycle:"h23",timeZoneName:"short"};` +
	`if(t.hasAttribute("data-sec"))o.second="2-digit";const p={};` +
	`for(const x of new Intl.DateTimeFormat("en-GB",o).formatToParts(d))p[x.type]=x.value;` +
	`t.textContent=p.year+"-"+p.month+"-"+p.day+" "+p.hour+":"+p.minute+(p.second?":"+p.second:"")+" "+p.timeZoneName;t.title=t.dateTime}`

var pageCSP = func() string {
	h := sha256.Sum256([]byte(localTimeJS))
	return "default-src 'none'; style-src 'unsafe-inline'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(h[:]) +
		"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()

// handler serves the page, the JSON and /healthz: GET and HEAD only, with headers that forbid framing, content
// sniffing and every script except localTimeJS (the page is plain HTML and inline CSS).
func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handlePage)
	mux.HandleFunc("/api/status", s.handleJSON)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", pageCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *server) loop() {
	var lastLatest time.Time
	for {
		withLatest := lastLatest.IsZero() || time.Since(lastLatest) >= s.latestEvery
		s.collect(withLatest)
		if withLatest {
			lastLatest = time.Now()
		}
		time.Sleep(s.refresh)
	}
}

// collect builds a new snapshot. Latest versions are looked up only when withLatest is set (they need the network).
func (s *server) collect(withLatest bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	start := time.Now()
	var errs []string
	if s.src != nil {
		if _, err := s.src.Sync(ctx); err != nil {
			errs = append(errs, err.Error()) // keep showing the last good copy
		}
	}
	rels, miss, derrs := Discover(s.root)
	for _, e := range derrs {
		errs = append(errs, e.Error())
	}
	if err := FillInstalled(ctx, rels); err != nil {
		errs = append(errs, "helm list: "+err.Error())
	}
	FillImages(ctx, rels)
	if err := fillWorkloads(ctx, rels); err != nil {
		errs = append(errs, "workloads: "+err.Error())
	}
	nodes, err := kubectlNodes(ctx)
	if err != nil {
		errs = append(errs, "nodes: "+err.Error())
	}

	if withLatest {
		lstart := time.Now()
		for _, e := range ensureRepos(ctx, rels) {
			errs = append(errs, e)
		}
		fillLatestByRepo(ctx, rels, filepath.Join(os.TempDir(), "helm-menu-repos"))
		m := map[string]latestEntry{}
		for _, r := range rels {
			m[r.Chart] = latestEntry{r.Latest, r.LatestErr}
		}
		v, kerr := k3sStable(ctx)
		k := latestEntry{version: v}
		if kerr != nil {
			k.err = kerr.Error()
		}
		s.mu.Lock()
		s.latest, s.k3s = m, k
		s.snap.LatestUpdated = time.Now()
		s.mu.Unlock()
		up, failed := 0, 0
		for _, r := range rels {
			if upgradable(r) {
				up++
			}
			if r.LatestErr != "" {
				failed++
				lg("helm").Debug("latest version not found", "release", r.Key(), "chart", r.Chart, "err", r.LatestErr)
			}
		}
		lg("serve").Info("latest versions looked up", "charts", len(m), "upgrades", up, "failed", failed,
			"k3s", v, "k3s_err", k.err, "duration", time.Since(lstart).Round(time.Millisecond))
	}
	for i := range errs {
		errs[i] = redactURLs(errs[i])
	}
	s.logErrors(errs)
	lg("serve").Debug("collected", "releases", len(rels), "missing", len(miss), "nodes", len(nodes), "errors", len(errs),
		"with_latest", withLatest, "duration", time.Since(start).Round(time.Millisecond))

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range rels {
		if e, ok := s.latest[rels[i].Chart]; ok {
			rels[i].Latest, rels[i].LatestErr = e.version, e.err
		}
	}
	s.snap.Updated = time.Now()
	s.snap.Commit = worktreeCommit(s.root)
	s.snap.Releases, s.snap.Missing, s.snap.Nodes = rels, miss, nodes
	s.snap.K3sLatest, s.snap.K3sErr = s.k3s.version, s.k3s.err
	s.snap.Errors = errs
}

// statusJSON is what /api/status shows: the columns and notes of the page, nothing more. Not the whole Release:
// its args, pre / post commands and folder paths can hold secrets or tell how the cluster is set up.
type statusJSON struct {
	Updated       time.Time     `json:"updated"`
	LatestUpdated time.Time     `json:"latestUpdated"`
	Commit        string        `json:"commit"`
	Releases      []releaseJSON `json:"releases"`
	Missing       []missingJSON `json:"missing"`
	Nodes         []NodeInfo    `json:"nodes"`
	K3sLatest     string        `json:"k3sLatest"`
	K3sErr        string        `json:"k3sErr,omitempty"`
	Errors        []string      `json:"errors"`
}

type releaseJSON struct {
	Folder     string     `json:"folder"`
	Name       string     `json:"name"`
	Namespace  string     `json:"namespace"`
	Chart      string     `json:"chart"`
	Repo       string     `json:"repo,omitempty"`
	Pinned     string     `json:"pinned,omitempty"`
	Installed  string     `json:"installed,omitempty"`
	AppVersion string     `json:"appVersion,omitempty"`
	Status     string     `json:"status"`
	Latest     string     `json:"latest,omitempty"`
	LatestErr  string     `json:"latestErr,omitempty"`
	Images     []string   `json:"images,omitempty"`
	Risks      []string   `json:"risks,omitempty"`
	Workloads  []Workload `json:"workloads,omitempty"`
}

type missingJSON struct {
	Folder string   `json:"folder"`
	Values []string `json:"values"`
}

func publicStatus(s Snapshot) statusJSON {
	out := statusJSON{Updated: s.Updated, LatestUpdated: s.LatestUpdated, Commit: s.Commit, Nodes: s.Nodes,
		K3sLatest: s.K3sLatest, K3sErr: redactURLs(s.K3sErr), Releases: []releaseJSON{}, Missing: []missingJSON{},
		Errors: []string{}}
	for _, r := range s.Releases {
		out.Releases = append(out.Releases, releaseJSON{Folder: r.Folder, Name: r.Name, Namespace: r.Namespace,
			Chart: redactURLs(r.Chart), Repo: redactURLs(r.Repo), Pinned: r.Version, Installed: r.Installed,
			AppVersion: r.AppVersion, Status: r.Status, Latest: r.Latest, LatestErr: redactURLs(r.LatestErr),
			Images: r.Images, Risks: r.Risks, Workloads: r.Workloads})
	}
	for _, m := range s.Missing {
		out.Missing = append(out.Missing, missingJSON{Folder: m.Folder, Values: m.Values})
	}
	for _, e := range s.Errors {
		out.Errors = append(out.Errors, redactURLs(e))
	}
	return out
}

// logErrors writes the errors of a cycle once: warn when one appears, info when it is gone. The same error every
// minute would only bury the rest of the log.
func (s *server) logErrors(errs []string) {
	now := map[string]bool{}
	for _, e := range errs {
		now[e] = true
		if !s.lastErrs[e] {
			lg("serve").Warn("collect error", "err", e)
		}
	}
	for e := range s.lastErrs {
		if !now[e] {
			lg("serve").Info("collect error cleared", "err", e)
		}
	}
	s.lastErrs = now
}

func (s *server) current() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

func (s *server) handleJSON(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(publicStatus(s.current())); err != nil {
		lg("http").Debug("status JSON not sent", "err", err)
	}
}

func (s *server) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	var buf bytes.Buffer
	pd := pageData(s.current())
	pd.RefreshSec, pd.RefreshText = pageRefresh(s.refresh)
	if err := pageTmpl.Execute(&buf, pd); err != nil {
		lg("http").Error("page render failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

// ---- data sources ----

// ensureRepos adds the helm repos named in helm.yaml (`repo:`) and refreshes their indexes one at a time:
// `helm repo update` without names downloads and parses every index at once, too much memory for a small pod.
func ensureRepos(ctx context.Context, rels []Release) []string {
	var errs []string
	var names []string
	added := map[string]bool{}
	for _, r := range rels {
		name := r.RepoName()
		if name == "" || r.Repo == "" || r.IsOCI() || added[name] {
			continue
		}
		added[name] = true
		names = append(names, name)
		if _, err := helmOutput(ctx, "repo", "add", "--force-update", name, r.Repo); err != nil {
			errs = append(errs, err.Error())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := helmOutput(ctx, "repo", "update", name); err != nil {
			errs = append(errs, err.Error())
		}
	}
	return errs
}

// fillLatestByRepo looks up the latest chart versions with one `helm search repo <repo>/` per repository, one at a
// time, each with a repositories file that lists only that repository: helm then loads one index instead of all of
// them (several MB to tens of MB each). OCI charts are looked up one by one with `helm show chart`.
func fillLatestByRepo(ctx context.Context, rels []Release, dir string) {
	byRepo := map[string][]int{}
	urls := map[string]string{}
	var names []string
	for i := range rels {
		r := rels[i]
		if r.IsOCI() {
			c, cancel := context.WithTimeout(ctx, 60*time.Second)
			v, err := LatestVersion(c, r)
			cancel()
			setLatest(&rels[i], v, err)
			continue
		}
		name := r.RepoName()
		if _, ok := byRepo[name]; !ok {
			names = append(names, name)
		}
		byRepo[name] = append(byRepo[name], i)
		if r.Repo != "" {
			urls[name] = r.Repo
		}
	}
	sort.Strings(names)
	_ = os.MkdirAll(dir, 0o700)
	for _, name := range names {
		idx := byRepo[name]
		versions, err := searchRepo(ctx, dir, name, urls[name])
		for _, i := range idx {
			if err != nil {
				setLatest(&rels[i], "", err)
				continue
			}
			v, ok := versions[rels[i].Chart]
			if !ok {
				setLatest(&rels[i], "", fmt.Errorf("chart %s not found in %s", rels[i].Chart, urls[name]))
				continue
			}
			setLatest(&rels[i], v, nil)
		}
	}
}

func setLatest(r *Release, v string, err error) {
	r.Latest, r.LatestErr = v, ""
	if err != nil {
		r.LatestErr = redactURLs(err.Error())
	}
}

// searchRepo returns chart -> newest version for one repository (its index must be in the helm cache).
func searchRepo(ctx context.Context, dir, name, url string) (map[string]string, error) {
	if url == "" {
		return nil, fmt.Errorf("no repo: URL for %s in helm.yaml", name)
	}
	cfg, err := yaml.Marshal(map[string]any{"apiVersion": "", "repositories": []map[string]string{{"name": name, "url": url}}})
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(file, cfg, 0o600); err != nil {
		return nil, err
	}
	c, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := helmOutputEnv(c, []string{"HELM_REPOSITORY_CONFIG=" + file}, "search", "repo", name+"/", "-o", "json")
	if err != nil {
		return nil, err
	}
	var res []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, x := range res {
		m[x.Name] = x.Version
	}
	return m, nil
}

// ManifestWorkloads lists the Deployments, StatefulSets and DaemonSets of a release manifest.
func ManifestWorkloads(manifest []byte, namespace string) []Workload {
	var out []Workload
	dec := yaml.NewDecoder(bytes.NewReader(manifest))
	for {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name      string `yaml:"name"`
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
		}
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue // a broken document; the rest of the stream may still parse
		}
		switch doc.Kind {
		case "Deployment", "StatefulSet", "DaemonSet":
			ns := doc.Metadata.Namespace
			if ns == "" {
				ns = namespace
			}
			out = append(out, Workload{Kind: doc.Kind, Namespace: ns, Name: doc.Metadata.Name})
		}
	}
	return out
}

// workloadStatus is the part of a Deployment / StatefulSet / DaemonSet that tells its readiness.
type workloadStatus struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		Replicas *int `json:"replicas"`
	} `json:"spec"`
	Status struct {
		ReadyReplicas          int `json:"readyReplicas"`
		DesiredNumberScheduled int `json:"desiredNumberScheduled"`
		NumberReady            int `json:"numberReady"`
	} `json:"status"`
}

// readiness returns ready and desired pods.
func (w workloadStatus) readiness() (int, int) {
	if w.Kind == "DaemonSet" {
		return w.Status.NumberReady, w.Status.DesiredNumberScheduled
	}
	desired := 1
	if w.Spec.Replicas != nil {
		desired = *w.Spec.Replicas
	}
	return w.Status.ReadyReplicas, desired
}

// applyWorkloadStatus fills Ready / Desired / Found of the releases' workloads.
func applyWorkloadStatus(rels []Release, items []workloadStatus) {
	byKey := map[string]workloadStatus{}
	for _, it := range items {
		byKey[it.Kind+"/"+it.Metadata.Namespace+"/"+it.Metadata.Name] = it
	}
	for i := range rels {
		for j := range rels[i].Workloads {
			w := &rels[i].Workloads[j]
			it, ok := byKey[w.Kind+"/"+w.Namespace+"/"+w.Name]
			w.Found = ok
			if ok {
				w.Ready, w.Desired = it.readiness()
			}
		}
	}
}

func fillWorkloads(ctx context.Context, rels []Release) error {
	out, err := cmdOutput(ctx, "kubectl", "", nil, "kubectl", "get", "deployments,statefulsets,daemonsets", "-A", "-o", "json")
	if err != nil {
		return cmdErr("kubectl get deployments,statefulsets,daemonsets", err)
	}
	var list struct {
		Items []workloadStatus `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return err
	}
	applyWorkloadStatus(rels, list.Items)
	return nil
}

func kubectlNodes(ctx context.Context) ([]NodeInfo, error) {
	out, err := cmdOutput(ctx, "kubectl", "", nil, "kubectl", "get", "nodes", "-o", "json")
	if err != nil {
		return nil, cmdErr("kubectl get nodes", err)
	}
	return parseNodes(out)
}

func parseNodes(data []byte) ([]NodeInfo, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
				NodeInfo struct {
					KubeletVersion string `json:"kubeletVersion"`
					OSImage        string `json:"osImage"`
					Architecture   string `json:"architecture"`
				} `json:"nodeInfo"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	var nodes []NodeInfo
	for _, it := range list.Items {
		n := NodeInfo{Name: it.Metadata.Name, Kubelet: it.Status.NodeInfo.KubeletVersion,
			OS: it.Status.NodeInfo.OSImage, Arch: it.Status.NodeInfo.Architecture}
		var roles []string
		for l := range it.Metadata.Labels {
			if r, ok := strings.CutPrefix(l, "node-role.kubernetes.io/"); ok && r != "" {
				roles = append(roles, r)
			}
		}
		sort.Strings(roles)
		n.Roles = strings.Join(roles, ",")
		if n.Roles == "" {
			n.Roles = "worker"
		}
		for _, c := range it.Status.Conditions {
			if c.Type == "Ready" {
				n.Ready = c.Status == "True"
			}
		}
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return naturalLess(nodes[i].Name, nodes[j].Name) })
	return nodes, nil
}

// k3sChannelURL answers with a redirect to the GitHub release of the latest stable K3s.
var k3sChannelURL = "https://update.k3s.io/v1-release/channels/stable"

func k3sStable(ctx context.Context) (string, error) {
	client := &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k3sChannelURL, nil)
	if err != nil {
		return "", err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		lg("serve").Debug("k3s channel request failed", "url", k3sChannelURL, "err", err)
		return "", err
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	lg("serve").Debug("k3s channel", "url", k3sChannelURL, "status", resp.StatusCode, "location", loc,
		"duration", time.Since(start).Round(time.Millisecond))
	if loc == "" {
		return "", fmt.Errorf("k3s channel: no redirect (HTTP %d)", resp.StatusCode)
	}
	return filepath.Base(loc), nil
}

// naturalLess compares names with numbers by value: node3 < node12.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digitsPrefix(a), digitsPrefix(b)
		if da != "" && db != "" {
			if len(strings.TrimLeft(da, "0")) != len(strings.TrimLeft(db, "0")) {
				return len(strings.TrimLeft(da, "0")) < len(strings.TrimLeft(db, "0"))
			}
			if da != db {
				return strings.TrimLeft(da, "0") < strings.TrimLeft(db, "0")
			}
			a, b = a[len(da):], b[len(db):]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitsPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// worktreeCommit returns the commit of a git-sync worktree: the root is (inside) a symlink to .worktrees/<sha>.
func worktreeCommit(root string) string {
	p, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if shaRe.MatchString(part) {
			return part[:7]
		}
	}
	return ""
}

func cmdErr(what string, err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("%s: %s", what, strings.TrimSpace(string(ee.Stderr)))
	}
	return fmt.Errorf("%s: %w", what, err)
}

// ---- page ----

type pageRow struct {
	Folder, Name, Namespace, Installed, Pinned, Latest, Status, Pods string
	LatestClass, StatusClass, PodsClass, PinnedClass                 string
	LatestTitle                                                      string
}

type pageNode struct {
	Name, Roles, Ready, Kubelet, OS, Arch string
	ReadyClass, KubeletClass              string
}

type page struct {
	Version, Updated, LatestUpdated, Commit string
	UpdatedISO, LatestUpdatedISO            string // RFC 3339 in UTC, for <time datetime>
	RefreshSec                              int    // the page reloads itself as often as the data is collected
	RefreshText                             string // the same, for people: "1m", "15m", "1h30m"
	Rows                                    []pageRow
	Nodes                                   []pageNode
	K3sLatest, K3sClass, K3sNote            string
	Upgrades, NotReady, Total               int
	Notes                                   []string
	Errors                                  []string
}

// pageRefresh is the page's own reload interval: the --refresh of the data (no use reloading more often), at least
// 10 s; 0 (not set, as in tests) means 1 minute.
func pageRefresh(d time.Duration) (int, string) {
	if d <= 0 {
		d = time.Minute
	}
	d = max(d.Round(time.Second), 10*time.Second)
	text := d.String() // 15m0s → 15m, 1h0m0s → 1h
	for _, z := range []string{"m0s", "h0m"} {
		if strings.HasSuffix(text, z) {
			text = strings.TrimSuffix(text, z[1:])
		}
	}
	return int(d / time.Second), text
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// latestClass, pinnedClass and statusClass say how a cell is coloured, the same on the status page and in --list:
// ok (green), warn (yellow), err (red), dim (grey) or "" (plain).
func latestClass(r Release) string {
	switch {
	case r.LatestErr != "":
		return "err"
	case upgradable(r):
		return "warn"
	}
	return "dim"
}

func pinnedClass(r Release) string {
	if r.Version != "" && r.Installed != "" && r.Version != r.Installed {
		return "warn"
	}
	return ""
}

func statusClass(status string) string {
	switch status {
	case "deployed":
		return "ok"
	case "not installed":
		return "dim"
	}
	return "err"
}

// podsCell sums the readiness of a release's workloads.
func podsCell(r Release) (string, string) {
	if r.Installed == "" {
		return "-", "dim"
	}
	if len(r.Workloads) == 0 {
		return "-", "dim"
	}
	ready, desired, missing := 0, 0, 0
	for _, w := range r.Workloads {
		if !w.Found {
			missing++
			continue
		}
		ready += w.Ready
		desired += w.Desired
	}
	cell := fmt.Sprintf("%d/%d", ready, desired)
	switch {
	case missing > 0:
		return cell + fmt.Sprintf(" (%d missing)", missing), "err"
	case ready < desired:
		return cell, "warn"
	}
	return cell, "ok"
}

func pageData(s Snapshot) page {
	p := page{Version: versionString(), Commit: s.Commit, K3sLatest: dashIfEmpty(s.K3sLatest), Errors: s.Errors}
	if !s.Updated.IsZero() {
		// the server's zone as the text (no script), UTC in datetime: localTimeJS shows the browser's zone
		p.Updated, p.UpdatedISO = s.Updated.Local().Format("2006-01-02 15:04:05 MST"), s.Updated.UTC().Format(time.RFC3339)
	}
	if !s.LatestUpdated.IsZero() {
		p.LatestUpdated, p.LatestUpdatedISO = s.LatestUpdated.Local().Format("2006-01-02 15:04 MST"), s.LatestUpdated.UTC().Format(time.RFC3339)
	}
	for _, r := range s.Releases {
		row := pageRow{Folder: r.Folder, Name: r.Name, Namespace: r.Namespace,
			Installed: dashIfEmpty(r.Installed), Pinned: dashIfEmpty(r.Version), Status: dashIfEmpty(r.Status)}
		row.Latest, row.LatestClass, row.LatestTitle = latestCell(r), latestClass(r), r.LatestErr
		if upgradable(r) {
			p.Upgrades++
		}
		row.PinnedClass, row.StatusClass = pinnedClass(r), statusClass(r.Status)
		row.Pods, row.PodsClass = podsCell(r)
		if row.PodsClass == "warn" || row.PodsClass == "err" || row.StatusClass == "err" {
			p.NotReady++
		}
		p.Rows = append(p.Rows, row)
		for _, rk := range r.Risks {
			p.Notes = append(p.Notes, fmt.Sprintf("! %s: %s", r.Name, rk))
		}
		if r.ImageMismatch() {
			p.Notes = append(p.Notes, fmt.Sprintf("⚠ %s: chart app %s, but running %s (image tag set in values)",
				r.Name, r.AppVersion, strings.Join(r.MainImages(), ", ")))
		}
	}
	p.Total = len(s.Releases)
	for _, m := range s.Missing {
		p.Notes = append(p.Notes, fmt.Sprintf("? %s: values without %s", m.Folder, DescriptorFile))
	}
	k3sLatest := strings.TrimPrefix(s.K3sLatest, "v")
	for _, n := range s.Nodes {
		pn := pageNode{Name: n.Name, Roles: n.Roles, Kubelet: n.Kubelet, OS: n.OS, Arch: n.Arch, Ready: "Ready", ReadyClass: "ok"}
		if !n.Ready {
			pn.Ready, pn.ReadyClass = "NotReady", "err"
			p.NotReady++
		}
		pn.KubeletClass = "dim"
		if k3sLatest != "" && strings.TrimPrefix(n.Kubelet, "v") != k3sLatest {
			pn.KubeletClass = "warn"
			p.K3sClass, p.K3sNote = "warn", "↑ nodes behind the stable channel"
		}
		p.Nodes = append(p.Nodes, pn)
	}
	if s.K3sErr != "" {
		p.K3sClass, p.K3sNote = "err", s.K3sErr
	}
	return p
}

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="{{.RefreshSec}}">
<title>cluster status</title>
<style>
:root { color-scheme: dark; }
body { margin: 0; background: #0d1117; color: #c9d1d9; font: 11px/1.4 ui-monospace, "SF Mono", Menlo, "DejaVu Sans Mono", monospace; }
.term { max-width: 1400px; margin: 16px auto; border: 1px solid #30363d; border-radius: 8px; overflow: hidden; background: #010409; }
.bar { background: #161b22; padding: 6px 12px; color: #8b949e; border-bottom: 1px solid #30363d; }
.bar b { color: #c9d1d9; font-weight: normal; }
.dots span { display: inline-block; width: 11px; height: 11px; border-radius: 50%; margin-right: 5px; vertical-align: -1px; }
pre { margin: 0; padding: 12px 16px; white-space: pre; overflow-x: auto; }
table { border-collapse: collapse; }
td, th { padding: 0 2ch 0 0; text-align: left; white-space: nowrap; font-weight: normal; }
th { color: #8b949e; }
h2 { font-size: 11px; font-weight: normal; color: #58a6ff; margin: 14px 0 2px; }
.prompt { color: #3fb950; } .ok { color: #3fb950; } .warn { color: #d29922; } .err { color: #f85149; } .dim { color: #6e7681; }
.sum span { margin-right: 3ch; }
.cursor { display: inline-block; width: 1ch; height: 1.2em; vertical-align: text-bottom; background: #c9d1d9; animation: blink 1.06s steps(1) infinite; }
@keyframes blink { 50% { opacity: 0; } }
@media (prefers-reduced-motion: reduce) { .cursor { animation: none; } }
</style>
</head>
<body>
<div class="term">
<div class="bar"><span class="dots"><span style="background:#f85149"></span><span style="background:#d29922"></span><span style="background:#3fb950"></span></span>
<b>cluster status</b> — {{.Version}}</div>
<pre><span class="prompt">$</span> helm-menu --serve <span class="dim"># read only, refreshes every {{.RefreshText}}</span>
<span class="sum"><span>releases: {{.Total}}</span><span class="{{if .Upgrades}}warn{{else}}ok{{end}}">upgrades: {{.Upgrades}}</span><span class="{{if .NotReady}}err{{else}}ok{{end}}">not ready: {{.NotReady}}</span></span>
<span class="dim">updated <time datetime="{{.UpdatedISO}}" data-sec>{{.Updated}}</time>{{if .LatestUpdated}} · latest versions <time datetime="{{.LatestUpdatedISO}}">{{.LatestUpdated}}</time>{{end}}{{if .Commit}} · repo {{.Commit}}{{end}}</span>
<h2>## releases</h2><table>
<tr><th>FOLDER</th><th>RELEASE</th><th>NAMESPACE</th><th>INSTALLED</th><th>PINNED</th><th>LATEST</th><th>STATUS</th><th>PODS</th></tr>
{{range .Rows}}<tr><td>{{.Folder}}</td><td>{{.Name}}</td><td class="dim">{{.Namespace}}</td><td>{{.Installed}}</td><td class="{{.PinnedClass}}">{{.Pinned}}</td><td class="{{.LatestClass}}"{{if .LatestTitle}} title="{{.LatestTitle}}"{{end}}>{{.Latest}}</td><td class="{{.StatusClass}}">{{.Status}}</td><td class="{{.PodsClass}}">{{.Pods}}</td></tr>
{{end}}</table><h2>## nodes</h2><span class="dim">k3s stable channel:</span> <span class="{{.K3sClass}}">{{.K3sLatest}}</span>{{if .K3sNote}} <span class="{{.K3sClass}}">{{.K3sNote}}</span>{{end}}
<table>
<tr><th>NAME</th><th>ROLES</th><th>STATUS</th><th>VERSION</th><th>ARCH</th><th>OS</th></tr>
{{range .Nodes}}<tr><td>{{.Name}}</td><td class="dim">{{.Roles}}</td><td class="{{.ReadyClass}}">{{.Ready}}</td><td class="{{.KubeletClass}}">{{.Kubelet}}</td><td class="dim">{{.Arch}}</td><td class="dim">{{.OS}}</td></tr>
{{end}}</table>{{if .Notes}}<h2>## notes</h2>{{range .Notes}}<span class="warn">{{.}}</span>
{{end}}{{end}}{{if .Errors}}<h2>## errors</h2>{{range .Errors}}<span class="err">{{.}}</span>
{{end}}{{end}}<span class="prompt">$</span> <span class="cursor"></span></pre>
</div>
<script>` + localTimeJS + `</script>
</body>
</html>
`))
