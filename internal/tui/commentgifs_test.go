package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/geovannewashington/ytwatch/internal/preview"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// gifModel shows two comments with a GIF, in kitty mode, that downloadGIF
// answers with a file of two frames, or with err.
func gifModel(t *testing.T, err error) *Model {
	t.Helper()

	data, decodeErr := base64.StdEncoding.DecodeString(
		"UklGRoQAAABXRUJQVlA4WAoAAAACAAAADwAACwAAQU5JTQYAAAD/////AABBTk1GKAAAAAAAAAAAAA8AAAsAAGQAAAJWUDhMDwAAAC8PwAIABxD9j/4HIqL/" +
			"AQBBTk1GKAAAAAAAAAAAAA8AAAsAAGQAAABWUDhMDwAAAC8PwAIAB9D/iP4HIqL/AQA=")
	if decodeErr != nil {
		t.Fatal(decodeErr)
	}
	path := filepath.Join(t.TempDir(), "a.webp")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	old := downloadGIF
	t.Cleanup(func() { downloadGIF = old })
	downloadGIF = func(context.Context, string) (string, error) { return path, err }

	m := commentsModel(t)
	m.animations = animFull
	m.kitty, m.output = preview.NewKitty(io.Discard, false), preview.Output{Mode: preview.ModeKitty}
	for i := range m.comments.threads {
		m.comments.threads[i].GIF = youtube.GIF{URL: "https://i.ytimg.com/a.webp", Width: 16, Height: 12}
	}
	m.View() // the size of the pane is known after the first draw

	return m
}

// runGIFs runs what syncGIFs asks for until nothing is read any more. The tick
// of the next frame is only returned.
func runGIFs(m *Model) (ticks int) {
	var run func(cmd tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, next := range msg {
				run(next)
			}
		case gifStillMsg:
			m.gifStillRead(msg)
		case gifFramesMsg:
			m.gifFramesRead(msg)
		case gifTickMsg:
			ticks++
		}
	}
	for range 5 {
		run(m.syncGIFs())
	}

	return ticks
}

func TestOnlyTheGIFUnderTheCursorMoves(t *testing.T) {
	m := gifModel(t, nil)
	if out := m.View(); !strings.Contains(out, "GIF loading...") {
		t.Fatalf("a GIF that is not there yet says so:\n%s", out)
	}
	height := len(m.comments.commentBlock(commentRow{0, -1}, m.comments.width))

	if ticks := runGIFs(m); ticks != 1 || len(m.gifs.stills) != 2 || len(m.gifs.frames) != 2 {
		t.Fatalf("ticks = %d, stills = %d, frames = %d", ticks, len(m.gifs.stills), len(m.gifs.frames))
	}
	if got := len(m.comments.commentBlock(commentRow{0, -1}, m.comments.width)); got != height {
		t.Errorf("the comment had %d lines and has %d: the text jumps", height, got)
	}

	before := m.View()
	m.gifTick()
	if m.View() == before {
		t.Error("the next frame should show")
	}

	m.commentsKey(runeKey('j'))
	if len(m.gifs.frames) != 0 {
		t.Error("the GIF that was left goes on")
	}

	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.gifs.stills) != 0 {
		t.Error("closing the comments forgets the pictures")
	}
}

func TestGIFsStandStillWithoutAnimations(t *testing.T) {
	m := gifModel(t, nil)
	m.animations = animOff
	if ticks := runGIFs(m); ticks != 0 || len(m.gifs.frames) != 0 || len(m.gifs.stills) != 2 {
		t.Errorf("ticks = %d, frames = %d, stills = %d", ticks, len(m.gifs.frames), len(m.gifs.stills))
	}
}

func TestAGIFThatCannotBeReadSaysSo(t *testing.T) {
	m := gifModel(t, errors.New("gone"))
	runGIFs(m)
	if out := m.View(); !strings.Contains(out, "could not be read") {
		t.Errorf("no word about it:\n%s", out)
	}
}

func TestWithoutPicturesAGIFIsALabel(t *testing.T) {
	m := gifModel(t, nil)
	m.output = preview.Output{Mode: preview.ModeOff}
	if out := m.View(); !strings.Contains(out, "[GIF]") {
		t.Errorf("no label:\n%s", out)
	}
	if runGIFs(m); len(m.gifs.stills) != 0 {
		t.Error("nothing may be downloaded")
	}
}

// fakeUeberzugpp writes every command it receives to a file. Tests have no
// colours, and without them GIFs are only a label, so it turns them on.
func fakeUeberzugpp(t *testing.T) (log string) {
	t.Helper()

	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })

	dir := t.TempDir()
	log = filepath.Join(dir, "commands.log")
	script := "#!/bin/sh\nexec cat >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ueberzugpp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	return log
}

func TestUeberzugppShowsTheGIFExactlyOverItsPlace(t *testing.T) {
	log := fakeUeberzugpp(t)
	m := gifModel(t, nil)
	t.Cleanup(m.Close)
	m.output = preview.Output{Mode: preview.ModeUeberzug, Ueberzug: "wayland"}

	if ticks := runGIFs(m); ticks != 0 || len(m.gifs.frames) != 0 {
		t.Error("ueberzugpp plays the GIF, so ytwatch reads no frames")
	}

	m.fx.splitAt = time.Time{} // the preview pane is open
	path, x, y, key, ok := m.gifPlace()
	if !ok || path == "" {
		t.Fatal("the GIF has no place")
	}
	lines := strings.Split(ansi.Strip(m.View()), "\n")
	for row := range key.rows {
		cells := []rune(lines[y+row])[x : x+key.cols]
		if strings.Trim(string(cells), "▀") != "" {
			t.Errorf("row %d of the window covers %q", row, string(cells))
		}
	}
	if strings.Contains(string([]rune(lines[y-1])[x:]), "▀▀") {
		t.Error("the window starts too low")
	}

	// When the window is there, nothing may stick out around it.
	if m.placeGIF() == nil || m.gifs.covered {
		t.Fatal("the window takes a moment")
	}
	if m.coverGIF(key) == nil || m.gifs.covered {
		t.Error("it is not there yet, so the half-blocks stay and it looks again")
	}
	time.Sleep(gifCoverDelay)
	m.Update(gifCoveredMsg{key})
	lines = strings.Split(ansi.Strip(m.View()), "\n")
	if cells := string([]rune(lines[y])[x : x+key.cols]); strings.TrimSpace(cells) != "" {
		t.Errorf("below the window is %q", cells)
	}

	// It goes when the terminal is left, and when the comments close.
	m.blurred = true
	if _, _, _, _, ok := m.gifPlace(); ok {
		t.Error("a hidden terminal shows no GIF")
	}
	m.blurred = false

	m.placeGIF()
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	m.placeGIF()

	var sent string
	for range 40 {
		data, _ := os.ReadFile(log)
		if sent = string(data); strings.Contains(sent, `"action":"remove","identifier":"ytwatch-gif"`) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(sent, `"identifier":"ytwatch-gif"`) || !strings.Contains(sent, `"action":"remove","identifier":"ytwatch-gif"`) {
		t.Errorf("commands:\n%s", sent)
	}
}

func TestAGIFThatIsCutHasNoWindow(t *testing.T) {
	fakeUeberzugpp(t)
	m := gifModel(t, nil)
	t.Cleanup(m.Close)
	m.output = preview.Output{Mode: preview.ModeUeberzug, Ueberzug: "x11"}
	m.comments.threads[0].Text = strings.Repeat("a long comment ", 400)
	m.fx.splitAt = time.Time{}
	runGIFs(m)

	if len(m.gifs.stills) == 0 {
		t.Fatal("the GIF was not read")
	}
	if _, _, _, _, ok := m.gifPlace(); ok {
		t.Error("the GIF is below the pane")
	}
}
