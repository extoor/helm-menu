package main

import (
	"bytes"
	"strings"
	"testing"
)

func listFixture() []Release {
	return []Release{
		{Folder: "addons/traefik", Name: "traefik", Namespace: "traefik", Installed: "39.0.0", Version: "39.0.0",
			Latest: "43.0.1", Status: "deployed"},
		{Folder: "apps/demo", Name: "demo", Namespace: "demo", Version: "1.0.0", Latest: "1.0.0", Status: "not installed"},
		{Folder: "apps/broken", Name: "broken", Namespace: "x", Installed: "2.0.0", Version: "2.1.0", LatestErr: "no repo",
			Status: "failed"},
	}
}

func TestListNever(t *testing.T) {
	st, err := newListStyles(&bytes.Buffer{}, "never")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writeList(&buf, st, listFixture(), []Missing{{Folder: "apps/novals", Values: []string{"values.yaml"}}})
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("colour codes with --color=never:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	// columns line up: STATUS starts at the same offset in the header and in each row
	// (counted in characters: ↑ and — take several bytes but one column)
	col := strings.Index(lines[0], "STATUS")
	for _, l := range lines[1:4] {
		rest := string([]rune(l)[col:])
		if !strings.HasPrefix(rest, "deployed") && !strings.HasPrefix(rest, "not installed") && !strings.HasPrefix(rest, "failed") {
			t.Errorf("STATUS column off in %q", l)
		}
	}
	if !strings.Contains(out, "↑ 43.0.1") || !strings.Contains(out, "apps/novals") {
		t.Errorf("missing cells:\n%s", out)
	}
}

func TestListAlways(t *testing.T) {
	st, err := newListStyles(&bytes.Buffer{}, "always")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writeList(&buf, st, listFixture(), nil)
	out := buf.String()
	if !strings.Contains(out, "\x1b[") {
		t.Fatalf("no colour codes with --color=always:\n%q", out)
	}
	// the upgrade is yellow, the failed status red, and the padding stays inside the colour
	if !strings.Contains(out, st.cell("warn", "↑ 43.0.1", 14)) || !strings.Contains(out, st.cell("err", "failed", 0)) {
		t.Errorf("cells not coloured by class:\n%q", out)
	}
}

func TestListAutoPipe(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "")
	st, _ := newListStyles(&bytes.Buffer{}, "auto") // a buffer is not a terminal
	var buf bytes.Buffer
	writeList(&buf, st, listFixture(), nil)
	if strings.Contains(buf.String(), "\x1b[") {
		t.Errorf("colours into a pipe with --color=auto")
	}
	if _, err := newListStyles(&bytes.Buffer{}, "rainbow"); err == nil {
		t.Error("bad --color accepted")
	}
}
