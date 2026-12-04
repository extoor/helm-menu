package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// The release line must fill exactly the panel width and never cut the version.
func TestReleaseLineWidth(t *testing.T) {
	m := model{}
	rels := []Release{
		{ReleaseSpec: ReleaseSpec{Name: "argocd"}, Folder: "argocd", Installed: "10.20.0", Latest: "10.20.7", Status: "deployed"},
		{ReleaseSpec: ReleaseSpec{Name: "authentik", Pre: []Hook{{Name: "k", Run: "x"}}}, Folder: "authentik", Installed: "2025.10.1", Latest: "2026.8.7", Status: "deployed"},
		{ReleaseSpec: ReleaseSpec{Name: "prometheus"}, Folder: "kube-prometheus-stack", Installed: "82.10.3", Latest: "94.4.0", Status: "deployed"},
		{ReleaseSpec: ReleaseSpec{Name: "oauth2-proxy"}, Folder: "oauth2-proxy", Status: "not installed", Latest: "10.7.4"},
		{ReleaseSpec: ReleaseSpec{Name: "csi-rclone"}, Folder: "rclone", Installed: "0.5.1", Latest: "0.5.1", Status: "deployed"},
	}
	for _, w := range []int{30, 40, 50, 60, 80} {
		for _, r := range rels {
			for _, sel := range []bool{false, true} {
				line := m.releaseLine(r, w, sel)
				if got := ansi.StringWidth(line); got != w {
					t.Errorf("w=%d %s sel=%v: width %d, want %d: %q", w, r.Name, sel, got, w, ansi.Strip(line))
				}
				plain := ansi.Strip(line)
				if r.Installed != "" && !strings.Contains(plain, r.Installed) {
					t.Errorf("w=%d %s: installed version cut: %q", w, r.Name, plain)
				}
				if w >= 40 && upgradable(r) && !strings.Contains(plain, r.Latest) {
					t.Errorf("w=%d %s: latest version cut: %q", w, r.Name, plain)
				}
			}
		}
	}
}

func TestConsoleScrollFollow(t *testing.T) {
	r := Release{ReleaseSpec: ReleaseSpec{Name: "x", Namespace: "ns", Chart: "repo/x"}, Dir: t.TempDir()}
	rs, err := newRunState(r, action{version: "1.0.0"}, false, t.TempDir(), 120, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.close()
	for i := 0; i < 200; i++ {
		rs.addLine("line")
	}
	if !rs.vp.AtBottom() || !rs.follow {
		t.Fatalf("follow mode must keep the console at the bottom")
	}
	rs.scroll(tea.KeyMsg{Type: tea.KeyPgUp})
	if rs.follow || rs.vp.AtBottom() {
		t.Fatalf("pgup must pause following")
	}
	off := rs.vp.YOffset
	for i := 0; i < 50; i++ {
		rs.addLine("more")
	}
	if rs.vp.YOffset != off {
		t.Fatalf("paused console moved: %d -> %d", off, rs.vp.YOffset)
	}
	rs.scroll(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if !rs.follow || !rs.vp.AtBottom() {
		t.Fatalf("G must jump to the bottom and follow again")
	}
	// long lines are wrapped, not cut
	rs.addLine(strings.Repeat("abcdefghij ", 40))
	if !strings.Contains(ansi.Strip(rs.vp.View()), "abcdefghij") || rs.vp.TotalLineCount() < 253 {
		t.Fatalf("long line not wrapped: total %d", rs.vp.TotalLineCount())
	}
}

func TestImageMismatch(t *testing.T) {
	r := Release{ReleaseSpec: ReleaseSpec{Name: "uptime-kuma", Chart: "uptime-kuma/uptime-kuma"}, AppVersion: "2.5.0", Images: []string{"louislam/uptime-kuma:2.0.2-slim"}}
	if !r.ImageMismatch() {
		t.Fatal("2.0.2-slim vs app 2.5.0 must be a mismatch")
	}
	r.Images = []string{"louislam/uptime-kuma:2.5.0-slim", "registry:5000/x/y:1"}
	if r.ImageMismatch() {
		t.Fatal("2.5.0-slim matches app 2.5.0")
	}
	r = Release{ReleaseSpec: ReleaseSpec{Name: "velero", Chart: "vmware-tanzu/velero"}, AppVersion: "1.17.0", Images: []string{"velero/velero:v1.17.0", "velero/velero-plugin-for-aws:v1.13.2"}}
	if r.ImageMismatch() {
		t.Fatal("velero image matches its app version")
	}
	r = Release{ReleaseSpec: ReleaseSpec{Name: "openebs", Chart: "openebs/openebs"}, AppVersion: "4.3.3", Images: []string{"openebs/lvm-driver:1.7.0", "nats:2.9.17-alpine"}}
	if r.ImageMismatch() {
		t.Fatal("umbrella chart without a main image must not be flagged")
	}
}
