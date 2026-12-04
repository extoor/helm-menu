package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnvRoot overrides the repo root (after --root).
const EnvRoot = "HELM_MENU_ROOT"

// configPath is ~/.config/helm-menu/config (or $XDG_CONFIG_HOME/helm-menu/config).
func configPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "helm-menu", "config")
}

// readConfigRoot returns root=… from the config file.
func readConfigRoot() string {
	f, err := os.Open(configPath())
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "root=") {
			return expandHome(strings.TrimSpace(strings.TrimPrefix(line, "root=")))
		}
	}
	return ""
}

// writeConfigRoot stores root=… in the config file.
func writeConfigRoot(root string) (string, error) {
	p := configPath()
	if p == "" {
		return "", errors.New("no home directory")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, []byte("# helm-menu settings\nroot="+root+"\n"), 0o644)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// shortHome writes a path under the home folder as ~/…, for display: shorter, and the user name stays off the screen.
func shortHome(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || home == "/" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return p
}

// hasReleases reports whether dir has at least one <folder>/helm.yaml or <group>/<folder>/helm.yaml.
func hasReleases(dir string) bool {
	for _, pattern := range []string{filepath.Join(dir, "*", DescriptorFile), filepath.Join(dir, "*", "*", DescriptorFile)} {
		if m, _ := filepath.Glob(pattern); len(m) > 0 {
			return true
		}
	}
	return false
}

// gitRoot walks up from dir to the first folder that contains .git.
func gitRoot(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// ResolveRoot finds the repo to scan. Order: --root, $HELM_MENU_ROOT, config file,
// git root of the current directory (if it has helm.yaml folders), the repo the binary
// lives in (<repo>/tools/helm-menu/bin/helm-menu). Returns the path and where it came from.
func ResolveRoot(flagRoot string) (root, source string, err error) {
	check := func(p, src string) (string, string, error) {
		abs, err := filepath.Abs(expandHome(p))
		if err != nil {
			return "", "", err
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			return "", "", fmt.Errorf("%s: %s is not a directory", src, abs)
		}
		return abs, src, nil
	}
	if flagRoot != "" {
		return check(flagRoot, "--root")
	}
	if v := os.Getenv(EnvRoot); v != "" {
		return check(v, "$"+EnvRoot)
	}
	if v := readConfigRoot(); v != "" {
		return check(v, configPath())
	}
	if wd, err := os.Getwd(); err == nil {
		if g := gitRoot(wd); g != "" && hasReleases(g) {
			return g, "git root of the current directory", nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			for d := filepath.Dir(exe); filepath.Dir(d) != d; d = filepath.Dir(d) {
				if hasReleases(d) {
					return d, "repo of the binary", nil
				}
			}
		}
	}
	return "", "", fmt.Errorf("no repo with <folder>/%s found: run inside the repo, or use --root <dir>, $%s, or helm-menu --set-root <dir>", DescriptorFile, EnvRoot)
}
