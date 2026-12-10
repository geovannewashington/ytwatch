package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// The mouse is an alternative to the keys, not a second set of commands. Most
// events are turned into the key that does the same, so every screen keeps
// one place that decides what a key does (and the modes that must not be
// reached, like the search line, stay closed to the mouse).

const (
	// doubleClickWindow is the time between two clicks on the same result that
	// makes them a double click.
	doubleClickWindow = 400 * time.Millisecond
	// wheelPreviewLines is how many lines one wheel step scrolls in the preview
	// and in the comments.
	wheelPreviewLines = 3

	// The screen: the header has 3 lines, then the top border of the panes.
	headerLines   = 3
	searchLineRow = 1
	paneBorder    = 1
	panePadding   = 1
)

// dragState is what the held left button is doing. A drag that starts on the
// border between the panes moves it. A drag that starts on a result selects the
// results from there to where the mouse is, like V and j or k.
type dragState struct {
	kind   dragKind
	anchor int // the result where the drag started
	lastY  int // the row of the mouse at the last step of a dragPreview
}

type dragKind int

const (
	dragNone dragKind = iota
	dragBorder
	dragResults
	dragPreview // the text of the preview follows the mouse
)

// lastClick is the result that was clicked last and when, to find a double
// click.
type lastClick struct {
	index int
	at    time.Time
}

// press sends key to the model as if it was typed.
func (m *Model) press(key tea.KeyMsg) tea.Cmd {
	_, cmd := m.Update(key)

	return cmd
}

// handleMouse is the reaction to a mouse event. Only presses and the wheel do
// something: releases and motion are ignored.
func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if !m.mouseOn {
		return nil
	}

	switch msg.Action {
	case tea.MouseActionRelease:
		m.drag = dragState{}

		return nil
	case tea.MouseActionMotion:
		return m.dragTo(msg)
	}

	// These own the keyboard in a way that the mouse must not break: a typed
	// line that a click could cut in half, or a question that waits for y.
	if m.searchMode || m.confirmQuit || m.confirm != nil {
		return nil
	}

	m.playFirst = false

	wheel := 0
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		wheel = -1
	case tea.MouseButtonWheelDown:
		wheel = 1
	}

	if m.menuOpen() {
		return m.mouseInMenu(msg, wheel)
	}

	if m.showComments {
		return m.mouseInComments(msg, wheel)
	}

	if msg.Button == tea.MouseButtonRight {
		return m.press(tea.KeyMsg{Type: tea.KeyEsc}) // back, like the back button of a browser
	}

	inResults := m.overResults(msg.X)

	if wheel != 0 {
		if !inResults {
			m.scrollPreview(wheel * wheelPreviewLines)

			return nil
		}

		m.moveSelection(wheel)

		return m.scheduleThumbnail()
	}

	if msg.Button == tea.MouseButtonMiddle {
		// Marks the result under the mouse, like Space on it.
		if index, ok := m.resultAt(msg.Y); ok && inResults {
			m.selected, m.previewScroll = index, 0
			m.keepSelectionVisible()

			return m.press(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		}

		return nil
	}

	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	switch {
	case msg.Y == searchLineRow:
		return m.press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	case !inResults && !m.onBorder(msg.X):
		m.focus = previewPane
		m.drag = dragState{kind: dragPreview, lastY: msg.Y} // drag the text up or down

		return nil
	}

	if m.onBorder(msg.X) {
		m.drag = dragState{kind: dragBorder}

		return nil
	}

	m.focus = resultsPane

	if m.channel != nil && msg.Y == headerLines+paneBorder {
		return m.clickChannelTab(msg.X)
	}

	index, ok := m.resultAt(msg.Y)
	if !ok {
		return nil
	}

	m.drag = dragState{kind: dragResults, anchor: index}
	now := m.now()
	double := m.click.index == index && !m.click.at.IsZero() && now.Sub(m.click.at) <= doubleClickWindow
	m.click = lastClick{index: index, at: now}

	if m.selected != index {
		m.selected, m.previewScroll = index, 0
		m.keepSelectionVisible()
	}

	if double {
		m.click = lastClick{}

		return m.press(tea.KeyMsg{Type: tea.KeyEnter}) // the same as Enter: play, or open it
	}

	return m.scheduleThumbnail()
}

// mouseInMenu is the mouse in a screen that takes the place of the lists. The
// wheel moves like the arrow keys, a right click closes it, and a click on an
// option chooses it. A left click closes the help, which has nothing to choose.
func (m *Model) mouseInMenu(msg tea.MouseMsg, wheel int) tea.Cmd {
	switch {
	case wheel < 0:
		return m.press(tea.KeyMsg{Type: tea.KeyUp})
	case wheel > 0:
		return m.press(tea.KeyMsg{Type: tea.KeyDown})
	case msg.Button == tea.MouseButtonRight, msg.Button == tea.MouseButtonLeft && m.showHelp:
		return m.press(tea.KeyMsg{Type: tea.KeyEsc})
	case msg.Button != tea.MouseButtonLeft:
		return nil
	}

	lines := m.screenLines()
	enter := tea.KeyMsg{Type: tea.KeyEnter}

	switch {
	case m.showQuality:
		for i, level := range quality.Levels {
			label := level
			if level == quality.Best {
				label = "Best for your screen"
			}
			if _, y, ok := findOption(lines, label); ok && y == msg.Y {
				m.qualityDraft = i

				return m.press(enter)
			}
		}

	case m.showFormats:
		for i, f := range m.formats() {
			if _, y, ok := findOption(lines, fmt.Sprintf("%-5s", f)); ok && y == msg.Y {
				m.formatDraft = i

				return m.press(enter)
			}
		}

	case m.showFilters:
		// The columns are side by side from the first header, which is the
		// name of the first filter, and their options start two rows under it.
		x0, y0, ok := findText(lines, strings.ToUpper(youtube.Rows[0].Name))
		if !ok {
			return nil
		}

		col, option := (msg.X-x0)/filterColumnWidth, msg.Y-y0-2
		if msg.X < x0 || col >= len(youtube.Rows) || option < 0 || option >= len(youtube.Rows[col].Options) {
			return nil
		}

		m.filterCol = col
		m.filterDraft.Set(col, option)
	}

	return nil
}

// screenLines is the screen as plain text, one string for each row. Menus are
// centered boxes, so where an option is on screen is found in the text.
func (m *Model) screenLines() []string {
	return strings.Split(ansi.Strip(m.layout()), "\n")
}

// findText is the column and the row where text starts on the screen.
func findText(lines []string, text string) (x, y int, ok bool) {
	for row, line := range lines {
		if at := strings.Index(line, text); at >= 0 {
			return ansi.StringWidth(line[:at]), row, true
		}
	}

	return 0, 0, false
}

// findOption is where the option with label is in a menu: after the dot that
// marks the chosen one or the others.
func findOption(lines []string, label string) (x, y int, ok bool) {
	for _, dot := range []string{"○ ", "● "} {
		if x, y, ok = findText(lines, dot+label); ok {
			return x, y, true
		}
	}

	return 0, 0, false
}

// mouseInComments is the mouse while the comments are open in the place of the
// results. The wheel and a click work on the pane that the mouse is over, and a
// double click folds or opens the replies of a comment.
func (m *Model) mouseInComments(msg tea.MouseMsg, wheel int) tea.Cmd {
	c := &m.comments
	if c.finding {
		return nil // the text of the search is being typed
	}

	if msg.Button == tea.MouseButtonRight {
		return m.press(tea.KeyMsg{Type: tea.KeyEsc})
	}

	inComments := m.overResults(msg.X)

	if wheel != 0 {
		if !inComments {
			m.scrollPreview(wheel * wheelPreviewLines)

			return nil
		}

		m.focus = resultsPane
		if wheel < 0 {
			return m.press(tea.KeyMsg{Type: tea.KeyUp})
		}

		return m.press(tea.KeyMsg{Type: tea.KeyDown})
	}

	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	if m.onBorder(msg.X) {
		m.drag = dragState{kind: dragBorder}

		return nil
	}

	if !inComments {
		m.focus = previewPane
		m.drag = dragState{kind: dragPreview, lastY: msg.Y}

		return nil
	}

	m.focus = resultsPane

	// The comments start under the title, the count and a blank line.
	const above = 3
	line := msg.Y - (headerLines + paneBorder) - above
	if line < 0 || line >= len(c.lineRows) {
		return nil
	}

	row := c.lineRows[line]
	now := m.now()
	double := c.cursor == row && !m.click.at.IsZero() && now.Sub(m.click.at) <= doubleClickWindow
	c.cursor = row
	m.click = lastClick{index: row.thread*1000 + row.reply, at: now}

	if double {
		m.click = lastClick{}

		return m.press(tea.KeyMsg{Type: tea.KeyEnter})
	}

	return nil
}

// overResults reports whether column x is over the results pane. With a single
// pane (a narrow terminal, or no results yet) everything is the results.
func (m *Model) overResults(x int) bool {
	if m.width < wideWidth || len(m.items) == 0 && len(m.parents) == 0 {
		return true
	}

	resultsWidth, _ := m.paneWidths()

	return x < m.margin+resultsWidth+2*(paneBorder+panePadding)
}

// resultAt is the result drawn in terminal row y of the results pane. Each
// result has two rows, and the rows start under the tab bar of a channel.
func (m *Model) resultAt(y int) (int, bool) {
	first := headerLines + paneBorder + m.channelBarLines()
	if y < first {
		return 0, false
	}

	row := (y - first) / 2
	visible := max(1, (m.bodyHeight()-m.channelBarLines()-1)/2)
	index := m.top + row

	if row >= visible || index >= len(m.items) {
		return 0, false
	}

	return index, true
}

// clickChannelTab opens the tab of the bar that is under column x. When the bar
// is too narrow to list the tabs, it shows only the open one, and a click goes
// to the next tab.
func (m *Model) clickChannelTab(x int) tea.Cmd {
	resultsWidth, _ := m.paneWidths()
	if m.width < wideWidth || len(m.items) == 0 && len(m.parents) == 0 {
		resultsWidth = m.width - 2*(paneBorder+panePadding)
	}

	available := m.channel.available()
	labels := make([]int, len(available)) // the width of each tab as drawn
	total := 0

	for position, tab := range available {
		width := lipgloss.Width(strconv.Itoa(position+1) + " " + youtube.ChannelTabs[tab])
		if tab == m.channel.tab {
			width += 2 // the brackets
		}

		labels[position] = width
		total += width
	}

	const gap = 2
	total += gap * (len(available) - 1)

	if total > resultsWidth {
		return m.switchChannelTab(1)
	}

	at := m.margin + paneBorder + panePadding
	for position, width := range labels {
		if x >= at && x < at+width {
			return m.jumpChannelTab(position)
		}

		at += width + gap
	}

	return nil
}

// onBorder reports whether column x is on the border between the two panes,
// which a drag moves. It is the right edge of the results pane and the left
// edge of the preview.
func (m *Model) onBorder(x int) bool {
	if m.width < wideWidth || len(m.items) == 0 && len(m.parents) == 0 {
		return false
	}

	resultsWidth, _ := m.paneWidths()
	edge := m.margin + resultsWidth + 2*(paneBorder+panePadding)

	return x == edge-1 || x == edge
}

// dragTo follows the mouse while the left button is held.
func (m *Model) dragTo(msg tea.MouseMsg) tea.Cmd {
	if msg.Button != tea.MouseButtonLeft {
		return nil
	}

	switch m.drag.kind {
	case dragBorder:
		content := m.width - 2*2*(paneBorder+panePadding)
		if content <= 0 {
			return nil
		}

		// The results pane is as wide as the mouse is far from the left edge.
		resultsWidth := msg.X - m.margin - 2*(paneBorder+panePadding)

		return m.setShare((resultsWidth*100 + content/2) / content)

	case dragPreview:
		m.scrollPreview(m.drag.lastY - msg.Y) // the text follows the mouse
		m.drag.lastY = msg.Y

		return nil

	case dragResults:
		// Above or under the list the selection goes on to the first or the
		// last row that shows, and the list scrolls with it.
		first := headerLines + paneBorder + m.channelBarLines()
		index := m.top + (msg.Y-first)/2
		if msg.Y < first {
			index = m.top - 1
		}

		index = min(max(index, 0), len(m.items)-1, m.top+max(1, m.pageSize())-1)
		if len(m.items) == 0 || index == m.selected {
			return nil
		}

		if !m.visual {
			m.visual, m.visualAnchor = true, m.drag.anchor
		}

		m.selected, m.previewScroll = index, 0
		m.keepSelectionVisible()

		return m.scheduleThumbnail()
	}

	return nil
}
