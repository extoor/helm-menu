package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinVersion(t *testing.T) {
	src := `# comment kept
releases:
  - name: mariadb-operator-crds
    namespace: mariadb-operator
    chart: mariadb-operator/mariadb-operator-crds
    version: 25.10.2   # pinned
  - name: mariadb-operator
    namespace: mariadb-operator
    chart: mariadb-operator/mariadb-operator
    createNamespace: true
`
	p := filepath.Join(t.TempDir(), "helm.yaml")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := PinVersion(p, "mariadb-operator-crds", "25.11.0")
	if err != nil || old != "25.10.2" {
		t.Fatalf("old=%q err=%v", old, err)
	}
	old, err = PinVersion(p, "mariadb-operator", "25.11.0") // no version line: inserted after chart
	if err != nil || old != "" {
		t.Fatalf("old=%q err=%v", old, err)
	}
	got, _ := os.ReadFile(p)
	want := strings.Replace(src, "version: 25.10.2   # pinned", "version: 25.11.0   # pinned", 1)
	want = strings.Replace(want, "    chart: mariadb-operator/mariadb-operator\n", "    chart: mariadb-operator/mariadb-operator\n    version: 25.11.0\n", 1)
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if _, err := PinVersion(p, "nope", "1"); err == nil {
		t.Fatal("expected error for unknown release")
	}
}
