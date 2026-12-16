package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/geovannewashington/ytwatch/internal/subs"
)

func TestNoHelpTextIsCutOff(t *testing.T) {
	const columnWidth = 46 // a column of the help in the narrowest layout that fits
	for _, row := range helpRows() {
		if got := lipgloss.Width(row.text); got > columnWidth-helpKeyWidth-2 {
			t.Errorf("%q is %d wide and is cut off", row.text, got)
		}
	}
}

func TestAChannelWithoutShortsSaysSoInItsRow(t *testing.T) {
	m := New("")
	m.width, m.height = 120, 40
	m.followsPath = filepath.Join(t.TempDir(), "subs.json")
	m.follows = []subs.Sub{{ID: "UCabcdefghijklmnopqrstuv", Name: "A", HideShorts: true}}
	m.items = m.subCards()
	m.searchMode = false

	// The badge is the Short badge, crossed out, without words of its own.
	if view := m.View(); !strings.Contains(view, "⚡ SHORT") || strings.Contains(view, "OFF") ||
		!strings.Contains(view, "x show shorts") {
		t.Errorf("the card does not show that Shorts are off:\n%s", view)
	}
}
