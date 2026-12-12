package tui

import (
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Watchy is the mascot: a little round face with antennae, like a tiny TV. He
// shows in an empty list. Every glyph is one terminal column wide, which was
// checked in tmux, so the drawing keeps its shape.

type mascotMood int

const (
	moodIdle      mascotMood = iota // smiling
	moodSearching                   // wiggling his antennae, mouth open
	moodSad                         // flat mouth: an error or no results
)

// mascotHeight and mascotWidth are the size of the drawing.
const (
	mascotHeight = 4
	mascotWidth  = 7
)

// mouthColumn is where the mouth is in the last row.
const mouthColumn = 3

// mascotRows returns the rows of the drawing. step changes the pose over time
// and blink closes the eyes for a moment.
func mascotRows(mood mascotMood, step int, blink bool) []string {
	antennae := "  ╲ ╱  "
	mouth := "◡"
	switch mood {
	case moodSearching:
		if step%2 == 1 {
			antennae = "  ╱ ╲  "
		}
		mouth = "o"
	case moodSad:
		mouth = "─"
	}

	eyes := "│ • • │"
	if blink {
		eyes = "│ ─ ─ │"
	}

	return []string{
		antennae,
		"╭─────╮",
		eyes,
		"╰──" + mouth + "──╯",
	}
}

// eyeColumns are where the eyes are in the third row.
var eyeColumns = [...]int{2, 4}

// renderMascot draws Watchy centered in width columns. step counts the ticks
// of the screen's clock and moves the antennae while he searches. The parts
// are colored by where they are, not by what the character is, because the
// mouth can be the same character as the outline.
func renderMascot(width int, mood mascotMood, step int, blink bool) []string {
	rows := mascotRows(mood, step/2, blink && mood != moodSearching)
	out := make([]string, len(rows))

	for i, row := range rows {
		var b strings.Builder

		for col, r := range []rune(row) {
			text := string(r)

			switch {
			case r == ' ':
				b.WriteString(text)
			case i == 0:
				b.WriteString(metaStyle.Render(text))
			case i == len(rows)-1 && col == mouthColumn:
				b.WriteString(shortBadgeStyle.Render(text))
			case r == '•' || i == 2 && slices.Contains(eyeColumns[:], col):
				b.WriteString(keyStyle.Render(text)) // open or closed, an eye
			default:
				b.WriteString(playlistBadgeStyle.Render(text))
			}
		}

		out[i] = lipgloss.PlaceHorizontal(width, lipgloss.Center, b.String())
	}

	return out
}

// Watchy blinks now and then, like someone who is there. A clock that ticks
// all the time would wake the program for nothing, so the blink has timers of
// its own: one closes the eyes, and one opens them a moment later. Sometimes
// he blinks twice.
const (
	blinkLength   = 140 * time.Millisecond
	blinkMinWait  = 2500 * time.Millisecond
	blinkMaxExtra = 3500 * time.Millisecond
	doubleBlink   = 4 // one blink in this many is a double one
)

// blinkMsg closes the eyes, and openMsg opens them.
type (
	blinkMsg     struct{}
	blinkOpenMsg struct{}
)

// scheduleBlink waits a random time for the next blink.
func scheduleBlink() tea.Cmd {
	wait := blinkMinWait + time.Duration(rand.Int64N(int64(blinkMaxExtra)))

	return tea.Tick(wait, func(time.Time) tea.Msg { return blinkMsg{} })
}

// closeEyes is the answer to blinkMsg.
func (m *Model) closeEyes() tea.Cmd {
	m.blink = true

	return tea.Tick(blinkLength, func(time.Time) tea.Msg { return blinkOpenMsg{} })
}

// openEyes is the answer to blinkOpenMsg. It blinks again at once now and then,
// and otherwise waits for the next time.
func (m *Model) openEyes() tea.Cmd {
	m.blink = false
	if m.animations != animFull {
		return nil // the animations were turned off: the clock stops
	}

	if rand.IntN(doubleBlink) == 0 {
		return tea.Tick(blinkLength, func(time.Time) tea.Msg { return blinkMsg{} })
	}

	return scheduleBlink()
}

// greetings are what Watchy says when ytwatch opens, one of them each time.
var greetings = []string{
	"Hi! What are we watching today?",
	"Welcome back! Ready when you are.",
	"Hello there! Let's find something good.",
	"Hey! No ads, no feed, just your search.",
	"Good to see you! Search for anything.",
	"Hi, I am Watchy. Let's find a video.",
	"Hello! I hope you have time to spare.",
	"Hey there! What are you curious about?",
	"Ready to watch? Tell me what to fetch.",
	"Welcome! Everything runs right here.",
	"Hi again! The popcorn is not included.",
	"Hello! Let's learn something today.",
}

// greetingsByPart are greetings for a part of the day. They are mixed with the
// general ones, so the time of day shows up often but not every time.
var greetingsByPart = map[string][]string{
	"morning": {
		"Good morning! Coffee and a video?",
		"Good morning! What are we learning today?",
	},
	"afternoon": {
		"Good afternoon! Time for a break?",
		"Good afternoon! What are we watching?",
	},
	"evening": {
		"Good evening! Let's find something good.",
		"Good evening! Time to relax a little.",
	},
	"night": {
		"Still up? Let's find something calm.",
		"Late night? I will keep you company.",
	},
}

// partOfDay names the part of the day of an hour from 0 to 23.
func partOfDay(hour int) string {
	switch {
	case hour >= 5 && hour < 12:
		return "morning"
	case hour >= 12 && hour < 18:
		return "afternoon"
	case hour >= 18 && hour < 22:
		return "evening"
	}

	return "night"
}

// pickGreeting chooses a greeting at random, from the general ones and the ones
// for the time of day of now.
func pickGreeting(now time.Time) string {
	pool := append(slices.Clone(greetings), greetingsByPart[partOfDay(now.Hour())]...)

	return pool[rand.IntN(len(pool))]
}
