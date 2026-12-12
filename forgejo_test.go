package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeForgejo serves the three API calls ForgejoSource uses, for one repository org/infra.
type fakeForgejo struct {
	mu      sync.Mutex
	sha     string
	files   map[string]string // path -> content
	token   string
	pageLen int // tree entries per page
	raws    int // raw downloads
}

func (f *fakeForgejo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "token "+f.token {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	const base = "/api/v1/repos/org/infra/"
	p, ok := strings.CutPrefix(r.URL.EscapedPath(), base)
	if !ok {
		http.NotFound(w, r)
		return
	}
	switch {
	case p == "branches/main":
		fmt.Fprintf(w, `{"name":"main","commit":{"id":%q}}`, f.sha)
	case p == "git/trees/"+f.sha:
		var paths []string
		for k := range f.files {
			paths = append(paths, k)
		}
		// a sorted list, cut into pages
		for i := range paths {
			for j := i + 1; j < len(paths); j++ {
				if paths[j] < paths[i] {
					paths[i], paths[j] = paths[j], paths[i]
				}
			}
		}
		page := 1
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		from, to := (page-1)*f.pageLen, page*f.pageLen
		if from > len(paths) {
			from = len(paths)
		}
		if to > len(paths) {
			to = len(paths)
		}
		var tree []map[string]string
		for _, x := range paths[from:to] {
			tree = append(tree, map[string]string{"path": x, "type": "blob"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": f.sha, "tree": tree, "truncated": to < len(paths), "page": page, "total_count": len(paths)})
	case strings.HasPrefix(p, "raw/"):
		if r.URL.Query().Get("ref") != f.sha {
			http.Error(w, "wrong ref", http.StatusBadRequest)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, base+"raw/")
		c, ok := f.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f.raws++
		fmt.Fprint(w, c)
	default:
		http.NotFound(w, r)
	}
}

func relYAML(name string) string {
	return "releases:\n  - name: " + name + "\n    namespace: " + name + "\n    chart: repo/" + name + "\n"
}

func TestWanted(t *testing.T) {
	files := []string{"README.md", "infra/db/helm.yaml", "infra/db/values.yml", "infra/db/sub/helm.yaml",
		"apps/web/helm.yaml", "top/helm.yaml", "tools/x/helm.yaml", ".hidden/helm.yaml", "other/helm.yaml"}
	d, v := wanted(files, "")
	if strings.Join(d, " ") != "infra/db/helm.yaml apps/web/helm.yaml top/helm.yaml other/helm.yaml" {
		t.Errorf("descriptors: %v", d)
	}
	if strings.Join(v, " ") != "infra/db/values.yml" {
		t.Errorf("values: %v", v)
	}
	d, _ = wanted([]string{"clusters/main/apps/web/helm.yaml", "clusters/other/x/helm.yaml"}, "clusters/main")
	if strings.Join(d, " ") != "clusters/main/apps/web/helm.yaml" {
		t.Errorf("with prefix: %v", d)
	}
}

func TestForgejoSync(t *testing.T) {
	sha1, sha2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	fake := &fakeForgejo{sha: sha1, token: "t0ken", pageLen: 2, files: map[string]string{
		"README.md":           "x",
		"infra/db/helm.yaml":  relYAML("db"),
		"infra/db/values.yml": "password: never-downloaded",
		"apps/web/helm.yaml":  relYAML("web"),
	}}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	src, err := NewForgejoSource(ts.URL+"/", "org/infra", "main", "", "t0ken", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, err := src.Sync(ctx)
	if err != nil || got != sha1 {
		t.Fatalf("sync 1: %q %v", got, err)
	}
	if fake.raws != 2 {
		t.Errorf("downloads = %d, want only the 2 helm.yaml", fake.raws)
	}
	if b, _ := os.ReadFile(filepath.Join(src.Root(), "infra", "db", "values.yml")); len(b) != 0 {
		t.Errorf("values file content copied: %q", b)
	}
	rels, _, errs := Discover(src.Root())
	if len(errs) > 0 || len(rels) != 2 {
		t.Fatalf("discover: %v %v", rels, errs)
	}
	if c := worktreeCommit(src.Root()); c != sha1[:7] {
		t.Errorf("commit = %q", c)
	}

	// same commit: nothing downloaded
	if _, err := src.Sync(ctx); err != nil || fake.raws != 2 {
		t.Errorf("resync: raws=%d err=%v", fake.raws, err)
	}

	// new commit: a release folder removed, the old copy cleaned up
	fake.mu.Lock()
	fake.sha = sha2
	delete(fake.files, "apps/web/helm.yaml")
	fake.mu.Unlock()
	if got, err := src.Sync(ctx); err != nil || got != sha2 {
		t.Fatalf("sync 2: %q %v", got, err)
	}
	if rels, _, _ := Discover(src.Root()); len(rels) != 1 {
		t.Errorf("after the new commit: %d releases", len(rels))
	}
	if _, err := os.Stat(filepath.Join(src.Dir, sha1)); !os.IsNotExist(err) {
		t.Errorf("old copy kept: %v", err)
	}

	// API down / bad token: an error, the last copy stays
	src.Token = "wrong"
	fake.mu.Lock()
	fake.sha = sha1
	fake.mu.Unlock()
	got, err = src.Sync(ctx)
	if err == nil || got != sha2 || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad token: %q %v", got, err)
	}
	if rels, _, _ := Discover(src.Root()); len(rels) != 1 {
		t.Errorf("last copy lost")
	}
}

func TestNewForgejoSourceRepo(t *testing.T) {
	for _, bad := range []string{"", "org", "org/", "/x", "a/b/c"} {
		if _, err := NewForgejoSource("https://x", bad, "", "", "", t.TempDir()); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNewForgejoSourceTokenTrimmed(t *testing.T) {
	src, err := NewForgejoSource("https://x", "org/infra", "", "", " t0ken\n", t.TempDir())
	if err != nil || src.Token != "t0ken" {
		t.Errorf("token %q, %v", src.Token, err)
	}
}

// A release deployed by Argo CD needs its Application manifest in the mirror too (the status page read
// "argocd.application: open …/current/addons/traefik/argocd-application.yaml: no such file").
func TestForgejoSyncArgoCD(t *testing.T) {
	sha := strings.Repeat("3", 40)
	bad := strings.Replace(testHelmYAML, "argocd-application.yaml", "../escape.yaml", 1)
	fake := &fakeForgejo{sha: sha, token: "t0ken", pageLen: 100, files: map[string]string{
		"addons/traefik/helm.yaml":               testHelmYAML,
		"addons/traefik/argocd-application.yaml": testApp,
		"addons/traefik/values.yml":              "password: never-downloaded",
		"addons/other/helm.yaml":                 strings.Replace(bad, "name: traefik", "name: other", 1),
		"addons/escape.yaml":                     "never downloaded",
		"addons/missing/helm.yaml":               strings.Replace(testHelmYAML, "name: traefik", "name: missing", 1),
	}}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	src, err := NewForgejoSource(ts.URL, "org/infra", "main", "", "t0ken", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.raws != 4 {
		t.Errorf("downloads = %d, want 3 helm.yaml + 1 Application", fake.raws)
	}
	if b, err := os.ReadFile(filepath.Join(src.Root(), "addons", "traefik", "argocd-application.yaml")); err != nil || string(b) != testApp {
		t.Errorf("Application manifest not mirrored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src.Root(), "addons", "escape.yaml")); !os.IsNotExist(err) {
		t.Errorf("a path out of the folder was downloaded: %v", err)
	}
	rels, _, errs := Discover(src.Root())
	var traefik *Release
	for i := range rels {
		if rels[i].Name == "traefik" {
			traefik = &rels[i]
		}
	}
	if traefik == nil || traefik.ArgoName == "" {
		t.Fatalf("traefik from its Application: %+v (errors %v)", traefik, errs)
	}
	// the broken ones are still reported, as for a local checkout
	if len(errs) != 2 {
		t.Errorf("errors = %v, want the escaping path and the missing manifest", errs)
	}
}
