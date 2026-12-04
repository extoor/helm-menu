// helm-menu: TUI to install / upgrade the Helm releases described by
// <folder>/helm.yaml files in a Git repository.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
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
	color := flag.String("color", "auto", "--list: colours: auto (only on a terminal, off with $NO_COLOR), always or never")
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
	logLevel := flag.String("log-level", envOr(EnvLogLevel, "info"), "log levels: debug, info, warn or error, and per component (main, serve, forgejo, helm, kubectl, http), e.g. info,forgejo=debug; default $"+EnvLogLevel+" or info")
	logFormat := flag.String("log-format", envOr(EnvLogFormat, "text"), "log format: text (key=value) or json; default $"+EnvLogFormat+" or text")
	flag.Parse()

	spec, err := ParseLogSpec(*logLevel)
	if err != nil {
		fail(err)
	}
	if err := SetupLogging(os.Stderr, spec, *logFormat); err != nil {
		fail(err)
	}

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
	lg("main").Debug("repo resolved", "root", abs, "source", source, "err", err)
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
		styles, err := newListStyles(os.Stdout, *color)
		if err != nil {
			fail(err)
		}
		fmt.Printf("repo: %s (from %s)\n", abs, source)
		printList(abs, styles)
		return
	}

	// the TUI owns the terminal: its log goes to a file next to the run logs
	if f, err := openLogFile(ld); err != nil {
		fail(err)
	} else {
		defer f.Close()
		if err := SetupLogging(f, spec, *logFormat); err != nil {
			fail(err)
		}
	}
	lg("main").Info("TUI started", "version", version, "root", abs, "log_level", spec.String())
	lp := layoutPath()
	saved := loadLayout(lp)
	m := newModel(abs, ld).withLayout(saved)
	m.rootSource = source
	final, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	if fm, ok := final.(model); ok && fm.layout() != saved {
		if err := saveLayout(lp, fm.layout()); err != nil {
			lg("main").Warn("panel sizes not saved", "path", lp, "err", err)
		} else {
			lg("main").Info("panel sizes saved", "path", lp, "list_width", fm.leftW, "details_height", fm.detailH,
				"run_stages_width", fm.runSplitW)
		}
	}
	if err != nil {
		fail(err)
	}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// openLogFile opens <dir>/helm-menu.log for appending, readable by the owner only.
func openLogFile(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, "helm-menu.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "helm-menu:", err)
	os.Exit(1)
}
