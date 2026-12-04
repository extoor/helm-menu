package main

// --list: the releases as a plain table, coloured like the TUI and the status page when stdout is a terminal.

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// listStyles colours the cells of --list by class (see latestClass); with colours off every style is plain.
type listStyles struct {
	class          map[string]lipgloss.Style
	header, folder lipgloss.Style
}

// newListStyles: mode auto colours only a terminal and honours $NO_COLOR / $CLICOLOR_FORCE; always colours a pipe
// too (e.g. for less -R); never prints plain text.
func newListStyles(out io.Writer, mode string) (listStyles, error) {
	r := lipgloss.NewRenderer(out)
	switch mode {
	case "auto":
	case "always":
		p := termenv.NewOutput(out, termenv.WithTTY(true)).ColorProfile()
		if p == termenv.Ascii {
			p = termenv.ANSI256
		}
		r.SetColorProfile(p)
	case "never":
		r.SetColorProfile(termenv.Ascii)
	default:
		return listStyles{}, fmt.Errorf("--color: want auto, always or never, got %q", mode)
	}
	return listStyles{
		class: map[string]lipgloss.Style{
			"ok":   r.NewStyle().Foreground(cOK),
			"warn": r.NewStyle().Foreground(cWarn),
			"err":  r.NewStyle().Foreground(cErr),
			"dim":  r.NewStyle().Foreground(cDim),
			"":     r.NewStyle(),
		},
		header: r.NewStyle().Foreground(cAccent).Bold(true),
		folder: r.NewStyle().Foreground(cText),
	}, nil
}

// cell pads s to width first and colours it after, so the ANSI codes do not break the columns.
func (s listStyles) cell(class, text string, width int) string {
	if width > 0 {
		text = fmt.Sprintf("%-*s", width, text)
	}
	return s.class[class].Render(text)
}

func printList(root string, st listStyles) {
	rels, miss, errs := Discover(root)
	ctx := context.Background()
	if err := FillInstalled(ctx, rels); err != nil {
		fmt.Fprintln(os.Stderr, "helm list:", err)
	}
	FillImages(ctx, rels)
	FillLatest(ctx, rels)
	writeList(os.Stdout, st, rels, miss)
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, st.cell("err", "error:", 0), e)
	}
}

var listWidths = []int{30, 24, 22, 14, 12, 14}

func writeList(w io.Writer, st listStyles, rels []Release, miss []Missing) {
	var h []string
	for i, name := range []string{"FOLDER", "RELEASE", "NAMESPACE", "INSTALLED", "PINNED", "LATEST"} {
		h = append(h, fmt.Sprintf("%-*s", listWidths[i], name))
	}
	fmt.Fprintln(w, st.header.Render(strings.Join(h, " ")+" STATUS"))
	for _, r := range rels {
		fmt.Fprintln(w, strings.Join([]string{
			st.folder.Render(fmt.Sprintf("%-*s", listWidths[0], r.Folder)),
			st.cell("", r.Name, listWidths[1]),
			st.cell("dim", r.Namespace, listWidths[2]),
			st.cell("", dash(r.Installed), listWidths[3]),
			st.cell(pinnedClass(r), dash(r.Version), listWidths[4]),
			st.cell(latestClass(r), latestCell(r), listWidths[5]),
			st.cell(statusClass(r.Status), r.Status, 0),
		}, " "))
	}
	for _, r := range rels {
		for _, rk := range r.Risks {
			fmt.Fprintln(w, st.cell("err", "! "+r.Name+":", 0), rk)
		}
		if r.ImageMismatch() {
			fmt.Fprintln(w, st.cell("warn", "⚠ "+r.Name+":", 0), fmt.Sprintf("chart default app %s, but running %s (image tag set in values)",
				r.AppVersion, strings.Join(r.MainImages(), ", ")))
		}
	}
	for _, m := range miss {
		fmt.Fprintln(w, st.cell("dim", fmt.Sprintf("%-*s (no %s; values: %v)", listWidths[0], m.Folder, DescriptorFile, m.Values), 0))
	}
}
