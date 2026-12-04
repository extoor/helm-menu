package main

import tea "github.com/charmbracelet/bubbletea"

// Resizable layout: panel sizes can be dragged with the mouse (borders) or changed with keys.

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
