package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rel(name string) string {
	return "releases:\n  - name: " + name + "\n    namespace: " + name + "\n    chart: repo/" + name + "\n"
}

func TestDiscoverGroups(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "top", DescriptorFile), rel("top"))                       // release in the root
	writeFile(t, filepath.Join(d, "infra", "openebs", DescriptorFile), rel("openebs"))      // release in a group
	writeFile(t, filepath.Join(d, "infra", "openebs", "monitoring", "values.yaml"), "x: 1") // depth 3: not scanned
	writeFile(t, filepath.Join(d, "infra", "ceph-csi", "kustomization.yaml"), "")           // no values: ignored
	writeFile(t, filepath.Join(d, "apps", "forgejo", DescriptorFile), rel("forgejo"))
	writeFile(t, filepath.Join(d, "apps", "draft", "values.yml"), "x: 1")          // group with releases: Missing
	writeFile(t, filepath.Join(d, "charts", "error-pages", "values.yaml"), "x: 1") // group without releases: not Missing
	writeFile(t, filepath.Join(d, "loose", "values.yml"), "x: 1")                  // top level: Missing
	writeFile(t, filepath.Join(d, "tools", "x", DescriptorFile), rel("x"))         // skipped
	writeFile(t, filepath.Join(d, "logs", "y", DescriptorFile), rel("y"))          // skipped
	writeFile(t, filepath.Join(d, ".git", "z", DescriptorFile), rel("z"))          // skipped

	rels, miss, errs := Discover(d)
	if len(errs) > 0 {
		t.Fatalf("errors: %v", errs)
	}
	var folders []string
	for _, r := range rels {
		folders = append(folders, r.Folder+"|"+r.Name+"|"+filepath.Base(r.Dir))
	}
	want := []string{"apps/forgejo|forgejo|forgejo", "infra/openebs|openebs|openebs", "top|top|top"}
	if !reflect.DeepEqual(folders, want) {
		t.Errorf("releases = %v, want %v", folders, want)
	}
	var missing []string
	for _, m := range miss {
		missing = append(missing, m.Folder)
	}
	wantMiss := []string{"apps/draft", "loose"}
	if !reflect.DeepEqual(missing, wantMiss) {
		t.Errorf("missing = %v, want %v", missing, wantMiss)
	}
	if !hasReleases(d) {
		t.Error("hasReleases = false for a repo with releases")
	}
	only := t.TempDir()
	writeFile(t, filepath.Join(only, "apps", "a", DescriptorFile), rel("a"))
	if !hasReleases(only) {
		t.Error("hasReleases = false when releases are only inside a group")
	}
}
