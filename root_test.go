package main

import (
	"os"
	"path/filepath"
	"testing"
)

func mkRepo(t *testing.T, withRelease bool) string {
	t.Helper()
	d := t.TempDir()
	os.Mkdir(filepath.Join(d, ".git"), 0o755)
	if withRelease {
		os.Mkdir(filepath.Join(d, "app"), 0o755)
		os.WriteFile(filepath.Join(d, "app", DescriptorFile), []byte("releases: []\n"), 0o644)
	}
	return d
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
}

func TestResolveRoot(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(EnvRoot, "")
	repo := mkRepo(t, true)
	other := mkRepo(t, true)
	plain := mkRepo(t, false)

	real := func(p string) string { r, _ := filepath.EvalSymlinks(p); return r }
	same := func(a, b string) bool { return real(a) == real(b) }

	// git root of the cwd (subfolder), with helm.yaml folders
	chdir(t, filepath.Join(repo, "app"))
	if r, src, err := ResolveRoot(""); err != nil || !same(r, repo) || src != "git root of the current directory" {
		t.Fatalf("git: %s %s %v", r, src, err)
	}
	// config file beats git
	if _, err := writeConfigRoot(other); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := ResolveRoot(""); !same(r, other) {
		t.Fatalf("config: %s", r)
	}
	// env beats config, flag beats env
	t.Setenv(EnvRoot, repo)
	if r, src, _ := ResolveRoot(""); !same(r, repo) || src != "$"+EnvRoot {
		t.Fatalf("env: %s %s", r, src)
	}
	if r, src, _ := ResolveRoot(other); !same(r, other) || src != "--root" {
		t.Fatalf("flag: %s %s", r, src)
	}
	// a git repo without helm.yaml folders is not taken; no other source -> error
	t.Setenv(EnvRoot, "")
	os.Remove(configPath())
	chdir(t, plain)
	if r, src, err := ResolveRoot(""); err == nil && src == "git root of the current directory" {
		t.Fatalf("plain git repo must not be used: %s", r)
	}
	if _, _, err := ResolveRoot("/nonexistent/x"); err == nil {
		t.Fatal("expected error for a missing --root")
	}
}

func TestShortHome(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	for in, want := range map[string]string{
		"/home/u":           "~",
		"/home/u/src/infra": "~/src/infra",
		"/home/user2/x":     "/home/user2/x",
		"/srv/infra":        "/srv/infra",
	} {
		if got := shortHome(in); got != want {
			t.Errorf("shortHome(%q) = %q, want %q", in, got, want)
		}
	}
}
