package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Resizable layout: panel sizes can be dragged with the mouse (borders) or changed with keys. The sizes are kept
// between runs in layoutPath() (read at start, written at exit when they changed); 0 means the default.

const (
	minPanelW = 24
	minPanelH = 5
)

type dragKind int

const (
	dragNone        dragKind = iota
	dragListSplit            // main screen: releases | details+notes (vertical border)
	dragDetailSplit          // main screen: details / notes (horizontal border on the right)
	dragRunSplit             // run screen: stages | console
)

// mainLayout returns the main screen sizes: list width, details height, body height.
func (m model) mainLayout() (leftW, detailH, bodyH int) {
	bodyH = m.height - 2
	// defaults: list ~29% of the width, details ~40% of the body height (user can drag / < > { })
	leftW = m.leftW
	if leftW == 0 {
		leftW = max(40, m.width*29/100)
	}
	leftW = clamp(leftW, minPanelW, m.width-minPanelW)
	detailH = m.detailH
	if detailH == 0 {
		detailH = max(14, bodyH*40/100)
	}
	detailH = clamp(detailH, minPanelH, bodyH-minPanelH)
	return
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return min(max(v, lo), hi)
}

// handleMouseLayout starts, continues or ends a border drag. Returns true if the event was used.
// Screen rows: 0 = header, panels start at row 1.
func (m *model) handleMouseLayout(e tea.MouseMsg) bool {
	switch e.Action {
	case tea.MouseActionPress:
		if e.Button != tea.MouseButtonLeft {
			return false
		}
		if m.screen == screenRun && m.run != nil {
			lw := m.run.leftW()
			if e.Y >= 1 && (e.X == lw-1 || e.X == lw) {
				m.drag = dragRunSplit
				return true
			}
			return false
		}
		leftW, detailH, _ := m.mainLayout()
		if e.Y >= 1 && (e.X == leftW-1 || e.X == leftW) {
			m.drag = dragListSplit
			return true
		}
		if e.X > leftW && (e.Y == detailH || e.Y == detailH+1) { // details bottom / notes top border
			m.drag = dragDetailSplit
			return true
		}
	case tea.MouseActionMotion:
		switch m.drag {
		case dragListSplit:
			m.leftW = clamp(e.X+1, minPanelW, m.width-minPanelW)
			return true
		case dragDetailSplit:
			_, _, bodyH := m.mainLayout()
			m.detailH = clamp(e.Y, minPanelH, bodyH-minPanelH)
			return true
		case dragRunSplit:
			if m.run != nil {
				m.run.splitW = clamp(e.X+1, minPanelW, m.width-minPanelW)
				m.runSplitW = m.run.splitW
				m.run.resize(m.width, m.height)
			}
			return true
		}
	case tea.MouseActionRelease:
		if m.drag != dragNone {
			m.drag = dragNone
			return true
		}
	}
	return false
}

// handleKeyLayout: < > width, { } details height, = reset. Returns true if the key was used.
func (m *model) handleKeyLayout(k string) bool {
	if m.screen == screenRun && m.run != nil {
		switch k {
		case "<", ">":
			d := map[string]int{"<": -4, ">": 4}[k]
			m.run.splitW = clamp(m.run.leftW()+d, minPanelW, m.width-minPanelW)
		case "=":
			m.run.splitW = 0
		default:
			return false
		}
		m.runSplitW = m.run.splitW
		m.run.resize(m.width, m.height)
		return true
	}
	leftW, detailH, bodyH := m.mainLayout()
	switch k {
	case "<":
		m.leftW = clamp(leftW-4, minPanelW, m.width-minPanelW)
	case ">":
		m.leftW = clamp(leftW+4, minPanelW, m.width-minPanelW)
	case "{":
		m.detailH = clamp(detailH-2, minPanelH, bodyH-minPanelH)
	case "}":
		m.detailH = clamp(detailH+2, minPanelH, bodyH-minPanelH)
	case "=":
		m.leftW, m.detailH = 0, 0
	default:
		return false
	}
	return true
}

// savedLayout is the user-resized panel sizes, in terminal cells (0 = default). They are clamped to the terminal when
// used, so a size saved in a wide terminal still fits a narrow one.
type savedLayout struct {
	ListWidth, DetailsHeight, RunStagesWidth int
}

// layoutPath is ~/.config/helm-menu/layout (next to the config file).
func layoutPath() string {
	if p := configPath(); p != "" {
		return filepath.Join(filepath.Dir(p), "layout")
	}
	return ""
}

var layoutKeys = []string{"list_width", "details_height", "run_stages_width"}

func (l *savedLayout) field(key string) *int {
	switch key {
	case "list_width":
		return &l.ListWidth
	case "details_height":
		return &l.DetailsHeight
	case "run_stages_width":
		return &l.RunStagesWidth
	}
	return nil
}

// loadLayout reads the saved sizes; a missing file or a bad line gives the default (0) for that size.
func loadLayout(path string) savedLayout {
	var l savedLayout
	f, err := os.Open(path)
	if err != nil {
		return l
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if p := l.field(strings.TrimSpace(k)); p != nil && err == nil && n >= 0 && n <= 10000 {
			*p = n
		}
	}
	return l
}

// saveLayout writes the sizes through a temporary file, so a crash never leaves a half-written file.
func saveLayout(path string, l savedLayout) error {
	if path == "" {
		return fmt.Errorf("no home directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# helm-menu panel sizes in terminal cells (0 = default); written on exit, \"=\" in the TUI resets\n")
	for _, k := range layoutKeys {
		fmt.Fprintf(&b, "%s=%d\n", k, *l.field(k))
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".layout-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// layout returns the model's current sizes; withLayout sets them.
func (m model) layout() savedLayout {
	return savedLayout{ListWidth: m.leftW, DetailsHeight: m.detailH, RunStagesWidth: m.runSplitW}
}

func (m model) withLayout(l savedLayout) model {
	m.leftW, m.detailH, m.runSplitW = l.ListWidth, l.DetailsHeight, l.RunStagesWidth
	return m
}
