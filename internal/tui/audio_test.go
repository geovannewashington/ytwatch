package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/player"
	"github.com/geovannewashington/ytwatch/internal/theme"
)

func audioVideo(id string) media.Video {
	return media.Video{ID: id, Title: "Song " + id, Detailed: true, URL: "https://www.youtube.com/watch?v=" + id}
}

func TestAudioPlaysWithoutAWindow(t *testing.T) {
	out := fakeMPV(t)
	m := New("test")
	m.width, m.height = 140, 40
	m.cfg.MPV.Args = []string{"--force-window=yes", "--keep-open=yes"}
	m.audioOnly = true
	m.items = []media.Video{audioVideo("video000001")}

	cmd := m.playSelected()
	if !m.audioPlays() || !strings.Contains(m.renderFooter(), "Loading") {
		t.Errorf("footer = %q", m.renderFooter())
	}
	msg := startMPV(t, m, cmd)
	if m.audio.remote == nil {
		t.Fatal("the audio has no controls")
	}

	args := mpvArgs(t, out)
	if strings.Contains(args, "--force-window=immediate") ||
		strings.LastIndex(args, "--force-window=no") < strings.LastIndex(args, "--force-window=yes") ||
		!strings.Contains(args, "--idle=no") ||
		strings.LastIndex(args, "--keep-open=no") < strings.LastIndex(args, "--keep-open=yes") {
		t.Errorf("no setting may open a window or keep mpv at the end:\n%s", args)
	}

	m.Update(playerExitedMsg{process: msg.process, ids: msg.ids, videos: msg.videos})
	if m.audioPlays() || len(m.playing) != 0 {
		t.Error("the audio ended")
	}
}

func TestANewAudioReplacesTheOneThatPlays(t *testing.T) {
	fakeMPV(t)
	m := New("test")
	first := &launch{}
	m.audio = audioPlayback{start: first, ids: []string{"video000001"}}

	m.startPlayerWith([]media.Video{audioVideo("video000002")}, player.Options{AudioOnly: true})
	if !first.isCancelled() || m.audio.start == first {
		t.Error("the first audio should stop")
	}

	second := m.audio.start
	m.startPlayerWith([]media.Video{audioVideo("video000003")}, player.Options{})
	if second.isCancelled() || m.audio.start != second {
		t.Error("a video in a window leaves the audio alone")
	}
}

func TestTheStatusLineShowsTheAudio(t *testing.T) {
	m := New("test")
	m.width, m.height = 140, 40
	m.playing["video000001"] = "A song"
	m.audio = audioPlayback{start: &launch{}, ids: []string{"video000001"}, remote: &player.Remote{}}
	m.audio.state = player.AudioState{Title: "A song", Position: 65 * time.Second, Duration: time.Hour, Volume: 80, Paused: true, Track: 1, Tracks: 2}

	if got := m.renderFooter(); !strings.Contains(got, "  ▁▁▁ Paused   1:05 ────────────────────") || !strings.Contains(got, "1:00:00  1/2 A song  vol 80%") {
		t.Errorf("footer = %q", got)
	}
	m.confirmQuit = true
	if got := m.question(); !strings.Contains(got, "stop the audio") {
		t.Errorf("question = %q", got)
	}
}

func TestThePlayerHasTheKeyboardUntilEsc(t *testing.T) {
	m := commentsModel(t)
	m.playing["video000001"] = "A song"
	m.audio = audioPlayback{start: &launch{}, ids: []string{"video000001"}} // it starts
	cursor := m.comments.cursor

	m.Update(runeKey('p'))
	if !m.audio.focused || !strings.Contains(m.renderFooter(), "mpv keys") || !strings.Contains(m.keyHints(), "Esc back") {
		t.Fatalf("focused = %v, footer = %q", m.audio.focused, m.renderFooter())
	}

	for _, key := range []rune{'j', 'q', 'm', '/'} {
		m.Update(runeKey(key))
	}
	if m.comments.cursor != cursor || m.confirmQuit || m.comments.finding || !m.showComments {
		t.Error("a key of the player acted on ytwatch")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.audio.focused || !m.showComments || !m.audioPlays() {
		t.Error("Esc only gives the keyboard back")
	}
	m.Update(runeKey('j'))
	if m.comments.cursor == cursor {
		t.Error("j should move again")
	}
}

func TestTheAudioKeySaysWhenThereIsNoAudio(t *testing.T) {
	m := commentsModel(t)
	m.commentsKey(runeKey('p'))
	if m.audio.focused || !strings.Contains(m.status, "No audio is playing") {
		t.Errorf("status = %q", m.status)
	}
}

func TestKeysHaveTheirNameInMpv(t *testing.T) {
	for want, msg := range map[string]tea.KeyMsg{
		"SPACE":      {Type: tea.KeySpace, Runes: []rune{' '}},
		"SHARP":      runeKey('#'),
		"[":          runeKey('['),
		"+":          runeKey('+'),
		"Q":          runeKey('Q'),
		"BS":         {Type: tea.KeyBackspace},
		"Shift+LEFT": {Type: tea.KeyShiftLeft},
		"Ctrl+RIGHT": {Type: tea.KeyCtrlRight},
		"Ctrl+l":     {Type: tea.KeyCtrlL},
		"Alt+PGUP":   {Type: tea.KeyPgUp, Alt: true},
		"":           {Type: tea.KeyRunes, Runes: []rune("two")},
	} {
		if got := mpvKey(msg); got != want {
			t.Errorf("%q is %q, want %q", msg.String(), got, want)
		}
	}
}

func TestTheAudioLineFitsAndKeepsTheTime(t *testing.T) {
	m := New("test")
	m.audio = audioPlayback{start: &launch{}, remote: &player.Remote{}}
	m.audio.state = player.AudioState{
		Title: strings.Repeat("long title ", 30), Position: 90 * time.Second, Duration: 3 * time.Minute, Speed: 1.25, Muted: true, Volume: 50,
	}

	for _, width := range []int{12, 40, 79, 80, 200} {
		line := m.renderAudio(width)
		if got := lipgloss.Width(line); got != width {
			t.Errorf("width %d gives %d columns", width, got)
		}
		if width >= 40 && (!strings.Contains(line, "Playing  1:30") || !strings.Contains(line, "muted · 1.2")) {
			t.Errorf("width %d: %q", width, line)
		}
	}
	if line := m.renderAudio(200); !strings.Contains(line, strings.Repeat("━", 10)+strings.Repeat("─", 10)) {
		t.Errorf("half was heard: %q", line)
	}
}

func TestMoreLikesAreWarmer(t *testing.T) {
	for _, name := range []string{"terminal", "gruvbox"} {
		chosen, _ := theme.Lookup(name)
		ApplyTheme(chosen)

		seen := map[lipgloss.TerminalColor]bool{}
		for likes := int64(1); likes <= 1_000_000; likes *= 10 {
			seen[likesStyle(likes).GetForeground()] = true
		}
		if len(seen) != 7 {
			t.Errorf("%s: %d colours for 7 steps", name, len(seen))
		}
		if likesStyle(0).GetForeground() != likesStyle(1).GetForeground() || likesStyle(9e9).GetForeground() != likesStyle(1e6).GetForeground() {
			t.Errorf("%s: the ends of the scale", name)
		}
	}
	chosen, _ := theme.Lookup(theme.Default)
	ApplyTheme(chosen)
}

func TestTheEqualizerMovesOnlyWhileAudioIsHeard(t *testing.T) {
	m := New("test")
	m.width, m.height = 140, 40
	m.animations = animFull
	m.playing["video000001"] = "A song"
	m.audio = audioPlayback{start: &launch{}, ids: []string{"video000001"}, remote: &player.Remote{}}
	m.audio.state = player.AudioState{Title: "A song", Duration: time.Minute, Volume: 100}

	m.audio.ticking = true // mpv does not answer here
	if m.animatePlaying() == nil {
		t.Fatal("it should move")
	}
	before := m.renderFooter()
	m.Update(animationMsg{})
	if m.renderFooter() == before {
		t.Error("the bars should change")
	}

	m.audio.state.Paused = true
	m.animating = false
	if m.animatePlaying() != nil || !strings.Contains(m.renderFooter(), "▁▁▁ Paused") {
		t.Errorf("a pause lies still: %q", m.renderFooter())
	}

	m.playing["video000002"] = "A video in a window"
	if m.animatePlaying() == nil {
		t.Error("the other video still plays")
	}
}

func TestTheFooterEndsBelowTheTextOfThePanes(t *testing.T) {
	m := New("test")
	m.height = 40
	for _, width := range []int{40, 80, 140, 200} {
		m.width = width
		m.status = "A message"
		line := ansi.Strip(m.renderFooter())
		if !strings.HasPrefix(line, "  A") || lipgloss.Width(line) != width-footerMargin {
			t.Errorf("width %d: %q", width, line)
		}
	}
}
