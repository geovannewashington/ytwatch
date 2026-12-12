package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func TestMascotKeepsItsShapeInEveryPose(t *testing.T) {
	for _, mood := range []mascotMood{moodIdle, moodSearching, moodSad} {
		for step := 0; step < 2; step++ {
			rows := mascotRows(mood, step, false)
			if len(rows) != mascotHeight {
				t.Fatalf("mood %d: %d rows, want %d", mood, len(rows), mascotHeight)
			}
			for i, row := range rows {
				if w := lipgloss.Width(row); w != mascotWidth {
					t.Errorf("mood %d step %d row %d is %d columns wide, want %d: %q", mood, step, i, w, mascotWidth, row)
				}
			}
		}
	}
	// The antennae move while searching and stay still otherwise.
	if mascotRows(moodSearching, 0, false)[0] == mascotRows(moodSearching, 1, false)[0] {
		t.Error("the antennae should move while searching")
	}
	if mascotRows(moodIdle, 0, false)[0] != mascotRows(moodIdle, 1, false)[0] {
		t.Error("the antennae should not move when idle")
	}
}

func TestEmptyListFitsItsPaneAndFallsBackToTextWhenSmall(t *testing.T) {
	m := New("")
	for _, size := range [][2]int{{60, 20}, {40, 12}, {30, 8}, {30, 6}, {10, 4}} {
		lines := m.renderEmptyList(size[0], size[1])
		if len(lines) > size[1] {
			t.Errorf("%v: %d lines do not fit", size, len(lines))
		}
		for _, line := range lines {
			if w := lipgloss.Width(line); w > size[0] {
				t.Errorf("%v: a line is %d columns wide", size, w)
			}
		}
	}
	if got := len(m.renderEmptyList(30, 6)); got != 1 {
		t.Errorf("a small pane shows only the text, got %d lines", got)
	}
}

func TestEmptyListNamesTheActiveFilters(t *testing.T) {
	m := New("")
	m.searchMode, m.searchDone = false, true
	m.filters = youtube.Filters{Type: youtube.TypeLive}
	got := strings.Join(m.renderEmptyList(80, 4), "\n")
	if !strings.Contains(got, "filter: Live") {
		t.Errorf("the message should name the filter, got %q", got)
	}
	m.filters = youtube.Filters{Type: youtube.TypeLive, Date: 2}
	got = strings.Join(m.renderEmptyList(80, 4), "\n")
	if !strings.Contains(got, "filters: Live, ") {
		t.Errorf("two filters should use the plural, got %q", got)
	}
	m.filters = youtube.Filters{}
	got = strings.Join(m.renderEmptyList(80, 4), "\n")
	if strings.Contains(got, "filter:") {
		t.Errorf("no filter is on, got %q", got)
	}
}

func TestEmptySearchIsNotShownAsAFailure(t *testing.T) {
	m := New("")
	m.filters = youtube.Filters{Type: youtube.TypeLive}
	m.searchMode = false
	m.handleSearchEvent(youtube.Event{Kind: youtube.EventSearchDone})
	got := strings.Join(m.renderEmptyList(80, 4), "\n")
	if strings.Contains(got, "failed") || !strings.Contains(got, "filter: Live") {
		t.Errorf("an empty search should name the filter, got %q", got)
	}
}

func TestWatchyBlinksWithoutChangingHisShape(t *testing.T) {
	for _, mood := range []mascotMood{moodIdle, moodSad} {
		open, closed := mascotRows(mood, 0, false), mascotRows(mood, 0, true)
		if open[2] == closed[2] || strings.Contains(closed[2], "•") {
			t.Errorf("mood %d: the eyes should close: %q -> %q", mood, open[2], closed[2])
		}
		for i, row := range closed {
			if lipgloss.Width(row) != mascotWidth {
				t.Errorf("mood %d row %d is %d columns wide while blinking", mood, i, lipgloss.Width(row))
			}
		}
	}

	// He keeps his eyes on the results while he searches.
	if strings.Join(renderMascot(20, moodSearching, 0, true), "") != strings.Join(renderMascot(20, moodSearching, 0, false), "") {
		t.Error("a searching Watchy does not blink")
	}
}

func TestTheBlinkTimersCloseAndOpenTheEyesAndStopWithoutAnimations(t *testing.T) {
	m := New("")
	if cmd := m.Init(); cmd == nil {
		t.Fatal("Init should start the blink timer")
	}

	m.Update(blinkMsg{})
	if !m.blink {
		t.Fatal("the eyes should close")
	}
	m.Update(blinkOpenMsg{})
	if m.blink {
		t.Fatal("the eyes should open again")
	}

	m.animations = animOff
	m.Update(blinkMsg{})
	if m.blink {
		t.Error("with the animations off Watchy does not blink")
	}
	if _, cmd := m.Update(blinkOpenMsg{}); cmd != nil {
		t.Error("with the animations off the timers stop")
	}
}

func TestWatchyGreetsAtTheStartAndTheHintStaysUnderTheGreeting(t *testing.T) {
	m := New("")
	m.greeting = greetings[0]
	text := ansi.Strip(strings.Join(m.renderEmptyList(70, 20), "\n"))
	for _, want := range []string{greetings[0], "Type your search and press Enter"} {
		if !strings.Contains(text, want) {
			t.Errorf("the empty list lacks %q:\n%s", want, text)
		}
	}

	m.searchMode = false
	if text = ansi.Strip(strings.Join(m.renderEmptyList(70, 20), "\n")); !strings.Contains(text, "Press i to search") {
		t.Errorf("the hint should follow the mode:\n%s", text)
	}

	// After a search the greeting is gone, and so are errors' hints.
	m.searchDone = true
	if text = ansi.Strip(strings.Join(m.renderEmptyList(70, 20), "\n")); strings.Contains(text, greetings[0]) {
		t.Errorf("Watchy only greets before the first search:\n%s", text)
	}
}

func TestEveryGreetingFitsAndOneIsPicked(t *testing.T) {
	noon := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for range 300 {
		seen[pickGreeting(noon)] = true
	}
	if len(seen) < 2 {
		t.Error("the greeting should change from run to run")
	}

	all := slices.Clone(greetings)
	for _, list := range greetingsByPart {
		all = append(all, list...)
	}
	for _, g := range all {
		if w := lipgloss.Width(g); w > 44 || strings.ContainsAny(g, "—–") {
			t.Errorf("greeting %q: %d columns or a dash", g, w)
		}
	}
}

func TestTheTimeOfDayChoosesTheGreetings(t *testing.T) {
	for hour, want := range map[int]string{0: "night", 4: "night", 5: "morning", 11: "morning", 12: "afternoon",
		17: "afternoon", 18: "evening", 21: "evening", 22: "night", 23: "night"} {
		if got := partOfDay(hour); got != want {
			t.Errorf("hour %d is %s, want %s", hour, got, want)
		}
	}
	for part, list := range greetingsByPart {
		if len(list) == 0 {
			t.Errorf("no greetings for the %s", part)
		}
	}

	// A morning run gives a morning greeting often, and never an evening one.
	morning := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	found := false
	for range 500 {
		g := pickGreeting(morning)
		found = found || slices.Contains(greetingsByPart["morning"], g)
		if slices.Contains(greetingsByPart["evening"], g) || slices.Contains(greetingsByPart["night"], g) {
			t.Fatalf("a morning greeting for the wrong time: %q", g)
		}
	}
	if !found {
		t.Error("a morning should get a morning greeting sometimes")
	}
}

func TestASmallPaneKeepsTheHintInsteadOfTheGreeting(t *testing.T) {
	m := New("")
	m.greeting = greetings[0]
	m.searchMode = false
	for _, size := range [][2]int{{60, 8}, {60, 9}, {6, 20}} {
		text := ansi.Strip(strings.Join(m.renderEmptyList(size[0], size[1]), "\n"))
		if strings.Contains(text, greetings[0]) {
			t.Errorf("%v: no room for both, so no greeting:\n%s", size, text)
		}
		if size[0] > 40 && !strings.Contains(text, "Press i to search") {
			t.Errorf("%v: the hint is lost:\n%s", size, text)
		}
	}
}
