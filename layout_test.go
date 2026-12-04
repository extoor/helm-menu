package main

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func mouse(x, y int, a tea.MouseAction) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: a, Button: tea.MouseButtonLeft}
}

func TestDragListSplit(t *testing.T) {
	m := model{width: 160, height: 40}
	leftW, _, _ := m.mainLayout()
	if !m.handleMouseLayout(mouse(leftW-1, 10, tea.MouseActionPress)) || m.drag != dragListSplit {
		t.Fatal("press on the border must start a drag")
	}
	m.handleMouseLayout(mouse(90, 10, tea.MouseActionMotion))
	if got, _, _ := m.mainLayout(); got != 91 {
		t.Fatalf("leftW=%d want 91", got)
	}
	m.handleMouseLayout(mouse(2, 10, tea.MouseActionMotion)) // too far left -> clamped
	if got, _, _ := m.mainLayout(); got != minPanelW {
		t.Fatalf("clamp: %d", got)
	}
	m.handleMouseLayout(mouse(2, 10, tea.MouseActionRelease))
	if m.drag != dragNone {
		t.Fatal("release must end the drag")
	}
	if m.handleMouseLayout(mouse(5, 10, tea.MouseActionPress)) {
		t.Fatal("press inside a panel is not a drag")
	}
}

func TestDragDetailSplitAndKeys(t *testing.T) {
	m := model{width: 160, height: 40}
	leftW, detailH, _ := m.mainLayout()
	if !m.handleMouseLayout(mouse(leftW+10, detailH, tea.MouseActionPress)) || m.drag != dragDetailSplit {
		t.Fatal("press on the details/notes border must start a drag")
	}
	m.handleMouseLayout(mouse(leftW+10, 25, tea.MouseActionMotion))
	if _, h, _ := m.mainLayout(); h != 25 {
		t.Fatalf("detailH=%d", h)
	}
	m.handleMouseLayout(mouse(0, 0, tea.MouseActionRelease))
	m.handleKeyLayout(">")
	if w, _, _ := m.mainLayout(); w != leftW+4 {
		t.Fatalf("> : %d", w)
	}
	m.handleKeyLayout("=")
	if w, h, _ := m.mainLayout(); w != leftW || h != detailH {
		t.Fatalf("= must reset: %d %d", w, h)
	}
}

func TestDragRunSplit(t *testing.T) {
	r := Release{ReleaseSpec: ReleaseSpec{Name: "x", Namespace: "ns", Chart: "repo/x"}, Dir: t.TempDir()}
	rs, err := newRunState(r, action{}, false, t.TempDir(), 160, 40)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.close()
	m := model{width: 160, height: 40, screen: screenRun, run: rs}
	lw := rs.leftW()
	m.handleMouseLayout(mouse(lw, 5, tea.MouseActionPress))
	m.handleMouseLayout(mouse(70, 5, tea.MouseActionMotion))
	if rs.leftW() != 71 || rs.vp.Width != 160-71-2 {
		t.Fatalf("stages=%d console=%d", rs.leftW(), rs.vp.Width)
	}
}

func TestDefaultProportions(t *testing.T) {
	m := model{width: 330, height: 50}
	w, h, body := m.mainLayout()
	if w != 330*29/100 || h != body*40/100 {
		t.Fatalf("defaults: list %d (want %d), details %d (want %d)", w, 330*29/100, h, body*40/100)
	}
	small := model{width: 100, height: 30}
	if w, h, _ := small.mainLayout(); w != 40 || h != 14 {
		t.Fatalf("minimums: %d %d", w, h)
	}
}

func TestLayoutSaveLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "layout")
	if got := loadLayout(p); got != (savedLayout{}) {
		t.Fatalf("missing file: %+v", got)
	}
	want := savedLayout{ListWidth: 61, DetailsHeight: 0, RunStagesWidth: 50}
	if err := saveLayout(p, want); err != nil {
		t.Fatal(err)
	}
	if got := loadLayout(p); got != want {
		t.Fatalf("round trip: %+v, want %+v", got, want)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("mode: %v %v", st.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".layout-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	// bad lines are ignored, the rest is read
	os.WriteFile(p, []byte("list_width=abc\ndetails_height=-3\nrun_stages_width=40\nnoise\nfoo=1\nlist_width=99999\n"), 0o644)
	if got := loadLayout(p); got != (savedLayout{RunStagesWidth: 40}) {
		t.Fatalf("bad lines: %+v", got)
	}
}

func TestLayoutAppliedAndClamped(t *testing.T) {
	m := newModel(".", ".").withLayout(savedLayout{ListWidth: 500, DetailsHeight: 9})
	m.width, m.height = 100, 30
	leftW, detailH, _ := m.mainLayout()
	if leftW != 100-minPanelW || detailH != 9 {
		t.Fatalf("leftW %d detailH %d", leftW, detailH)
	}
	if m.layout() != (savedLayout{ListWidth: 500, DetailsHeight: 9}) {
		t.Fatalf("layout() = %+v", m.layout())
	}
	m.handleKeyLayout("=")
	if m.layout() != (savedLayout{}) {
		t.Fatalf("reset: %+v", m.layout())
	}
}
