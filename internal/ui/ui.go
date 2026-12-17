// Package ui provides shared lipgloss styles and output formatting helpers.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"golang.org/x/term"
)

// Symbols used in status output.
const (
	SymOK       = "✓"
	SymWarn     = "⚠"
	SymFail     = "!"
	SymUp       = "↑"
	SymLink     = "→"
	SymPlan     = "→" // a step that would run under --dry-run
	SymBusy     = "~" // in-progress indicator for the progress bar
	SymSkipped  = "ø" // slot exists but was structurally skipped (e.g. no remote)
	SymReadOnly = "◇" // a read-only member pinned to a ref (ADR 0024)
)

// Color reports whether ANSI styling and interactive decoration are enabled
// (ADR 0032). It is set once by Configure before a command runs; tests that
// call command functions directly keep the default enabled styling.
var Color = true

// Styles.
var (
	OK     = lipgloss.NewStyle().Foreground(lipgloss.Color("2")) // green
	Warn   = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // yellow
	Fail   = lipgloss.NewStyle().Foreground(lipgloss.Color("1")) // red
	Muted  = lipgloss.NewStyle().Foreground(lipgloss.Color("8")) // bright black / grey
	Bold   = lipgloss.NewStyle().Bold(true)
	Header = Muted.Bold(true)
)

// Configure sets the color policy from --color and the environment.
// mode is "auto", "always", or "never". In auto mode, CLICOLOR_FORCE wins,
// then a non-empty NO_COLOR disables color, then TERM=dumb disables it, and
// otherwise color follows whether stdout is a terminal (ADR 0032 D1).
func Configure(mode string) error {
	switch mode {
	case "auto":
		Color = autoColor(os.Getenv, term.IsTerminal(int(os.Stdout.Fd())))
	case "always":
		Color = true
	case "never":
		Color = false
	default:
		return fmt.Errorf("invalid --color value %q: use auto, always, or never", mode)
	}
	applyStyles()
	return nil
}

// autoColor is the auto-mode decision, split out from Configure so tests can
// supply the environment and terminal state directly.
func autoColor(getenv func(string) string, stdoutIsTTY bool) bool {
	if force := getenv("CLICOLOR_FORCE"); force != "" && force != "0" {
		return true
	}
	if getenv("NO_COLOR") != "" {
		return false
	}
	if strings.EqualFold(getenv("TERM"), "dumb") {
		return false
	}
	return stdoutIsTTY
}

// applyStyles rebuilds the package styles for the current Color policy. Styles
// are plain when color is disabled, so callers keep using ui.OK.Render(...)
// without checking the policy themselves.
func applyStyles() {
	if !Color {
		plain := lipgloss.NewStyle()
		OK, Warn, Fail, Muted, Bold, Header = plain, plain, plain, plain, plain, plain
		return
	}
	OK = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	Warn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	Fail = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	Muted = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	Bold = lipgloss.NewStyle().Bold(true)
	Header = Muted.Bold(true)
}

// SectionHeader renders a bold+muted label followed by a muted trailing rule,
// e.g. "REPOS ────────────────────────────". When color/decorations are
// disabled, only the label is printed (ADR 0032 D2).
func SectionHeader(label string) string {
	if !Color {
		return Header.Render(label)
	}
	const ruleLen = 30
	return Header.Render(label) + " " + Muted.Render(strings.Repeat("─", ruleLen))
}

// Table is an ANSI-aware columnar writer. Call Row for each line, then Flush.
// Columns are padded to the widest value using lipgloss's table package, which
// measures visual width rather than byte length so styled cells align correctly.
type Table struct {
	w   io.Writer
	tbl *table.Table
}

// NewTableWriter returns a Table writing to w.
func NewTableWriter(w io.Writer) *Table {
	tbl := table.New().
		BorderTop(false).
		BorderBottom(false).
		BorderLeft(false).
		BorderRight(false).
		BorderColumn(false).
		BorderHeader(false).
		StyleFunc(func(_, _ int) lipgloss.Style {
			return lipgloss.NewStyle().PaddingRight(2)
		})
	return &Table{w: w, tbl: tbl}
}

// Row writes one row. Fields are padded per-column for alignment.
func (t *Table) Row(fields ...string) {
	t.tbl.Row(fields...)
}

// Flush finalises the table alignment and writes all output.
func (t *Table) Flush() {
	if s := t.tbl.String(); s != "" {
		_, _ = fmt.Fprintln(t.w, s)
	}
}
