package main

// Logging: log/slog with a level per component, chosen by --log-level / $HELM_MENU_LOG_LEVEL:
//   info                     every component at info
//   info,forgejo=debug       info, the Forgejo sync at debug
//   warn,helm=debug,http=info
// Components: main, serve, forgejo, helm, kubectl, http. --log-format text (key=value) or json.
// --serve and --list log to stderr (the access log of --serve stays on stdout); the TUI owns the terminal, so it
// logs to <logs>/helm-menu.log. Secrets never go to the log: the Forgejo token is a header and is not logged, command
// arguments go through redactArgs.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	EnvLogLevel  = "HELM_MENU_LOG_LEVEL"
	EnvLogFormat = "HELM_MENU_LOG_FORMAT"
)

var logComponents = []string{"main", "serve", "forgejo", "helm", "kubectl", "http"}

// LogSpec is a parsed --log-level: the default level and the levels of single components.
type LogSpec struct {
	Default slog.Level
	Comp    map[string]slog.Level
}

// ParseLogSpec reads "level[,component=level...]"; levels are debug, info, warn, error.
func ParseLogSpec(s string) (LogSpec, error) {
	spec := LogSpec{Default: slog.LevelInfo, Comp: map[string]slog.Level{}}
	seenDefault := false
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		comp, lvl, hasComp := strings.Cut(part, "=")
		if !hasComp {
			lvl, comp = comp, ""
		}
		var l slog.Level
		if err := l.UnmarshalText([]byte(strings.TrimSpace(lvl))); err != nil {
			return spec, fmt.Errorf("log level %q: want debug, info, warn or error", lvl)
		}
		if !hasComp {
			if seenDefault {
				return spec, fmt.Errorf("log level %q: two default levels", s)
			}
			spec.Default, seenDefault = l, true
			continue
		}
		comp = strings.TrimSpace(comp)
		if !knownComponent(comp) {
			return spec, fmt.Errorf("log level: unknown component %q (known: %s)", comp, strings.Join(logComponents, ", "))
		}
		spec.Comp[comp] = l
	}
	return spec, nil
}

func knownComponent(c string) bool {
	for _, k := range logComponents {
		if k == c {
			return true
		}
	}
	return false
}

// Level of a component.
func (s LogSpec) Level(comp string) slog.Level {
	if l, ok := s.Comp[comp]; ok {
		return l
	}
	return s.Default
}

func (s LogSpec) String() string {
	parts := []string{strings.ToLower(s.Default.String())}
	var comps []string
	for c := range s.Comp {
		comps = append(comps, c)
	}
	sort.Strings(comps)
	for _, c := range comps {
		parts = append(parts, c+"="+strings.ToLower(s.Comp[c].String()))
	}
	return strings.Join(parts, ",")
}

// compHandler drops records below its component's level and passes the rest to the shared handler.
type compHandler struct {
	level slog.Level
	next  slog.Handler
}

func (h compHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.level && h.next.Enabled(ctx, l)
}
func (h compHandler) Handle(ctx context.Context, r slog.Record) error { return h.next.Handle(ctx, r) }
func (h compHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return compHandler{h.level, h.next.WithAttrs(a)}
}
func (h compHandler) WithGroup(n string) slog.Handler {
	return compHandler{h.level, h.next.WithGroup(n)}
}

var (
	logMu   sync.RWMutex
	loggers = map[string]*slog.Logger{}
)

// SetupLogging points every component logger at out. format: text or json.
func SetupLogging(out io.Writer, spec LogSpec, format string) error {
	opts := &slog.HandlerOptions{Level: slog.LevelDebug}
	var base slog.Handler
	switch format {
	case "text":
		base = slog.NewTextHandler(out, opts)
	case "json":
		base = slog.NewJSONHandler(out, opts)
	default:
		return fmt.Errorf("log format %q: want text or json", format)
	}
	logMu.Lock()
	defer logMu.Unlock()
	for _, c := range logComponents {
		loggers[c] = slog.New(compHandler{spec.Level(c), base}).With("component", c)
	}
	return nil
}

// lg returns the logger of a component; before SetupLogging it discards everything.
func lg(comp string) *slog.Logger {
	logMu.RLock()
	defer logMu.RUnlock()
	if l, ok := loggers[comp]; ok {
		return l
	}
	return slog.New(slog.DiscardHandler)
}

// secretFlags take a value that can hold a secret; it is logged as "***".
var secretFlags = map[string]bool{
	"--password": true, "--set": true, "--set-string": true, "--set-file": true, "--set-json": true,
	"--set-literal": true, "--token": true, "--username": true,
}

// redactArgs hides what may be secret in a command line: values of --set* / --password / --token / --username, and
// the user info of URLs (https://user:pass@host).
func redactArgs(args []string) []string {
	out := make([]string, 0, len(args))
	hideNext := false
	for _, a := range args {
		switch {
		case hideNext:
			out, hideNext = append(out, "***"), false
			continue
		case secretFlags[a]:
			out, hideNext = append(out, a), true
			continue
		}
		if name, _, ok := strings.Cut(a, "="); ok && secretFlags[name] {
			out = append(out, name+"=***")
			continue
		}
		if strings.Contains(a, "://") && strings.Contains(a, "@") {
			if u, err := url.Parse(a); err == nil && u.User != nil {
				u.User = url.User("redacted")
				out = append(out, u.String())
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

var urlUserRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s"']+@`)

// redactURLs replaces the user info of every URL in a text (https://user:pass@host → https://redacted@host).
func redactURLs(s string) string {
	return urlUserRe.ReplaceAllString(s, "${1}redacted@")
}

// logCmd writes one record per finished helm / kubectl command: debug on success, warn on failure.
func logCmd(comp string, name string, args []string, start time.Time, outBytes int, err error) {
	l := lg(comp)
	attrs := []any{"cmd", name + " " + strings.Join(redactArgs(args), " "), "duration", time.Since(start).Round(time.Millisecond)}
	if err != nil {
		attrs = append(attrs, "exit", exitCode(err), "err", err)
		l.Warn("command failed", attrs...)
		return
	}
	l.Debug("command finished", append(attrs, "bytes", outBytes)...)
}

// cmdOutput runs a command for its stdout and logs it. The error carries the trimmed stderr.
func cmdOutput(ctx context.Context, comp, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	start := time.Now()
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		err = &cmdError{cmd: name + " " + strings.Join(redactArgs(args), " "), stderr: strings.TrimSpace(string(ee.Stderr)), err: ee}
	}
	logCmd(comp, name, args, start, len(out), err)
	return out, err
}

type cmdError struct {
	cmd, stderr string
	err         *exec.ExitError
}

func (e *cmdError) Error() string {
	if e.stderr == "" {
		return e.cmd + ": " + e.err.Error()
	}
	return e.cmd + ": " + redactURLs(e.stderr)
}
func (e *cmdError) Unwrap() error { return e.err }
