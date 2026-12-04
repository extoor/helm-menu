package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewTagAndCompare(t *testing.T) {
	for _, c := range [][3]string{{"2.0.2-slim", "2.5.0", "2.5.0-slim"}, {"v1.4.6", "v1.5.0", "v1.5.0"}, {"1.2", "v1.3.0", "1.3.0"}} {
		if got, ok := NewTag(c[0], c[1]); !ok || got != c[2] {
			t.Errorf("NewTag(%q,%q)=%q,%v want %q", c[0], c[1], got, ok, c[2])
		}
	}
	if !versionLess("2.0.2-slim", "2.5.0") || versionLess("v1.4.6", "v1.2.0") || versionLess("1.2.0", "1.2.0") {
		t.Error("versionLess")
	}
}

func TestAppImageUpgradeApplyRevert(t *testing.T) {
	dir := t.TempDir()
	vals := "image:\n  repository: louislam/uptime-kuma\n  tag: 2.0.2-slim   # pinned\n"
	p := filepath.Join(dir, "values.yml")
	os.WriteFile(p, []byte(vals), 0o644)
	r := Release{ReleaseSpec: ReleaseSpec{Name: "uptime-kuma", Chart: "uptime-kuma/uptime-kuma", Values: []string{"values.yml"}},
		Dir: dir, AppVersion: "2.5.0", Images: []string{"louislam/uptime-kuma:2.0.2-slim"}}
	c, err := AppImageUpgrade(r)
	if err != nil || c == nil || c.New != "2.5.0-slim" {
		t.Fatalf("c=%+v err=%v", c, err)
	}
	if err := c.Apply(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "image:\n  repository: louislam/uptime-kuma\n  tag: 2.5.0-slim   # pinned\n" {
		t.Fatalf("applied: %q", got)
	}
	// someone appends to the file meanwhile: revert must touch only the tag line
	os.WriteFile(p, append(got, []byte("strategy:\n  type: Recreate\n")...), 0o644)
	if err := c.Revert(); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(p)
	if string(got) != vals+"strategy:\n  type: Recreate\n" {
		t.Fatalf("reverted: %q", got)
	}
	// chart default older than what runs -> no downgrade offered
	r.AppVersion = "1.9.0"
	if c, _ := AppImageUpgrade(r); c != nil {
		t.Fatal("must not offer a downgrade")
	}
}
