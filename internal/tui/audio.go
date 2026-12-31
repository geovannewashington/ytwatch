package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/player"
)

// Audio plays in an mpv without a window. The status line shows it, and p gives
// the keyboard to mpv: then every key does what it does in mpv, also those of
// the user's own input.conf, until Esc. Only one plays at a time, as two could
// not be told apart.

const (
	audioInterval        = time.Second
	audioFocusedInterval = 250 * time.Millisecond
)

// audioPlayback is the audio that plays.
type audioPlayback struct {
	start   *launch         // nil when no audio plays
	ids     []string        // of the videos
	process *player.Process // nil while it starts
	remote  *player.Remote
	state   player.AudioState
	focused bool // mpv gets the keys
	ticking bool
}

type (
	audioTickMsg    struct{}
	audioChangedMsg struct{} // mpv said that something changed
)

func (m *Model) audioPlays() bool { return m.audio.start != nil }

// stopAudio ends the audio that plays.
func (m *Model) stopAudio() {
	if m.audioPlays() {
		m.audio.start.cancel()
	}
	m.audio = audioPlayback{ticking: m.audio.ticking}
}

// tickAudio reads the time of the audio, more often while its keys are used.
func (m *Model) tickAudio() tea.Cmd {
	if m.audio.ticking || m.audio.remote == nil {
		return nil
	}
	m.audio.ticking = true
	m.readAudio()

	interval := audioInterval
	if m.audio.focused {
		interval = audioFocusedInterval
	}

	return tea.Tick(interval, func(time.Time) tea.Msg { return audioTickMsg{} })
}

func (m *Model) readAudio() {
	if m.audio.remote != nil {
		m.audio.state = m.audio.remote.State()
	}
}

// focusPlayer gives the keyboard to mpv.
func (m *Model) focusPlayer() {
	if !m.audioPlays() {
		m.status = "No audio is playing" + noteMark + "a turns on audio only, then Enter plays"
		return
	}

	m.audio.focused = true
}

// handlePlayerKey gives a key to mpv, and Esc gives the keyboard back.
func (m *Model) handlePlayerKey(msg tea.KeyMsg) tea.Cmd {
	if msg.String() == "esc" {
		m.audio.focused = false
		return nil
	}

	if msg.Paste || m.audio.remote == nil {
		return nil
	}

	// Keys that are pressed fast come together in one message.
	keys := []tea.KeyMsg{msg}
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 {
		keys = nil
		for _, r := range msg.Runes {
			keys = append(keys, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: msg.Alt})
		}
	}

	for _, key := range keys {
		name := mpvKey(key)
		if name != "" && m.audio.remote.Key(name) != nil {
			m.stopAudio()
			m.status = "Audio stopped" + noteMark + "mpv did not answer"

			break
		}
	}

	return nil // mpv tells what changed
}

// mpvKeys are the names that mpv has for the keys that are not a character.
var mpvKeys = map[string]string{
	" ": "SPACE", "#": "SHARP",
	"up": "UP", "down": "DOWN", "left": "LEFT", "right": "RIGHT",
	"enter": "ENTER", "tab": "TAB", "backspace": "BS", "delete": "DEL", "insert": "INS",
	"home": "HOME", "end": "END", "pgup": "PGUP", "pgdown": "PGDWN",
	"f1": "F1", "f2": "F2", "f3": "F3", "f4": "F4", "f5": "F5", "f6": "F6",
	"f7": "F7", "f8": "F8", "f9": "F9", "f10": "F10", "f11": "F11", "f12": "F12",
}

// mpvKey is the name of a key in mpv, such as "Shift+LEFT", or "" when mpv has
// none for it.
func mpvKey(msg tea.KeyMsg) string {
	key, prefix := msg.String(), ""
	for _, modifier := range []struct{ ours, theirs string }{
		{"alt+", "Alt+"}, {"ctrl+", "Ctrl+"}, {"shift+", "Shift+"},
	} {
		if rest, ok := strings.CutPrefix(key, modifier.ours); ok && rest != "" {
			key, prefix = rest, prefix+modifier.theirs
		}
	}

	if name := mpvKeys[key]; name != "" {
		return prefix + name
	}
	if utf8.RuneCountInString(key) != 1 {
		return ""
	}

	return prefix + key
}

const (
	audioBarWidth = 20
	minAudioTitle = 16
)

// audioMoves reports whether audio is heard now.
func (m *Model) audioMoves() bool {
	return m.audio.remote != nil && !m.audio.state.Loading && !m.audio.state.Paused
}

// renderAudio is the status line while audio plays, in width columns: whether
// it plays, where it is and what it is. In a pause the equalizer lies flat and
// all of it changes colour, so one look is enough.
func (m *Model) renderAudio(width int) string {
	state := m.audio.state

	title := clean(state.Title)
	if title == "" || state.Loading {
		title = clean(m.audioTitle())
	}
	if state.Tracks > 1 {
		title = fmt.Sprintf("%d/%d %s", state.Track, state.Tracks, title)
	}

	style, bars, head := playingStyle, equalizer(m.spinnerFrame, 3), "Playing"
	switch {
	case m.audio.remote == nil || state.Loading:
		style, head = metaStyle, "Loading"
	case state.Paused:
		style, head = shortBadgeStyle, "Paused "
	}
	if !m.audioMoves() {
		bars = style.Render(strings.Repeat(eqFrames[0], 3))
	}

	line := bars + " " + style.Bold(true).Render(head)
	if m.audio.remote != nil && !state.Loading {
		line += "  " + style.Render(clock(state.Position))
		if state.Duration > 0 {
			if width >= 80 {
				line += " " + audioBar(state, style)
			}
			line += metaStyle.Render(" " + clock(state.Duration))
		}
	}

	var changed []string // what is not as usual
	switch {
	case state.Loading || m.audio.remote == nil:
	case state.Muted:
		changed = append(changed, "muted")
	case state.Volume != 100:
		changed = append(changed, fmt.Sprintf("vol %d%%", state.Volume))
	}
	if state.Speed != 0 && state.Speed != 1 {
		changed = append(changed, fmt.Sprintf("%.2gx", state.Speed))
	}
	end := ""
	if len(changed) > 0 {
		end = "  " + shortBadgeStyle.Render(strings.Join(changed, " · "))
	}

	if room := width - lipgloss.Width(line) - lipgloss.Width(end) - 2; room >= minAudioTitle {
		line += "  " + truncate(title, room)
	}
	line = ansi.Truncate(line+end, width, "")

	return line + strings.Repeat(" ", max(0, width-lipgloss.Width(line)))
}

// audioBar shows how much of the audio was heard.
func audioBar(state player.AudioState, style lipgloss.Style) string {
	done := int(float64(audioBarWidth)*float64(state.Position)/float64(state.Duration) + 0.5)
	done = min(max(done, 0), audioBarWidth)

	return style.Render(strings.Repeat("━", done)) + metaStyle.Render(strings.Repeat("─", audioBarWidth-done))
}

// audioTitle is the title to show before mpv says one.
func (m *Model) audioTitle() string {
	for _, id := range m.audio.ids {
		if title := m.playing[id]; title != "" {
			return title
		}
	}

	return ""
}

// clock writes a time as 4:05 or 1:02:03.
func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}

	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
