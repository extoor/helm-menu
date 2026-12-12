package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const rescanEvery = 3 * time.Second

type screen int

const (
	screenList screen = iota
	screenActions
	screenRun
)

// ---- theme (btop / lazygit-like) ----

var (
	cAccent  = lipgloss.Color("#7aa2f7")
	cBorder  = lipgloss.Color("#3b4261")
	cFocus   = lipgloss.Color("#bb9af7")
	cText    = lipgloss.Color("#c0caf5")
	cDim     = lipgloss.Color("#565f89")
	cOK      = lipgloss.Color("#9ece6a")
	cWarn    = lipgloss.Color("#e0af68")
	cErr     = lipgloss.Color("#f7768e")
	cCmd     = lipgloss.Color("#7dcfff")
	cSelBg   = lipgloss.Color("#283457")
	cHeaderB = lipgloss.Color("#1a1b26")

	textStyle   = lipgloss.NewStyle().Foreground(cText)
	dimStyle    = lipgloss.NewStyle().Foreground(cDim)
	okStyle     = lipgloss.NewStyle().Foreground(cOK)
	warnStyle   = lipgloss.NewStyle().Foreground(cWarn)
	errStyle    = lipgloss.NewStyle().Foreground(cErr)
	cmdStyle    = lipgloss.NewStyle().Foreground(cCmd)
	accentStyle = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	selStyle    = lipgloss.NewStyle().Background(cSelBg).Foreground(cText).Bold(true)
	keyStyle    = lipgloss.NewStyle().Foreground(cHeaderB).Background(cAccent).Bold(true).Padding(0, 1)
	keyDesc     = lipgloss.NewStyle().Foreground(cDim).Padding(0, 1)
	headerStyle = lipgloss.NewStyle().Foreground(cAccent).Bold(true)
	labelStyle  = lipgloss.NewStyle().Foreground(cDim).Width(11)
)

// panel draws a rounded box with the title embedded in the top border.
func panel(title string, body string, w, h int, focused bool) string {
	if w < 8 {
		w = 8
	}
	if h < 3 {
		h = 3
	}
	bc := cBorder
	tc := cDim
	if focused {
		bc, tc = cFocus, cFocus
	}
	b := lipgloss.NewStyle().Foreground(bc)
	inner := w - 2
	t := " " + title + " "
	if ansi.StringWidth(t) > inner-2 {
		t = ansi.Truncate(t, inner-2, "…")
	}
	top := b.Render("╭─") + lipgloss.NewStyle().Foreground(tc).Bold(true).Render(t) +
		b.Render(strings.Repeat("─", max(0, inner-1-ansi.StringWidth(t)))+"╮")
	lines := strings.Split(body, "\n")
	var out strings.Builder
	out.WriteString(top + "\n")
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		if ansi.StringWidth(l) > inner {
			l = ansi.Truncate(l, inner, "…")
		}
		l += strings.Repeat(" ", inner-ansi.StringWidth(l))
		out.WriteString(b.Render("│") + l + b.Render("│") + "\n")
	}
	out.WriteString(b.Render("╰" + strings.Repeat("─", inner) + "╯"))
	return out.String()
}

func keys(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString(keyStyle.Render(pairs[i]) + keyDesc.Render(pairs[i+1]))
	}
	return b.String()
}

// ---- messages ----

type rescanTickMsg struct{}
type discoveredMsg struct {
	rels []Release
	miss []Missing
	errs []error
}
type helmInfoMsg struct {
	rels    []Release
	err     error
	hasDiff bool
}
type lineMsg string
type stageDoneMsg struct{ err error }

// ---- model ----

type action struct {
	label    string
	version  string
	diffOnly bool
	back     bool
	tag      *TagChange // bump the app image tag in values before upgrading
}

type model struct {
	root, logDir  string
	rootSource    string // where the repo path came from (--root, env, config, git, binary)
	width, height int
	screen        screen

	rels    []Release
	miss    []Missing
	errs    []error
	keys    string
	hasDiff bool
	loading bool
	status  string

	cursor, offset int
	actions        []action
	actSel         int
	riskAfter      []string // risks of what the current values would deploy (helm template)
	riskAfterErr   string

	run  *runState
	spin spinner.Model

	leftW, detailH int      // user-resized layout (0 = default), kept between runs in layoutPath()
	runSplitW      int      // user-resized stages panel width of the run screen (0 = default)
	drag           dragKind // border being dragged with the mouse
}

func newModel(root, logDir string) model {
	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = lipgloss.NewStyle().Foreground(cFocus)
	return model{root: root, logDir: logDir, spin: sp, loading: true, status: "scanning folders…", width: 120, height: 32}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.discoverCmd(), m.spin.Tick, tickRescan())
}

func tickRescan() tea.Cmd {
	return tea.Tick(rescanEvery, func(time.Time) tea.Msg { return rescanTickMsg{} })
}

func (m model) discoverCmd() tea.Cmd {
	root := m.root
	return func() tea.Msg {
		rels, miss, errs := Discover(root)
		return discoveredMsg{rels, miss, errs}
	}
}

// helmInfoCmd refreshes installed/latest versions; repoUpdate runs `helm repo update` first.
func helmInfoCmd(rels []Release, repoUpdate bool) tea.Cmd {
	cp := append([]Release(nil), rels...)
	return func() tea.Msg {
		ctx := context.Background()
		if repoUpdate {
			c, cancel := context.WithTimeout(ctx, 3*time.Minute)
			_, _ = helmOutput(c, "repo", "update")
			cancel()
		}
		err := FillInstalled(ctx, cp)
		FillImages(ctx, cp)
		FillLatest(ctx, cp)
		return helmInfoMsg{rels: cp, err: err, hasDiff: HasDiffPlugin(ctx)}
	}
}

func fingerprint(rels []Release, miss []Missing) string {
	var b strings.Builder
	for _, r := range rels {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s;", r.Folder, r.Key(), r.Chart, r.Version, strings.Join(r.Values, ","))
	}
	for _, x := range miss {
		b.WriteString("!" + x.Folder + ";")
	}
	return b.String()
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func upgradable(r Release) bool {
	return r.Installed != "" && r.Latest != "" && r.LatestErr == "" &&
		strings.TrimPrefix(r.Latest, "v") != strings.TrimPrefix(r.Installed, "v")
}

// latestCell marks an available upgrade with ↑ (used by --list).
func latestCell(r Release) string {
	switch {
	case r.LatestErr != "":
		return "?"
	case r.Latest == "":
		return "…"
	case upgradable(r):
		return "↑ " + r.Latest
	}
	return r.Latest
}

func (m *model) clampCursor() {
	if m.cursor >= len(m.rels) {
		m.cursor = len(m.rels) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// ---- update ----

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.run != nil {
			m.run.resize(m.width, m.height)
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case rescanTickMsg:
		return m, tea.Batch(m.discoverCmd(), tickRescan())

	case discoveredMsg:
		fp := fingerprint(msg.rels, msg.miss)
		m.miss, m.errs = msg.miss, msg.errs
		if fp == m.keys {
			return m, nil
		}
		first := m.keys == ""
		m.keys = fp
		known := map[string]Release{}
		for _, r := range m.rels {
			known[r.Folder+"|"+r.Key()] = r
		}
		for i, r := range msg.rels {
			if k, ok := known[r.Folder+"|"+r.Key()]; ok && k.Chart == r.Chart {
				msg.rels[i].Installed, msg.rels[i].AppVersion, msg.rels[i].Status = k.Installed, k.AppVersion, k.Status
				msg.rels[i].Latest, msg.rels[i].LatestErr = k.Latest, k.LatestErr
				msg.rels[i].Images, msg.rels[i].Risks = k.Images, k.Risks
			}
		}
		m.rels = msg.rels
		m.clampCursor()
		m.loading = true
		if first {
			m.status = "helm repo update + reading versions…"
		} else {
			m.status = "folders changed — reading versions…"
		}
		return m, helmInfoCmd(m.rels, first)

	case helmInfoMsg:
		m.loading = false
		if len(msg.rels) == len(m.rels) {
			m.rels = msg.rels
		}
		m.hasDiff = msg.hasDiff
		if msg.err != nil {
			m.status = "helm list failed: " + msg.err.Error()
		} else {
			m.status = "updated " + time.Now().Format("15:04:05")
		}
		return m, nil
	}

	if mm, ok := msg.(tea.MouseMsg); ok && m.handleMouseLayout(mm) {
		return m, nil
	}
	if k, ok := msg.(tea.KeyMsg); ok && m.handleKeyLayout(k.String()) {
		return m, nil
	}

	switch m.screen {
	case screenActions:
		return m.updateActions(msg)
	case screenRun:
		return m.updateRun(msg)
	}
	return m.updateList(msg)
}

func (m model) updateList(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, ok := msg.(tea.MouseMsg); ok {
		switch mm.Button {
		case tea.MouseButtonWheelUp:
			m.cursor--
		case tea.MouseButtonWheelDown:
			m.cursor++
		}
		m.clampCursor()
		return m, nil
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "q", "ctrl+c", "esc":
		return m, tea.Quit
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.rels) - 1
	case "pgup":
		m.cursor -= 10
	case "pgdown":
		m.cursor += 10
	case "r":
		m.loading, m.status = true, "refreshing versions…"
		return m, helmInfoCmd(m.rels, false)
	case "R":
		m.loading, m.status = true, "helm repo update + refreshing…"
		return m, helmInfoCmd(m.rels, true)
	case "enter", "right", "l":
		if len(m.rels) > 0 {
			r := m.rels[m.cursor]
			m.actions = buildActions(r, m.hasDiff)
			m.actSel = 0
			m.riskAfter, m.riskAfterErr = nil, ""
			if len(r.Risks) > 0 { // does the current values file already fix it?
				v := r.Version
				if v == "" {
					v = r.Installed
				}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				after, err := RenderedRisks(ctx, r, v)
				cancel()
				if err != nil {
					m.riskAfterErr = err.Error()
					after = r.Risks
				}
				m.riskAfter = after
			}
			m.screen = screenActions
		}
	}
	m.clampCursor()
	return m, nil
}

func buildActions(r Release, hasDiff bool) []action {
	verb := "Upgrade"
	if r.Installed == "" {
		verb = "Install"
	}
	var a []action
	if r.Version != "" {
		a = append(a, action{label: fmt.Sprintf("%s → pinned %s", verb, r.Version), version: r.Version})
	}
	if r.Latest != "" && r.Latest != r.Version {
		a = append(a, action{label: fmt.Sprintf("%s → latest %s", verb, r.Latest), version: r.Latest})
	}
	if r.Installed != "" && r.Installed != r.Version && r.Installed != r.Latest {
		a = append(a, action{label: fmt.Sprintf("Re-apply values, keep %s", r.Installed), version: r.Installed})
	}
	if r.Version == "" && r.Latest == "" {
		a = append(a, action{label: verb + " (chart default version)"})
	}
	if c, err := AppImageUpgrade(r); err == nil && c != nil {
		keep := r.Version
		if keep == "" {
			keep = r.Installed
		}
		a = append(a, action{label: fmt.Sprintf("App image %s → %s in %s, then upgrade (chart %s)", c.Old, c.New, filepath.Base(c.File), keep), version: keep, tag: c})
	}
	target := r.Version
	if target == "" {
		target = r.Latest
	}
	hookDiff := false
	for _, h := range append(append([]Hook{}, r.Pre...), r.Post...) {
		if h.Diff != "" {
			hookDiff = true
		}
	}
	if hasDiff || hookDiff {
		a = append(a, action{label: "Diff only → " + dash(target), version: target, diffOnly: true})
	}
	return append(a, action{label: "Back", back: true})
}

func (m model) updateActions(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		if m.actSel > 0 {
			m.actSel--
		}
	case "down", "j":
		if m.actSel < len(m.actions)-1 {
			m.actSel++
		}
	case "esc", "q", "left", "h":
		m.screen = screenList
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		a := m.actions[m.actSel]
		if a.back {
			m.screen = screenList
			return m, nil
		}
		rs, err := newRunState(m.rels[m.cursor], a, m.hasDiff, m.logDir, m.width, m.height)
		if err != nil {
			m.status = "cannot start: " + err.Error()
			m.screen = screenList
			return m, nil
		}
		rs.splitW = m.runSplitW
		rs.resize(m.width, m.height)
		m.run = rs
		m.screen = screenRun
		return m, tea.Batch(m.run.startNext(), m.spin.Tick)
	}
	return m, nil
}

func (m model) updateRun(msg tea.Msg) (tea.Model, tea.Cmd) {
	rs := m.run
	switch msg := msg.(type) {
	case lineMsg:
		rs.addLine(string(msg))
		return m, rs.wait()
	case stageDoneMsg:
		return m, rs.finishStage(msg.err)
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			if rs.finished {
				return m, tea.Quit
			}
			rs.abort()
			return m, nil
		case "y":
			if rs.awaitConfirm {
				rs.awaitConfirm = false
				return m, rs.start(&rs.stages[rs.cur])
			}
		case "n":
			if rs.awaitConfirm {
				rs.awaitConfirm = false
				rs.cur--
				rs.cancelRemaining("cancelled")
				return m, nil
			}
		case "enter", "esc", "q":
			if rs.finished {
				rs.close()
				m.run = nil
				m.screen = screenList
				m.loading, m.status = true, "refreshing versions…"
				return m, helmInfoCmd(m.rels, false)
			}
		}
		_, cmd := rs.scroll(msg)
		return m, cmd
	case tea.MouseMsg:
		_, cmd := rs.scroll(msg)
		return m, cmd
	}
	return m, nil
}

// ---- views ----

func (m model) View() string {
	if m.screen == screenRun && m.run != nil {
		return m.run.view(m.width, m.spin.View())
	}
	return m.viewMain()
}

func (m model) header() string {
	left := headerStyle.Render("⎈ helm-menu "+version) + dimStyle.Render("  "+shortHome(m.root)+"  ("+m.rootSource+")")
	st := m.status
	if m.loading {
		st = m.spin.View() + " " + st
	}
	up := 0
	for _, r := range m.rels {
		if upgradable(r) {
			up++
		}
	}
	right := dimStyle.Render(st) + "  " + textStyle.Render(fmt.Sprintf("%d releases", len(m.rels)))
	if up > 0 {
		right += "  " + warnStyle.Render(fmt.Sprintf("↑ %d", up))
	}
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m model) releaseLine(r Release, w int, selected bool) string {
	var icon string
	switch {
	case r.Status == "not installed":
		icon = "○"
	case r.Status != "" && r.Status != "deployed":
		icon = "✗"
	case upgradable(r):
		icon = "↑"
	case r.Installed != "":
		icon = "●"
	default:
		icon = "·"
	}
	name := r.Folder
	if r.Name != filepath.Base(r.Folder) {
		name += "/" + r.Name
	}
	if len(r.Pre)+len(r.Post) > 0 {
		name += " +"
	}
	if len(r.Risks) > 0 {
		name += " !"
	}
	ver := dash(r.Installed)
	if upgradable(r) {
		ver += " → " + r.Latest
	}
	// layout: " i name…<spaces>version " — exactly w cells; the version is never cut, the name is
	verW := ansi.StringWidth(ver)
	nameW := w - 5 - verW
	if nameW < 4 { // very narrow panel: give up on the arrow part rather than the installed version
		ver = dash(r.Installed)
		verW = ansi.StringWidth(ver)
		nameW = max(1, w-5-verW)
	}
	if ansi.StringWidth(name) > nameW {
		name = ansi.Truncate(name, nameW, "…")
	}
	name += strings.Repeat(" ", nameW-ansi.StringWidth(name))
	if selected {
		return selStyle.Render(" " + icon + " " + name + " " + ver + " ")
	}
	is := okStyle
	switch icon {
	case "○", "·":
		is = dimStyle
	case "✗":
		is = errStyle
	case "↑":
		is = warnStyle
	}
	vs := dimStyle
	if upgradable(r) {
		vs = warnStyle
	}
	return " " + is.Render(icon) + " " + textStyle.Render(name) + " " + vs.Render(ver) + " "
}

func (m model) viewMain() string {
	w := m.width
	leftW, detailH, bodyH := m.mainLayout()
	rightW := w - leftW
	lowH := bodyH - detailH

	// releases panel with scrolling
	innerH := bodyH - 2
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+innerH {
		m.offset = m.cursor - innerH + 1
	}
	var lb strings.Builder
	for i := m.offset; i < len(m.rels) && i < m.offset+innerH; i++ {
		lb.WriteString(m.releaseLine(m.rels[i], leftW-2, i == m.cursor) + "\n")
	}
	if len(m.rels) == 0 {
		lb.WriteString(dimStyle.Render(" no folders with " + DescriptorFile))
	}
	left := panel(fmt.Sprintf("Releases %d/%d", min(m.cursor+1, len(m.rels)), len(m.rels)), lb.String(), leftW, bodyH, m.screen == screenList || m.drag == dragListSplit)

	// details panel
	var db strings.Builder
	if len(m.rels) > 0 {
		r := m.rels[m.cursor]
		row := func(k, v string) { db.WriteString(labelStyle.Render(" "+k) + v + "\n") }
		row("release", accentStyle.Render(r.Name)+dimStyle.Render("  ("+r.Folder+"/"+DescriptorFile+")"))
		row("namespace", textStyle.Render(r.Namespace))
		row("chart", cmdStyle.Render(r.Chart))
		row("status", statusText(r.Status))
		row("installed", textStyle.Render(dash(r.Installed))+dimStyle.Render("  chart default app "+dash(r.AppVersion)))
		if len(r.Images) > 0 {
			shown := r.MainImages()
			if len(shown) == 0 {
				shown = r.Images
			}
			txt := strings.Join(shown[:min(4, len(shown))], ", ")
			if more := len(r.Images) - min(4, len(shown)); more > 0 {
				txt += fmt.Sprintf("  +%d more", more)
			}
			img := textStyle.Render(txt)
			if r.ImageMismatch() {
				img = warnStyle.Render(txt + "  ⚠ runs this, not app " + r.AppVersion + " — tag set in values")
			}
			row("images", img)
		}
		row("pinned", textStyle.Render(dash(r.Version)))
		lat := textStyle.Render(dash(r.Latest))
		if upgradable(r) {
			lat = warnStyle.Render("↑ " + r.Latest + "  upgrade available")
		}
		if r.LatestErr != "" {
			lat = errStyle.Render(r.LatestErr)
		}
		row("latest", lat)
		if r.IsArgoCD() {
			sync := "syncs by itself"
			if !r.ArgoAutomated {
				sync = "no automated sync: run sync in Argo CD"
			}
			row("argocd", textStyle.Render(fmt.Sprintf("Application %s/%s (%s), %s", r.ArgoNamespace, r.ArgoName, r.ArgoCD.Application, sync)))
		} else {
			row("values", textStyle.Render(strings.Join(r.Values, ", ")))
		}
		hookNames := func(hs []Hook) string {
			if len(hs) == 0 {
				return dimStyle.Render("—")
			}
			n := make([]string, 0, len(hs))
			for _, h := range hs {
				n = append(n, h.Name)
			}
			return warnStyle.Render(strings.Join(n, ", "))
		}
		for _, rk := range r.Risks {
			row("risk", errStyle.Render("! "+rk))
		}
		row("pre", hookNames(r.Pre))
		row("post", hookNames(r.Post))
		v := r.Version
		if v == "" {
			v = r.Latest
		}
		if r.IsArgoCD() {
			row("command", dimStyle.Render("kubectl "+strings.Join(argoApplyArgs(r.ArgoCD.Application), " ")+"  (targetRevision "+dash(v)+")"))
		} else {
			row("command", dimStyle.Render("helm "+strings.Join(UpgradeArgs(r, v), " ")))
		}
	}
	details := panel("Details", db.String(), rightW, detailH, m.drag == dragDetailSplit || m.drag == dragListSplit)

	// lower right: actions or notes
	var low string
	if m.screen == screenActions {
		var ab strings.Builder
		for i, a := range m.actions {
			if i == m.actSel {
				ab.WriteString(selStyle.Render(" ▸ "+a.label+" ") + "\n")
			} else {
				ab.WriteString(textStyle.Render("   "+a.label) + "\n")
			}
		}
		if r := m.rels[m.cursor]; len(r.Risks) > 0 {
			still := map[string]bool{}
			for _, rk := range m.riskAfter {
				still[riskKey(rk)] = true
			}
			fixed, open := []string{}, []string{}
			for _, rk := range r.Risks {
				if still[riskKey(rk)] {
					open = append(open, rk)
				} else {
					fixed = append(fixed, riskKey(rk))
				}
			}
			if len(open) > 0 {
				ab.WriteString("\n" + errStyle.Render(" ! a rolling update of this release can deadlock:") + "\n")
				for _, rk := range open {
					ab.WriteString(errStyle.Render("   "+rk) + "\n")
				}
			}
			if len(fixed) > 0 {
				ab.WriteString("\n" + okStyle.Render(" ✓ fixed by this upgrade — the current values switch to Recreate:") + "\n")
				for _, k := range fixed {
					ab.WriteString(okStyle.Render("   "+k) + "\n")
				}
				ab.WriteString(dimStyle.Render("   (the running release still uses RollingUpdate; this upgrade itself recreates the pods)") + "\n")
			}
			if m.riskAfterErr != "" {
				ab.WriteString(dimStyle.Render("   could not render the new values: "+m.riskAfterErr) + "\n")
			}
		}
		ab.WriteString("\n" + dimStyle.Render(" every run shows the plan and waits for y before changing the cluster"))
		low = panel("Actions", ab.String(), rightW, lowH, true)
	} else {
		var nb strings.Builder
		if len(m.miss) > 0 {
			names := make([]string, 0, len(m.miss))
			for _, x := range m.miss {
				names = append(names, x.Folder)
			}
			sort.Strings(names)
			nb.WriteString(warnStyle.Render(" values but no "+DescriptorFile+":") + "\n")
			nb.WriteString(textStyle.Render(" "+strings.Join(names, ", ")) + "\n\n")
		}
		for _, e := range m.errs {
			nb.WriteString(errStyle.Render(" ✗ "+e.Error()) + "\n")
		}
		diff := okStyle.Render(" helm-diff ✓")
		if !m.hasDiff {
			diff = dimStyle.Render(" helm-diff ✗  helm plugin install https://github.com/databus23/helm-diff")
		}
		nb.WriteString(diff + "\n")
		nb.WriteString(dimStyle.Render(" ● up to date  ↑ upgrade available  ○ not installed  ✗ failed  + extra steps  ! rollout risk") + "\n")
		nb.WriteString(dimStyle.Render(" folders are rescanned every 3s — add <folder>/" + DescriptorFile + " to list it"))
		low = panel("Notes", nb.String(), rightW, lowH, m.drag == dragDetailSplit)
	}

	right := lipgloss.JoinVertical(lipgloss.Left, details, low)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, right)
	var foot string
	if m.screen == screenActions {
		foot = keys("↑↓", "choose", "enter", "run", "esc", "back")
	} else {
		foot = keys("↑↓", "select", "enter", "actions", "r", "refresh", "R", "repo update", "drag borders < > { } =", "resize", "q", "quit")
	}
	return m.header() + "\n" + body + "\n" + foot
}

func statusText(s string) string {
	switch s {
	case "deployed":
		return okStyle.Render(s)
	case "not installed", "":
		return dimStyle.Render(dash(s))
	}
	return errStyle.Render(s)
}

// ---- run state ----

type stageState int

const (
	stPending stageState = iota
	stRunning
	stOK
	stFail
	stSkip
)

type stage struct {
	name    string
	args    []string     // helm args (or args of cmd)
	cmd     string       // program for args; "" = helm
	shell   string       // or a shell command (sh -c) run in the folder
	diff    bool         // preview stage: exit code 1 means "has changes", not a failure
	fn      func() error // or an in-process step (e.g. edit a values file)
	note    string
	state   stageState
	started time.Time
	dur     time.Duration
	gate    bool // confirm with y before this stage
}

type runState struct {
	rel            Release
	act            action
	stages         []stage
	cur            int
	started        time.Time
	lines          []string
	vp             viewport.Model
	bar            progress.Model
	logFile        *os.File
	logPath        string
	ch             chan string
	done           chan error
	cancel         context.CancelFunc
	awaitConfirm   bool
	finished       bool
	failed         bool
	follow         bool // console sticks to the newest line
	splitW         int  // user-resized stages panel width (0 = default)
	tag            *TagChange
	upgraded       bool // helm upgrade succeeded
	upgradeStarted bool // helm upgrade was started (cluster may have changed): never revert the values edit
	width          int
	height         int
}

func newRunState(r Release, a action, hasDiff bool, logDir string, w, h int) (*runState, error) {
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	logPath := filepath.Join(logDir, fmt.Sprintf("%s-%s-%s.log", time.Now().Format("20060102-150405Z0700"), r.Namespace, r.Name))
	f, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	// order: repo update → all previews (pre, helm, post) → confirm → pre → helm → post → status
	var st []stage
	if a.tag != nil {
		c := a.tag
		st = append(st, stage{name: fmt.Sprintf("values: tag %s → %s", c.Old, c.New), fn: c.Apply})
	}
	if r.IsOCI() {
		st = append(st, stage{name: "repo update", note: "OCI chart", state: stSkip})
	} else if repo := r.RepoName(); repo != "" {
		st = append(st, stage{name: "repo update", args: []string{"repo", "update", repo}})
	}
	for _, h := range r.Pre {
		if h.Diff != "" {
			st = append(st, stage{name: "diff pre: " + h.Name, shell: h.Diff, diff: true})
		}
	}
	if r.IsArgoCD() {
		st = append(st, argoStages(r, a, strings.TrimSuffix(logPath, ".log")+"-application.yaml")...)
	} else if hasDiff {
		st = append(st, stage{name: "diff helm", args: DiffArgs(r, a.version), diff: true})
	} else {
		st = append(st, stage{name: "diff helm", note: "helm-diff not installed", state: stSkip})
	}
	for _, h := range r.Post {
		if h.Diff != "" {
			st = append(st, stage{name: "diff post: " + h.Name, shell: h.Diff, diff: true})
		}
	}
	if !a.diffOnly {
		gated := false
		gate := func() bool { g := !gated; gated = true; return g }
		for _, h := range r.Pre {
			if h.Run != "" {
				st = append(st, stage{name: "pre: " + h.Name, shell: h.Run, gate: gate()})
			}
		}
		if r.IsArgoCD() {
			st = append(st, argoRunStages(r, a, strings.TrimSuffix(logPath, ".log")+"-application.yaml", gate())...)
		} else {
			st = append(st, stage{name: "upgrade --install --wait", args: UpgradeArgs(r, a.version), gate: gate()})
		}
		for _, h := range r.Post {
			if h.Run != "" {
				st = append(st, stage{name: "post: " + h.Name, shell: h.Run})
			}
		}
		if r.IsArgoCD() {
			st = append(st, stage{name: "status", cmd: "kubectl", args: []string{"-n", r.ArgoNamespace, "get", "applications.argoproj.io", r.ArgoName, "-o", "wide"}})
		} else {
			st = append(st, stage{name: "status", args: []string{"status", r.Name, "-n", r.Namespace}})
		}
	}
	rs := &runState{rel: r, act: a, stages: st, cur: -1, started: time.Now(), logFile: f, logPath: logPath, follow: true,
		bar: progress.New(progress.WithGradient("#7aa2f7", "#bb9af7"), progress.WithoutPercentage())}
	rs.tag = a.tag
	rs.vp = viewport.New(80, 10)
	rs.resize(w, h)
	fmt.Fprintf(f, "# %s — %s %s/%s %s, target version %s\n", versionString(), time.Now().Format(time.RFC3339), r.Namespace, r.Name, r.Chart, dash(a.version))
	if len(r.Pre)+len(r.Post) > 0 {
		rs.addLine(dimStyle.Render("── pre/post env: " + strings.Join(HookEnv(r, a.version), " ")))
	}
	return rs, nil
}

func (rs *runState) leftW() int {
	if rs.splitW > 0 {
		return clamp(rs.splitW, minPanelW, rs.width-minPanelW)
	}
	return min(46, max(34, rs.width*32/100))
}

func (rs *runState) resize(w, h int) {
	rs.width, rs.height = w, h
	rs.vp.Width = max(20, w-rs.leftW()-2)
	rs.vp.Height = max(5, h-4)
	rs.bar.Width = max(10, rs.leftW()-6)
	rs.vp.MouseWheelEnabled = true
	rs.vp.MouseWheelDelta = 3
	rs.render()
}

// render re-wraps all lines to the console width and keeps the follow position.
func (rs *runState) render() {
	w := max(10, rs.vp.Width)
	wrapped := make([]string, 0, len(rs.lines))
	for _, l := range rs.lines {
		wrapped = append(wrapped, ansi.Wrap(l, w, " /,=-"))
	}
	rs.vp.SetContent(strings.Join(wrapped, "\n"))
	if rs.follow {
		rs.vp.GotoBottom()
	}
}

// scroll handles console navigation keys and mouse; returns true if handled.
func (rs *runState) scroll(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "g", "home":
			rs.vp.GotoTop()
			rs.follow = false
			return true, nil
		case "G", "end":
			rs.vp.GotoBottom()
			rs.follow = true
			return true, nil
		case "f":
			rs.follow = !rs.follow
			if rs.follow {
				rs.vp.GotoBottom()
			}
			return true, nil
		case "ctrl+u":
			rs.vp.HalfViewUp()
		case "ctrl+d":
			rs.vp.HalfViewDown()
		case "up", "k", "down", "j", "pgup", "pgdown", "b", " ":
			var cmd tea.Cmd
			rs.vp, cmd = rs.vp.Update(msg)
			rs.follow = rs.vp.AtBottom()
			return true, cmd
		default:
			return false, nil
		}
		rs.follow = rs.vp.AtBottom()
		return true, nil
	case tea.MouseMsg:
		var cmd tea.Cmd
		rs.vp, cmd = rs.vp.Update(msg)
		rs.follow = rs.vp.AtBottom()
		return true, cmd
	}
	return false, nil
}

func (rs *runState) addLine(s string) {
	rs.lines = append(rs.lines, s)
	if len(rs.lines) > 5000 {
		rs.lines = rs.lines[len(rs.lines)-5000:]
	}
	fmt.Fprintln(rs.logFile, ansi.Strip(s))
	rs.render()
}

// startNext starts the next stage, skipping skipped ones and stopping at a gate.
func (rs *runState) startNext() tea.Cmd {
	for {
		rs.cur++
		if rs.cur >= len(rs.stages) {
			rs.finish()
			return nil
		}
		s := &rs.stages[rs.cur]
		if s.state == stSkip {
			rs.addLine(dimStyle.Render(fmt.Sprintf("── %s: skipped (%s)", s.name, s.note)))
			continue
		}
		if s.fn != nil {
			s.state, s.started = stRunning, time.Now()
			err := s.fn()
			s.dur = time.Since(s.started)
			if err != nil {
				s.state = stFail
				rs.failed = true
				rs.addLine(errStyle.Render(fmt.Sprintf("✗ %s: %v", s.name, err)))
				rs.cancelRemaining("previous stage failed")
				return nil
			}
			s.state = stOK
			if rs.tag != nil {
				rs.addLine(okStyle.Render("✓ " + s.name + "  (" + rs.tag.File + ")"))
			} else {
				rs.addLine(okStyle.Render("✓ " + s.name))
			}
			continue
		}
		if s.gate {
			s.gate = false
			rs.awaitConfirm = true
			rs.addLine(warnStyle.Render("── changes to apply, in this order:"))
			for i := rs.cur; i < len(rs.stages); i++ {
				if rs.stages[i].state == stPending {
					rs.addLine(warnStyle.Render("   • " + rs.stages[i].name + ": " + cmdline(rs.stages[i])))
				}
			}
			for _, rk := range rs.rel.Risks {
				rs.addLine(errStyle.Render("── ! " + rk + " (the new pod may hang in ContainerCreating)"))
			}
			rs.addLine(warnStyle.Render("── review the diffs above, press y to apply or n to cancel"))
			return nil
		}
		return rs.start(s)
	}
}

// cmdline renders a stage command for the console.
func cmdline(s stage) string {
	if s.shell != "" {
		return s.shell
	}
	if s.cmd != "" {
		return s.cmd + " " + strings.Join(s.args, " ")
	}
	return "helm " + strings.Join(s.args, " ")
}

func (rs *runState) start(s *stage) tea.Cmd {
	s.state, s.started = stRunning, time.Now()
	if strings.HasPrefix(s.name, "upgrade") {
		rs.upgradeStarted = true
	}
	rs.addLine(cmdStyle.Render("$ " + cmdline(*s)))
	ctx, cancel := context.WithCancel(context.Background())
	rs.cancel = cancel
	rs.ch = make(chan string, 256)
	rs.done = make(chan error, 1)
	name, args := "helm", s.args
	if s.cmd != "" {
		name = s.cmd
	}
	var env []string
	if s.shell != "" {
		name, args = "sh", []string{"-c", "set -o pipefail 2>/dev/null; " + s.shell}
		env = HookEnv(rs.rel, rs.act.version)
	}
	dir, ch, done := rs.rel.Dir, rs.ch, rs.done
	go func() {
		err := streamCommand(ctx, dir, env, ch, name, args...)
		close(ch)
		done <- err
	}()
	return rs.wait()
}

func (rs *runState) wait() tea.Cmd {
	ch, done := rs.ch, rs.done
	return func() tea.Msg {
		if l, ok := <-ch; ok {
			return lineMsg(l)
		}
		return stageDoneMsg{<-done}
	}
}

func (rs *runState) finishStage(err error) tea.Cmd {
	s := &rs.stages[rs.cur]
	s.dur = time.Since(s.started)
	if s.diff && err != nil {
		// previews never block: kubectl diff exits 1 when there are differences, and it fails
		// on a first install (namespace not there yet) — the user decides at the y/n step
		if exitCode(err) == 1 {
			s.note = "has changes"
		} else {
			s.note = "preview failed — see console"
		}
		err = nil
	}
	if err != nil {
		s.state = stFail
		rs.failed = true
		rs.addLine(errStyle.Render(fmt.Sprintf("✗ %s failed: %v", s.name, err)))
		rs.cancelRemaining("previous stage failed")
		return nil
	}
	s.state = stOK
	if strings.HasPrefix(s.name, "upgrade") {
		rs.upgraded = true
	}
	rs.addLine(okStyle.Render(fmt.Sprintf("✓ %s  %s", s.name, s.dur.Round(time.Second))))
	return rs.startNext()
}

func (rs *runState) cancelRemaining(why string) {
	for i := rs.cur + 1; i < len(rs.stages); i++ {
		if rs.stages[i].state == stPending {
			rs.stages[i].state, rs.stages[i].note = stSkip, why
		}
	}
	rs.finish()
}

func (rs *runState) abort() {
	if rs.cancel != nil {
		rs.cancel()
	}
	rs.addLine(warnStyle.Render("── abort requested"))
}

func (rs *runState) finish() {
	if rs.finished {
		return
	}
	rs.finished = true
	rs.cur = len(rs.stages)
	total := time.Since(rs.started).Round(time.Second)
	if rs.tag != nil {
		switch {
		case rs.upgraded:
			rs.addLine(okStyle.Render(fmt.Sprintf("%s: tag %s → %s (commit it)", rs.tag.File, rs.tag.Old, rs.tag.New)))
		case rs.upgradeStarted:
			// helm may have changed the cluster already — keep the file in line with it
			rs.addLine(warnStyle.Render(fmt.Sprintf("── helm upgrade failed after it started: %s keeps tag %s; check the release and run again", rs.tag.File, rs.tag.New)))
		default:
			if err := rs.tag.Revert(); err != nil {
				rs.addLine(errStyle.Render(fmt.Sprintf("could not revert the tag in %s: %v", rs.tag.File, err)))
			} else {
				rs.addLine(warnStyle.Render(fmt.Sprintf("── %s: tag back to %s (only that line), nothing was upgraded", rs.tag.File, rs.tag.Old)))
			}
		}
	}
	if rs.failed {
		rs.addLine(errStyle.Render(fmt.Sprintf("══ FAILED after %s — log: %s", total, rs.logPath)))
		return
	}
	rs.addLine(okStyle.Render(fmt.Sprintf("══ finished in %s — log: %s", total, rs.logPath)))
	if rs.act.version != "" && rs.act.version != rs.rel.Version && !rs.act.diffOnly {
		path := filepath.Join(rs.rel.Dir, DescriptorFile)
		if _, err := PinVersion(path, rs.rel.Name, rs.act.version); err != nil {
			rs.addLine(errStyle.Render(fmt.Sprintf("could not update %s/%s: %v — set version: %s by hand", rs.rel.Folder, DescriptorFile, err, rs.act.version)))
		} else {
			rs.addLine(okStyle.Render(fmt.Sprintf("%s/%s: version %s → %s (commit it)", rs.rel.Folder, DescriptorFile, dash(rs.rel.Version), rs.act.version)))
		}
	}
	if v := argoTarget(rs.rel, rs.act); rs.rel.IsArgoCD() && v != "" && !rs.act.diffOnly {
		changed, err := pinTargetRevisionIfNeeded(rs.rel.ArgoFile(), v)
		switch {
		case err != nil:
			rs.addLine(errStyle.Render(fmt.Sprintf("could not update %s/%s: %v — set targetRevision: %s by hand", rs.rel.Folder, rs.rel.ArgoCD.Application, err, v)))
		case changed:
			rs.addLine(okStyle.Render(fmt.Sprintf("%s/%s: targetRevision → %s (commit it)", rs.rel.Folder, rs.rel.ArgoCD.Application, v)))
		}
	}
}

func (rs *runState) close() {
	if rs.logFile != nil {
		rs.logFile.Close()
	}
}

func (rs *runState) progressRatio() float64 {
	done := 0
	for _, s := range rs.stages {
		if s.state == stOK || s.state == stSkip || s.state == stFail {
			done++
		}
	}
	if len(rs.stages) == 0 {
		return 1
	}
	return float64(done) / float64(len(rs.stages))
}

func (rs *runState) view(width int, spin string) string {
	lw := rs.leftW()
	bodyH := rs.height - 2

	var sb strings.Builder
	kind := "Install / upgrade"
	if rs.act.diffOnly {
		kind = "Diff"
	}
	sb.WriteString(" " + accentStyle.Render(rs.rel.Name) + "\n")
	sb.WriteString(dimStyle.Render(" "+kind+" → "+dash(rs.act.version)) + "\n")
	sb.WriteString(dimStyle.Render(" ns "+rs.rel.Namespace) + "\n\n")
	for i, s := range rs.stages {
		icon := dimStyle.Render("○")
		extra := ""
		switch s.state {
		case stRunning:
			icon = spin
			extra = dimStyle.Render(" " + time.Since(s.started).Round(time.Second).String())
		case stOK:
			icon = okStyle.Render("✓")
			extra = dimStyle.Render(" " + s.dur.Round(time.Second).String())
			if s.note != "" {
				extra += warnStyle.Render(" " + s.note)
			}
		case stFail:
			icon = errStyle.Render("✗")
			extra = dimStyle.Render(" " + s.dur.Round(time.Second).String())
		case stSkip:
			icon = dimStyle.Render("–")
			extra = dimStyle.Render(" " + s.note)
		}
		name := textStyle.Render(s.name)
		if rs.awaitConfirm && i == rs.cur {
			icon = warnStyle.Render("?")
			name = warnStyle.Render(s.name)
			extra = warnStyle.Render(" press y / n")
		}
		sb.WriteString(fmt.Sprintf(" %s %s%s\n", icon, name, extra))
	}
	pct := int(rs.progressRatio() * 100)
	sb.WriteString("\n " + rs.bar.ViewAs(rs.progressRatio()) + "\n")
	sb.WriteString(dimStyle.Render(fmt.Sprintf(" %d%%  elapsed %s", pct, time.Since(rs.started).Round(time.Second))) + "\n")
	switch {
	case rs.finished && rs.failed:
		sb.WriteString("\n " + errStyle.Render("✗ failed"))
	case rs.finished:
		sb.WriteString("\n " + okStyle.Render("✓ done"))
	}
	left := panel("Stages", sb.String(), lw, bodyH, rs.awaitConfirm)

	mode := "FOLLOW"
	if !rs.follow {
		mode = "PAUSED · G to follow"
	}
	title := fmt.Sprintf("Console %3.0f%% %s", rs.vp.ScrollPercent()*100, mode)
	if rs.cur >= 0 && rs.cur < len(rs.stages) && rs.stages[rs.cur].state == stRunning {
		title += " — " + cmdline(rs.stages[rs.cur])
	}
	right := panel(title, rs.vp.View(), width-lw, bodyH, !rs.awaitConfirm && !rs.finished)

	head := headerStyle.Render("⎈ helm-menu "+version) + dimStyle.Render("  log "+rs.logPath)
	var foot string
	switch {
	case rs.awaitConfirm:
		foot = keys("y", "apply", "n", "cancel", "↑↓ pgup pgdn wheel", "scroll", "g/G", "top/bottom", "f", "follow", "drag border < > =", "resize")
	case rs.finished:
		foot = keys("enter", "back to list", "↑↓ pgup pgdn wheel", "scroll", "g/G", "top/bottom", "drag border < > =", "resize", "ctrl+c", "quit")
	default:
		foot = keys("ctrl+c", "abort", "↑↓ pgup pgdn wheel", "scroll", "g/G", "top/bottom", "f", "follow", "drag border < > =", "resize")
	}
	return head + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, left, right) + "\n" + foot
}
