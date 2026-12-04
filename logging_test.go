package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseLogSpec(t *testing.T) {
	s, err := ParseLogSpec("warn, forgejo=debug ,http=INFO")
	if err != nil {
		t.Fatal(err)
	}
	if s.Level("helm") != slog.LevelWarn || s.Level("forgejo") != slog.LevelDebug || s.Level("http") != slog.LevelInfo {
		t.Errorf("levels: %+v", s)
	}
	if s.String() != "warn,forgejo=debug,http=info" {
		t.Errorf("String() = %q", s.String())
	}
	if s, err := ParseLogSpec("helm=debug"); err != nil || s.Default != slog.LevelInfo {
		t.Errorf("component only: default %v, %v", s.Default, err)
	}
	for _, bad := range []string{"loud", "info,nope=debug", "info,debug", "helm=chatty"} {
		if _, err := ParseLogSpec(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func captureLogs(t *testing.T, spec, format string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	s, err := ParseLogSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetupLogging(&buf, s, format); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		logMu.Lock()
		loggers = map[string]*slog.Logger{}
		logMu.Unlock()
	})
	return &buf
}

func TestComponentLevels(t *testing.T) {
	buf := captureLogs(t, "warn,forgejo=debug", "json")
	lg("helm").Info("hidden")
	lg("helm").Warn("shown", "n", 1)
	lg("forgejo").Debug("shown too")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines: %s", len(lines), buf)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["component"] != "helm" || rec["level"] != "WARN" || rec["msg"] != "shown" {
		t.Errorf("record: %v", rec)
	}
	if err := SetupLogging(&bytes.Buffer{}, LogSpec{}, "xml"); err == nil {
		t.Error("format xml accepted")
	}
}

func TestRedactArgs(t *testing.T) {
	got := strings.Join(redactArgs([]string{"upgrade", "x", "--set", "db.password=s3cret", "--set-string=a=s3cret",
		"--password", "s3cret", "repo", "add", "r", "https://u:s3cret@charts.example.org/", "-n", "ns"}), " ")
	if strings.Contains(got, "s3cret") || strings.Contains(got, "u:") {
		t.Errorf("secret left: %s", got)
	}
	if !strings.Contains(got, "--set *** --set-string=*** --password *** repo add r https://redacted@charts.example.org/ -n ns") {
		t.Errorf("redacted: %s", got)
	}
}

func TestCmdOutputLogs(t *testing.T) {
	buf := captureLogs(t, "info,helm=debug", "text")
	if _, err := cmdOutput(context.Background(), "helm", "", nil, "sh", "-c", "echo hi", "--set", "k=s3cret"); err != nil {
		t.Fatal(err)
	}
	_, err := cmdOutput(context.Background(), "kubectl", "", nil, "sh", "-c", "echo boom >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "boom") || exitCode(err) != 3 {
		t.Errorf("err %v exit %d", err, exitCode(err))
	}
	out := buf.String()
	if !strings.Contains(out, "level=DEBUG msg=\"command finished\" component=helm") || !strings.Contains(out, "bytes=3") {
		t.Errorf("no debug record: %s", out)
	}
	if !strings.Contains(out, "level=WARN msg=\"command failed\" component=kubectl") || !strings.Contains(out, "exit=3") {
		t.Errorf("no warn record: %s", out)
	}
	if strings.Contains(out, "s3cret") {
		t.Errorf("secret logged: %s", out)
	}
}

func TestForgejoLogsNoToken(t *testing.T) {
	buf := captureLogs(t, "debug", "text")
	fake := &fakeForgejo{sha: strings.Repeat("1", 40), token: "t0ken-SECRET", pageLen: 5,
		files: map[string]string{"apps/web/helm.yaml": relYAML("web")}}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	src, err := NewForgejoSource(ts.URL, "org/infra", "main", "", "t0ken-SECRET", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	src.Token = "wrong-SECRET"
	_, _ = src.Sync(context.Background())
	out := buf.String()
	if !strings.Contains(out, `msg=synced`) || !strings.Contains(out, "descriptors=1") || !strings.Contains(out, "status=401") {
		t.Errorf("sync not logged: %s", out)
	}
	if strings.Contains(out, "SECRET") {
		t.Errorf("token in the log: %s", out)
	}
}

func TestLogErrorsOnce(t *testing.T) {
	buf := captureLogs(t, "info", "text")
	s := &server{}
	s.logErrors([]string{"nodes: down"})
	s.logErrors([]string{"nodes: down"})
	s.logErrors(nil)
	out := buf.String()
	if strings.Count(out, "collect error\"") != 1 || strings.Count(out, "collect error cleared") != 1 {
		t.Errorf("log: %s", out)
	}
}

func TestOpenLogFile(t *testing.T) {
	dir := t.TempDir() + "/logs"
	f, err := openLogFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Mode().Perm() != 0o600 || st.Name() != "helm-menu.log" {
		t.Errorf("log file %v %v", st.Mode(), err)
	}
}
