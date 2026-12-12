package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testApp = `# Argo CD Application of Traefik
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: traefik
  namespace: argocd
spec:
  project: default
  source:
    repoURL: https://traefik.github.io/charts
    chart: traefik
    targetRevision: "43.1.0"   # set by helm-menu
    helm:
      releaseName: traefik
      valuesObject:
        image:
          tag: v3.8.2-p1
  destination:
    server: https://kubernetes.default.svc
    namespace: traefik
  syncPolicy:
    automated:
      prune: true
`

func TestSetTargetRevision(t *testing.T) {
	b, err := SetTargetRevision([]byte(testApp), "43.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "    targetRevision: 43.2.0 # set by helm-menu\n") {
		t.Fatalf("got:\n%s", b)
	}
	if strings.Count(string(b), "\n") != strings.Count(testApp, "\n") || !strings.Contains(string(b), "tag: v3.8.2-p1") {
		t.Fatal("other lines changed")
	}
	plain := "spec:\n  source:\n    targetRevision: 1.0.0\n"
	if b, _ := SetTargetRevision([]byte(plain), "v2.0.0"); string(b) != "spec:\n  source:\n    targetRevision: v2.0.0\n" {
		t.Fatalf("plain: %q", b)
	}
	if _, err := SetTargetRevision([]byte(plain), "1.0; rm -rf /"); err == nil {
		t.Fatal("bad version accepted")
	}
	if _, err := SetTargetRevision([]byte(plain+"    targetRevision: 2\n"), "1.0.0"); err == nil {
		t.Fatal("two targetRevision lines accepted")
	}
	if _, err := SetTargetRevision([]byte("spec: {}\n"), "1.0.0"); err == nil {
		t.Fatal("no targetRevision accepted")
	}
}

func writeArgoFolder(t *testing.T, root, app, helmYAML string) {
	t.Helper()
	dir := filepath.Join(root, "traefik")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "argocd-application.yaml"), []byte(app), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "values.yml"), []byte("x: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DescriptorFile), []byte(helmYAML), 0o644); err != nil {
		t.Fatal(err)
	}
}

const testHelmYAML = `releases:
  - name: traefik
    namespace: traefik
    chart: traefik/traefik
    version: 43.1.0
    argocd:
      application: argocd-application.yaml
`

func TestDiscoverArgoCD(t *testing.T) {
	root := t.TempDir()
	writeArgoFolder(t, root, testApp, testHelmYAML)
	rels, _, errs := Discover(root)
	if len(errs) > 0 || len(rels) != 1 {
		t.Fatalf("rels %v errs %v", rels, errs)
	}
	r := rels[0]
	if !r.IsArgoCD() || r.ArgoName != "traefik" || r.ArgoNamespace != "argocd" || !r.ArgoAutomated || !r.ArgoWait() {
		t.Fatalf("%+v", r)
	}
	if len(r.Values) != 0 {
		t.Fatalf("values files picked up for an Argo CD release: %v", r.Values)
	}

	bad := map[string]string{
		"not an Application": strings.Replace(testApp, "kind: Application", "kind: Deployment", 1),
		"other chart":        strings.Replace(testApp, "chart: traefik", "chart: nginx", 1),
		"no targetRevision":  strings.Replace(testApp, `    targetRevision: "43.1.0"   # set by helm-menu`+"\n", "", 1),
		"bad name":           strings.Replace(testApp, "name: traefik\n  namespace", "name: Traefik_X\n  namespace", 1),
	}
	for name, app := range bad {
		root := t.TempDir()
		writeArgoFolder(t, root, app, testHelmYAML)
		if _, _, errs := Discover(root); len(errs) == 0 {
			t.Errorf("%s: no error", name)
		}
	}
	root = t.TempDir()
	writeArgoFolder(t, root, testApp, strings.Replace(testHelmYAML, "argocd-application.yaml", "../x.yaml", 1))
	if _, _, errs := Discover(root); len(errs) == 0 {
		t.Error("application outside the folder accepted")
	}
}

func TestApplyArgoApp(t *testing.T) {
	var a argoApp
	a.Status.Sync.Status, a.Status.Sync.Revision, a.Status.Health.Status = "Synced", "43.1.0", "Healthy"
	a.Status.Summary.Images = []string{"b:1", "a:2", "b:1"}
	a.Status.Resources = append(a.Status.Resources,
		struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		}{"Deployment", "traefik", "traefik"},
		struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		}{"Service", "traefik", "traefik"})
	var r Release
	applyArgoApp(&r, a)
	if r.Installed != "43.1.0" || r.Status != "deployed" || strings.Join(r.Images, ",") != "a:2,b:1" || len(r.Workloads) != 1 {
		t.Fatalf("%+v", r)
	}
	a.Status.Sync.Status, a.Status.Health.Status = "OutOfSync", "Progressing"
	applyArgoApp(&r, a)
	if r.Status != "argocd OutOfSync/Progressing" {
		t.Fatalf("status %q", r.Status)
	}
}

func TestArgoStages(t *testing.T) {
	root := t.TempDir()
	writeArgoFolder(t, root, testApp, testHelmYAML)
	rels, _, _ := Discover(root)
	r := rels[0]
	logDir := t.TempDir()
	rs, err := newRunState(r, action{version: "43.2.0"}, true, logDir, 120, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.close()
	var names []string
	for _, s := range rs.stages {
		names = append(names, s.name)
	}
	got := strings.Join(names, " | ")
	for _, want := range []string{"render Application, targetRevision 43.2.0", "diff Application", "upgrade: apply Application",
		"wait for Argo CD: 43.2.0, Synced, Healthy", "status"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stage %q missing in %s", want, got)
		}
	}
	if strings.Contains(got, "diff helm") || strings.Contains(got, "upgrade --install") {
		t.Fatalf("helm stages in an Argo CD run: %s", got)
	}
	// the render stage writes a private copy with the target version; the manifest itself is not touched yet
	for _, s := range rs.stages {
		if s.fn != nil {
			if err := s.fn(); err != nil {
				t.Fatal(err)
			}
		}
	}
	matches, _ := filepath.Glob(filepath.Join(logDir, "*-application.yaml"))
	if len(matches) != 1 {
		t.Fatalf("rendered copies: %v", matches)
	}
	b, _ := os.ReadFile(matches[0])
	st, _ := os.Stat(matches[0])
	if !strings.Contains(string(b), "targetRevision: 43.2.0") || st.Mode().Perm() != 0o600 {
		t.Fatalf("rendered copy mode %v:\n%s", st.Mode().Perm(), b)
	}
	if orig, _ := os.ReadFile(r.ArgoFile()); string(orig) != testApp {
		t.Fatal("the manifest changed before the run finished")
	}
	w := argoWaitShell(r, "43.2.0", "15m")
	if !strings.Contains(w, `kubectl -n 'argocd' wait 'application.argoproj.io/traefik' --for=jsonpath='{.status.sync.revision}'='43.2.0'`) {
		t.Fatalf("wait: %s", w)
	}

	// after a successful run both files carry the new version
	rs.finished = false
	changed, err := pinTargetRevisionIfNeeded(r.ArgoFile(), "43.2.0")
	if err != nil || !changed {
		t.Fatalf("pin: %v %v", changed, err)
	}
	if changed, _ := pinTargetRevisionIfNeeded(r.ArgoFile(), "43.2.0"); changed {
		t.Fatal("pin of the same version changed the file again")
	}
}
