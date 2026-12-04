package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const testManifest = `---
# Source: x/templates/sa.yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: app
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app
spec:
  template:
    spec:
      containers:
        - image: example/app:1.0
---
apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: agent
  namespace: other
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: things.example.org
`

func TestManifestWorkloads(t *testing.T) {
	got := ManifestWorkloads([]byte(testManifest), "ns1")
	want := []Workload{{Kind: "Deployment", Namespace: "ns1", Name: "app"}, {Kind: "DaemonSet", Namespace: "other", Name: "agent"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("workload %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func intp(i int) *int { return &i }

func TestApplyWorkloadStatus(t *testing.T) {
	rels := []Release{{Workloads: []Workload{
		{Kind: "Deployment", Namespace: "ns1", Name: "app"},
		{Kind: "DaemonSet", Namespace: "other", Name: "agent"},
		{Kind: "StatefulSet", Namespace: "ns1", Name: "gone"},
	}}}
	var dep, ds workloadStatus
	dep.Kind, dep.Metadata.Name, dep.Metadata.Namespace = "Deployment", "app", "ns1"
	dep.Spec.Replicas, dep.Status.ReadyReplicas = intp(2), 1
	ds.Kind, ds.Metadata.Name, ds.Metadata.Namespace = "DaemonSet", "agent", "other"
	ds.Status.DesiredNumberScheduled, ds.Status.NumberReady = 12, 12
	applyWorkloadStatus(rels, []workloadStatus{dep, ds})
	w := rels[0].Workloads
	if !w[0].Found || w[0].Ready != 1 || w[0].Desired != 2 {
		t.Errorf("deployment: %+v", w[0])
	}
	if !w[1].Found || w[1].Ready != 12 || w[1].Desired != 12 {
		t.Errorf("daemonset: %+v", w[1])
	}
	if w[2].Found {
		t.Errorf("missing statefulset reported found: %+v", w[2])
	}
	if cell, class := podsCell(Release{Installed: "1.0", Workloads: w}); cell != "13/14 (1 missing)" || class != "err" {
		t.Errorf("podsCell = %q %q", cell, class)
	}
	if cell, class := podsCell(Release{Installed: "1.0", Workloads: w[1:2]}); cell != "12/12" || class != "ok" {
		t.Errorf("podsCell = %q %q", cell, class)
	}
	if cell, class := podsCell(Release{Installed: "1.0", Workloads: w[0:1]}); cell != "1/2" || class != "warn" {
		t.Errorf("podsCell = %q %q", cell, class)
	}
}

func TestParseNodes(t *testing.T) {
	data := `{"items":[
 {"metadata":{"name":"n2","labels":{"node-role.kubernetes.io/control-plane":"true","node-role.kubernetes.io/master":"true"}},
  "status":{"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.37.2+k3s1","osImage":"Debian","architecture":"arm64"}}},
 {"metadata":{"name":"n1","labels":{}},
  "status":{"conditions":[{"type":"Ready","status":"Unknown"}],"nodeInfo":{"kubeletVersion":"v1.37.1+k3s1","osImage":"Ubuntu","architecture":"amd64"}}}]}`
	nodes, err := parseNodes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || nodes[0].Name != "n1" || nodes[0].Ready || nodes[0].Roles != "worker" {
		t.Errorf("n1: %+v", nodes)
	}
	if nodes[1].Roles != "control-plane,master" || !nodes[1].Ready {
		t.Errorf("n2: %+v", nodes[1])
	}
}

func TestK3sStable(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://github.com/k3s-io/k3s/releases/tag/v1.37.2+k3s1", http.StatusFound)
	}))
	defer ts.Close()
	old := k3sChannelURL
	k3sChannelURL = ts.URL
	defer func() { k3sChannelURL = old }()
	v, err := k3sStable(context.Background())
	if err != nil || v != "v1.37.2+k3s1" {
		t.Fatalf("k3sStable = %q, %v", v, err)
	}
}

func TestWorktreeCommit(t *testing.T) {
	dir := t.TempDir()
	sha := strings.Repeat("ab", 20)
	wt := filepath.Join(dir, ".worktrees", sha)
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "repo")
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}
	if got := worktreeCommit(link); got != sha[:7] {
		t.Errorf("worktreeCommit = %q", got)
	}
	if err := os.MkdirAll(filepath.Join(wt, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := worktreeCommit(filepath.Join(link, "sub")); got != sha[:7] {
		t.Errorf("subfolder: %q", got)
	}
	if got := worktreeCommit(dir); got != "" {
		t.Errorf("plain dir: %q", got)
	}
}

func TestPageRender(t *testing.T) {
	s := Snapshot{
		Updated:   time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC),
		K3sLatest: "v1.37.3+k3s1",
		Releases: []Release{
			{ReleaseSpec: ReleaseSpec{Name: "openebs", Namespace: "openebs", Chart: "openebs/openebs", Version: "4.6.2"},
				Folder: "infra/openebs", Installed: "4.6.2", Status: "deployed", Latest: "4.6.3"},
			{ReleaseSpec: ReleaseSpec{Name: "x", Namespace: "x", Chart: "r/x"}, Folder: "apps/x", Status: "not installed",
				LatestErr: "chart r/x not found <script>"},
		},
		Nodes:  []NodeInfo{{Name: "node3", Ready: true, Kubelet: "v1.37.2+k3s1", Roles: "worker"}},
		Errors: []string{"helm list: boom"},
	}
	srv := &server{snap: s}
	rec := httptest.NewRecorder()
	srv.handlePage(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	for _, want := range []string{"↑ 4.6.3", "upgrades: 1", "infra/openebs", "not ready: 0",
		"nodes behind the stable channel", "helm list: boom", "&lt;script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("page has no %q", want)
		}
	}
	if strings.Count(body, "<script>") != 1 || !strings.Contains(body, "<script>"+localTimeJS+"</script>") {
		t.Error("error text not escaped, or the page script differs from localTimeJS (its CSP hash would not match)")
	}
	if !strings.Contains(body, `<time datetime="2026-12-04T17:00:00Z" data-sec>`) {
		t.Errorf("no <time datetime> in UTC for the update time")
	}
	rec = httptest.NewRecorder()
	srv.handleJSON(rec, httptest.NewRequest("GET", "/api/status", nil))
	if !strings.Contains(rec.Body.String(), `"k3sLatest": "v1.37.3+k3s1"`) {
		t.Errorf("json: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.handlePage(rec, httptest.NewRequest("GET", "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("/nope = %d", rec.Code)
	}
}

func TestNaturalLess(t *testing.T) {
	names := []string{"node12", "vm1", "node3", "node4", "node13"}
	sort.Slice(names, func(i, j int) bool { return naturalLess(names[i], names[j]) })
	if got := strings.Join(names, " "); got != "node3 node4 node12 node13 vm1" {
		t.Errorf("got %s", got)
	}
}

func TestHandlerHardening(t *testing.T) {
	h := (&server{}).handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz = %d", rec.Code)
	}
	for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if rec.Header().Get(k) == "" {
			t.Errorf("no %s header", k)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	sum := sha256.Sum256([]byte(localTimeJS))
	want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';"
	if !strings.Contains(csp, want) || strings.Contains(csp, "unsafe-eval") || strings.Count(csp, "unsafe-inline") != 1 ||
		!strings.Contains(csp, "style-src 'unsafe-inline'") {
		t.Errorf("CSP must allow only the local-time script by hash: %s", csp)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader("x")))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST / = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// fakeHelm puts a helm stub on PATH that logs each call (args + the repositories file it was given) and answers
// `search repo` and `show chart`.
func fakeHelm(t *testing.T) (logFile string) {
	t.Helper()
	dir := t.TempDir()
	logFile = filepath.Join(dir, "calls.log")
	script := `#!/bin/sh
echo "$* | cfg=$(cat "$HELM_REPOSITORY_CONFIG" 2>/dev/null | tr '\n' ' ')" >> "` + logFile + `"
case "$1 $2" in
  "search repo") case "$3" in
      argo/) echo '[{"name":"argo/argo-cd","version":"9.1.0"},{"name":"argo/argo-workflows","version":"1.0.0"}]' ;;
      *) echo '[]' ;;
    esac ;;
  "show chart") printf 'name: x\nversion: 2.0.0\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "helm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logFile
}

func TestFillLatestByRepo(t *testing.T) {
	logFile := fakeHelm(t)
	rels := []Release{
		{ReleaseSpec: ReleaseSpec{Name: "cd", Chart: "argo/argo-cd", Repo: "https://argo.example.org"}},
		{ReleaseSpec: ReleaseSpec{Name: "wf", Chart: "argo/argo-workflows", Repo: "https://argo.example.org"}},
		{ReleaseSpec: ReleaseSpec{Name: "x", Chart: "other/x", Repo: "https://other.example.org"}},
		{ReleaseSpec: ReleaseSpec{Name: "y", Chart: "norepo/y"}},
		{ReleaseSpec: ReleaseSpec{Name: "o", Chart: "oci://registry.example.org/charts/o"}},
	}
	if errs := ensureRepos(context.Background(), rels); len(errs) > 0 {
		t.Fatal(errs)
	}
	fillLatestByRepo(context.Background(), rels, t.TempDir())
	if rels[0].Latest != "9.1.0" || rels[1].Latest != "1.0.0" {
		t.Errorf("argo: %+v %+v", rels[0], rels[1])
	}
	if rels[2].Latest != "" || !strings.Contains(rels[2].LatestErr, "not found") {
		t.Errorf("other: %q %q", rels[2].Latest, rels[2].LatestErr)
	}
	if !strings.Contains(rels[3].LatestErr, "no repo: URL") {
		t.Errorf("norepo: %q", rels[3].LatestErr)
	}
	if rels[4].Latest != "2.0.0" {
		t.Errorf("oci: %+v", rels[4])
	}
	b, _ := os.ReadFile(logFile)
	log := string(b)
	for _, want := range []string{"repo update argo |", "repo update other |", "search repo argo/ -o json | cfg=apiVersion: \"\" repositories:     - name: argo       url: https://argo.example.org"} {
		if !strings.Contains(log, want) {
			t.Errorf("no call %q in:\n%s", want, log)
		}
	}
	if n := strings.Count(log, "search repo argo/"); n != 1 {
		t.Errorf("argo searched %d times, want once", n)
	}
	if strings.Contains(log, "repo update |") {
		t.Errorf("an update of all repositories at once:\n%s", log)
	}
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, "search repo argo/") && strings.Contains(line, "other.example.org") {
			t.Errorf("another repository in the argo search: %s", line)
		}
	}
}

func TestStatusJSONPublicOnly(t *testing.T) {
	s := Snapshot{
		Releases: []Release{{ReleaseSpec: ReleaseSpec{Name: "db", Namespace: "db", Chart: "r/db",
			Repo: "https://bob:s3cret@charts.example.org/", Args: []string{"--set", "pw=s3cret"},
			Pre: []Hook{{Name: "secret", Run: "kubectl create secret generic x --from-literal=pw=s3cret"}}},
			Folder: "apps/db", Dir: "/srv/private/apps/db", Status: "deployed",
			LatestErr: "chart r/db not found in https://bob:s3cret@charts.example.org/"}},
		Errors: []string{"helm repo add: https://bob:s3cret@charts.example.org/ 401"},
	}
	srv := &server{snap: s}
	rec := httptest.NewRecorder()
	srv.handleJSON(rec, httptest.NewRequest("GET", "/api/status", nil))
	body := rec.Body.String()
	for _, bad := range []string{"s3cret", "bob", "/srv/private", "from-literal", "--set"} {
		if strings.Contains(body, bad) {
			t.Errorf("/api/status shows %q:\n%s", bad, body)
		}
	}
	for _, want := range []string{`"repo": "https://redacted@charts.example.org/"`, `"folder": "apps/db"`, `"status": "deployed"`} {
		if !strings.Contains(body, want) {
			t.Errorf("/api/status has no %s:\n%s", want, body)
		}
	}
}

func TestRedactURLs(t *testing.T) {
	got := redactURLs(`Error: looks like "https://u:p@h.example.org/x" is not valid; oci://tok@reg.example.org/c and https://ok.example.org/`)
	want := `Error: looks like "https://redacted@h.example.org/x" is not valid; oci://redacted@reg.example.org/c and https://ok.example.org/`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestPageRefresh(t *testing.T) {
	for _, c := range []struct {
		in   time.Duration
		sec  int
		text string
	}{{0, 60, "1m"}, {time.Minute, 60, "1m"}, {15 * time.Minute, 900, "15m"}, {time.Hour, 3600, "1h"},
		{90 * time.Minute, 5400, "1h30m"}, {2 * time.Second, 10, "10s"}, {45 * time.Second, 45, "45s"}} {
		if sec, text := pageRefresh(c.in); sec != c.sec || text != c.text {
			t.Errorf("pageRefresh(%v) = %d %q, want %d %q", c.in, sec, text, c.sec, c.text)
		}
	}
	srv := &server{refresh: 15 * time.Minute}
	rec := httptest.NewRecorder()
	srv.handlePage(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `<meta http-equiv="refresh" content="900">`) || !strings.Contains(body, "refreshes every 15m") {
		t.Errorf("page does not reload every 15m")
	}
}
