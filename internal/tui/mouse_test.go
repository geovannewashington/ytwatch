package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func mouseModel(t *testing.T) *Model {
	t.Helper()
	m := New("")
	m.SetConfig(config.Default())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.searchMode = false // how ytwatch opens without a query
	for _, id := range []string{"video000001", "video000002", "video000003", "video000004"} {
		m.items = append(m.items, media.Video{ID: id, Title: id, Detailed: true, URL: "https://www.youtube.com/watch?v=" + id})
	}

	return m
}

func click(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
}

func TestWheelMovesTheSelectionAndTheClickSelectsTheRow(t *testing.T) {
	m := mouseModel(t)

	m.Update(tea.MouseMsg{X: 5, Y: 6, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.selected != 1 {
		t.Errorf("wheel down: selected = %d, want 1", m.selected)
	}

	// The rows start at screen row 4, two rows for each result: row 8 is the third.
	m.Update(click(5, 8))
	if m.selected != 2 {
		t.Errorf("click on the third result: selected = %d", m.selected)
	}

	m.Update(click(5, 30)) // under the last result: nothing there
	if m.selected != 2 {
		t.Errorf("click on an empty row moved the selection to %d", m.selected)
	}
}

func TestDoubleClickPlaysAndASlowSecondClickDoesNot(t *testing.T) {
	out := fakeMPV(t)
	now := time.Now()
	m := mouseModel(t)
	m.clock = func() time.Time { return now }

	m.Update(click(5, 6))
	now = now.Add(2 * doubleClickWindow)
	m.Update(click(5, 6))
	if len(m.playing) != 0 {
		t.Fatal("two slow clicks played the video")
	}

	now = now.Add(doubleClickWindow / 4)
	_, cmd := m.Update(click(5, 6))
	startMPV(t, m, cmd)
	if args := mpvArgs(t, out); !strings.Contains(args, "video000002") {
		t.Errorf("a double click should play the second result:\n%s", args)
	}
}

func TestMouseIsIgnoredWhenOffOrWhileTyping(t *testing.T) {
	m := mouseModel(t)
	m.mouseOn = false
	m.Update(click(5, 6))
	if m.selected != 0 {
		t.Error("the mouse is off, but a click selected a row")
	}

	m.mouseOn = true
	m.searchMode = true
	m.Update(click(5, 6))
	if m.selected != 0 {
		t.Error("a click changed the list while the search line was open")
	}
}

func TestClickOnAChannelTabOpensIt(t *testing.T) {
	m := mouseModel(t)
	m.channel = &channelView{url: "https://www.youtube.com/@x"}

	// "[1 Videos]" takes columns 2 to 11, two spaces, then "2 Shorts".
	m.Update(click(14, 4))
	if m.channel.tab != 1 {
		t.Errorf("tab = %d, want 1 (Shorts)", m.channel.tab)
	}
	if first, ok := m.resultAt(5); ok || first != 0 {
		t.Error("the rule under the tab bar is not a result")
	}
}

func motion(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion}
}

func TestDraggingTheBorderResizesThePanes(t *testing.T) {
	m := mouseModel(t)
	before := m.paneShare()
	resultsWidth, _ := m.paneWidths()
	edge := resultsWidth + 4

	m.Update(click(edge, 10))
	m.Update(motion(edge-20, 10))
	if got := m.paneShare(); got >= before {
		t.Errorf("share = %d, was %d: dragging left should shrink the results", got, before)
	}

	m.Update(motion(0, 10))
	if got := m.paneShare(); got != config.MinResultsWidth {
		t.Errorf("share = %d, want the minimum %d", got, config.MinResultsWidth)
	}

	m.Update(tea.MouseMsg{X: 0, Y: 10, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	m.Update(motion(edge, 10))
	if m.paneShare() != config.MinResultsWidth {
		t.Error("the border moved after the button was released")
	}
}

func TestDraggingOverResultsSelectsARange(t *testing.T) {
	m := mouseModel(t)

	m.Update(click(5, 4)) // the first result
	m.Update(motion(5, 8))
	if !m.visual || m.visualAnchor != 0 || m.selected != 2 {
		t.Errorf("visual = %v, anchor = %d, selected = %d; want a range from 0 to 2", m.visual, m.visualAnchor, m.selected)
	}

	m.Update(tea.MouseMsg{X: 5, Y: 8, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if !m.visual {
		t.Error("the range should stay selected after the button is released")
	}
}

func TestMKeyTurnsTheMouseOffAndOn(t *testing.T) {
	m := mouseModel(t)

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if m.mouseOn {
		t.Fatal("m should turn the mouse off")
	}

	m.Update(click(5, 8))
	if m.selected != 0 {
		t.Error("a click did something with the mouse off")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if !m.mouseOn {
		t.Error("m should turn the mouse on again")
	}
}

func TestClickOnAQualityOptionChoosesIt(t *testing.T) {
	m := mouseModel(t)
	m.showQuality = true
	lines := m.screenLines()

	_, y, ok := findOption(lines, quality.Levels[2])
	if !ok {
		t.Fatalf("the option is not on screen:\n%s", strings.Join(lines, "\n"))
	}

	m.Update(click(60, y))
	if m.showQuality || m.quality != quality.Levels[2] {
		t.Errorf("quality = %q, menu open = %v", m.quality, m.showQuality)
	}
}

func TestClickOnAFilterOptionSetsItInItsColumn(t *testing.T) {
	m := mouseModel(t)
	m.showFilters = true
	m.filterDraft = youtube.Filters{}
	lines := m.screenLines()

	x0, y0, ok := findText(lines, "TYPE")
	if !ok {
		t.Fatalf("the filters are not on screen:\n%s", strings.Join(lines, "\n"))
	}

	// The third option of the second column.
	m.Update(click(x0+filterColumnWidth+3, y0+2+2))
	if m.filterCol != 1 || m.filterDraft.Duration != 2 {
		t.Errorf("column = %d, duration = %d, want 1 and 2", m.filterCol, m.filterDraft.Duration)
	}
}

func TestDraggingThePreviewScrollsItWithTheMouse(t *testing.T) {
	m := mouseModel(t)
	m.items[0].Description = strings.Repeat("a line of the description\n", 80)
	m.View()

	m.Update(click(100, 20))
	m.Update(motion(100, 15)) // up by 5 rows: the text follows, so it scrolls down
	if m.previewScroll != 5 {
		t.Errorf("previewScroll = %d, want 5", m.previewScroll)
	}

	m.Update(motion(100, 17))
	if m.previewScroll != 3 {
		t.Errorf("previewScroll = %d after dragging back down, want 3", m.previewScroll)
	}
}

func TestMiddleClickMarksTheResult(t *testing.T) {
	m := mouseModel(t)

	m.Update(tea.MouseMsg{X: 5, Y: 6, Button: tea.MouseButtonMiddle, Action: tea.MouseActionPress})
	// Like Space: the second result is marked and the cursor goes on.
	if !m.marked["video000002"] || len(m.marked) != 1 {
		t.Errorf("marked = %v", m.marked)
	}
}

func TestClickOnACommentSelectsItAndDoubleClickOpensItsReplies(t *testing.T) {
	now := time.Now()
	m := mouseModel(t)
	m.clock = func() time.Time { return now }
	m.showComments = true
	m.comments = commentsView{
		id: "video000001", done: true, unfolded: map[string]bool{},
		threads: []thread{
			{Comment: youtube.Comment{ID: "a", Author: "Ann", Text: "first"}},
			{Comment: youtube.Comment{ID: "b", Author: "Bob", Text: "second"}, replies: []youtube.Comment{{ID: "c", Author: "Cy", Text: "re"}}},
		},
	}
	m.View()

	// Under the pane title, the count and a blank line: 4+3 = row 7 is Ann's
	// name, 8 her text, 9 the gap, 10 Bob's name.
	m.Update(click(5, 10))
	if m.comments.cursor.thread != 1 {
		t.Fatalf("cursor = %+v, want the second thread", m.comments.cursor)
	}

	now = now.Add(doubleClickWindow / 4)
	m.Update(click(5, 10))
	if !m.comments.unfolded["b"] {
		t.Error("a double click should open the replies")
	}

	m.Update(tea.MouseMsg{X: 5, Y: 10, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.comments.cursor.thread != 0 {
		t.Errorf("the wheel up should move to the first comment, cursor = %+v", m.comments.cursor)
	}
}

func TestDraggingBelowTheListStopsAtTheLastRowThatShows(t *testing.T) {
	m := mouseModel(t)
	m.items = nil
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("video%06d", i)
		m.items = append(m.items, media.Video{ID: id, Title: id, Detailed: true, URL: "https://www.youtube.com/watch?v=" + id})
	}

	m.Update(click(5, 4))
	m.Update(motion(5, m.height-1)) // into the footer

	if last := m.top + m.pageSize() - 1; m.selected > last {
		t.Fatalf("selected %d is under the last row that shows (%d)", m.selected, last)
	}
}

func TestDraggingTheBorderResizesThePanesWithTheCommentsOpen(t *testing.T) {
	m := mouseModel(t)
	m.showComments = true
	m.comments = commentsView{id: "video000001", done: true, unfolded: map[string]bool{}}
	before := m.paneShare()
	resultsWidth, _ := m.paneWidths()
	edge := resultsWidth + 4

	m.Update(click(edge, 10))
	m.Update(motion(edge-20, 10))
	if m.paneShare() >= before {
		t.Errorf("share = %d, was %d", m.paneShare(), before)
	}
}
