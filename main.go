// helm-menu: TUI to install / upgrade the Helm releases described by
// <folder>/helm.yaml files in a Git repository.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Set at build time by the Makefile (-ldflags -X): version from ./VERSION, commit of the tool folder, build date.
var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func versionString() string {
	return fmt.Sprintf("helm-menu %s (commit %s, built %s)", version, commit, date)
}

func main() {
	root := flag.String("root", "", "repo to scan (default: $"+EnvRoot+", config file, git root of the current directory, repo of the binary)")
	setRoot := flag.String("set-root", "", "save this repo as the default (config file) and exit")
	logDir := flag.String("logs", "", "log directory (default: <root>/logs/helm-menu)")
	list := flag.Bool("list", false, "print the discovered releases and exit (no TUI)")
	showVersion := flag.Bool("version", false, "print version (and the resolved repo) and exit")
	serve := flag.String("serve", "", "serve a read-only web status page on this address (e.g. :8080) instead of the TUI")
	refresh := flag.Duration("refresh", time.Minute, "--serve: how often to re-read the repo and the cluster")
	latestEvery := flag.Duration("latest-every", 30*time.Minute, "--serve: how often to look up the latest chart and K3s versions")
	accessLogOn := flag.Bool("access-log", true, "--serve: log every request (except /healthz) to stdout in the Apache Combined Log Format")
	trustProxy := flag.Bool("trust-proxy", false, "--serve: take the client address from the last X-Forwarded-For entry (set it only behind a proxy such as Traefik)")
	forgejo := flag.String("forgejo", "", "--serve: read the helm.yaml files from this Forgejo / Gitea (base URL) instead of a local repo; token in $"+EnvForgejoToken)
	forgejoRepo := flag.String("forgejo-repo", "", "--forgejo: repository owner/name")
	forgejoRef := flag.String("forgejo-ref", "main", "--forgejo: branch, tag or commit")
	forgejoPath := flag.String("forgejo-path", "", "--forgejo: folder inside the repository that holds the release folders")
	forgejoDir := flag.String("forgejo-dir", filepath.Join(os.TempDir(), "helm-menu-forgejo"), "--forgejo: local folder for the downloaded files")
	flag.Parse()

	if *setRoot != "" {
		abs, _, err := ResolveRoot(*setRoot)
		if err != nil {
			fail(err)
		}
		if !hasReleases(abs) {
			fmt.Fprintf(os.Stderr, "warning: %s has no <folder>/%s yet\n", abs, DescriptorFile)
		}
		p, err := writeConfigRoot(abs)
		if err != nil {
			fail(err)
		}
		fmt.Printf("default repo: %s (saved in %s)\n", abs, p)
		return
	}
	if *serve != "" && *forgejo != "" {
		src, err := NewForgejoSource(*forgejo, *forgejoRepo, *forgejoRef, *forgejoPath, os.Getenv(EnvForgejoToken), *forgejoDir)
		if err != nil {
			fail(err)
		}
		if err := Serve("", src, *serve, ServeOptions{Refresh: *refresh, LatestEvery: *latestEvery, AccessLog: *accessLogOn, TrustProxy: *trustProxy}); err != nil {
			fail(err)
		}
		return
	}
	abs, source, err := ResolveRoot(*root)
	if *showVersion {
		fmt.Println(versionString())
		if err != nil {
			fmt.Println("repo:", err)
		} else {
			fmt.Printf("repo: %s (from %s)\n", abs, source)
		}
		return
	}
	if err != nil {
		fail(err)
	}
	ld := *logDir
	if ld == "" {
		ld = filepath.Join(abs, "logs", "helm-menu")
	}

	if *serve != "" {
		if err := Serve(abs, nil, *serve, ServeOptions{Refresh: *refresh, LatestEvery: *latestEvery, AccessLog: *accessLogOn, TrustProxy: *trustProxy}); err != nil {
			fail(err)
		}
		return
	}

	if *list {
		fmt.Printf("repo: %s (from %s)\n", abs, source)
		printList(abs)
		return
	}

	m := newModel(abs, ld)
	m.rootSource = source
	if _, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run(); err != nil {
		fail(err)
	}
}

func printList(root string) {
	rels, miss, errs := Discover(root)
	ctx := context.Background()
	if err := FillInstalled(ctx, rels); err != nil {
		fmt.Fprintln(os.Stderr, "helm list:", err)
	}
	FillImages(ctx, rels)
	FillLatest(ctx, rels)
	fmt.Printf("%-30s %-24s %-22s %-14s %-12s %-14s %s\n", "FOLDER", "RELEASE", "NAMESPACE", "INSTALLED", "PINNED", "LATEST", "STATUS")
	for _, r := range rels {
		fmt.Printf("%-30s %-24s %-22s %-14s %-12s %-14s %s\n", r.Folder, r.Name, r.Namespace, dash(r.Installed), dash(r.Version), latestCell(r), r.Status)
	}
	for _, r := range rels {
		for _, rk := range r.Risks {
			fmt.Printf("! %s: %s\n", r.Name, rk)
		}
		if r.ImageMismatch() {
			fmt.Printf("⚠ %s: chart default app %s, but running %s (image tag set in values)\n", r.Name, r.AppVersion, strings.Join(r.MainImages(), ", "))
		}
	}
	for _, m := range miss {
		fmt.Printf("%-30s (no %s; values: %v)\n", m.Folder, DescriptorFile, m.Values)
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, "error:", e)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "helm-menu:", err)
	os.Exit(1)
}
