package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/download"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// formatNotes tell what each file type is good for, in the format menu.
var formatNotes = map[string]string{
	"mp4": "plays almost everywhere", "mkv": "any codec, no conversion", "webm": "open format, VP9 or AV1",
	"m4a": "AAC, plays almost everywhere", "mp3": "converted, needs ffmpeg", "opus": "converted, needs ffmpeg",
	"flac": "lossless, big, needs ffmpeg", "wav": "no compression, big, needs ffmpeg",
}

// formats are the file types the menu offers: audio ones in audio-only mode.
func (m *Model) formats() []string {
	if m.audioOnly {
		return config.AudioFormats
	}

	return config.VideoFormats
}

// format is the file type of the next download. The menu changes it until
// ytwatch is closed; the config gives the first one.
func (m *Model) format() string {
	if m.audioOnly {
		return m.audioFormat
	}

	return m.videoFormat
}

// downloadOrAsk downloads videos. The format menu only opens the first time
// for video and for audio; [f] in the downloads panel opens it again.
func (m *Model) downloadOrAsk(videos []media.Video) tea.Cmd {
	if len(videos) == 0 {
		return nil
	}

	if m.formatSet[m.audioOnly] {
		return m.startDownloads(videos)
	}

	m.openFormatMenu(videos)

	return nil
}

// openFormatMenu opens the format menu. Enter downloads videos, if any.
func (m *Model) openFormatMenu(videos []media.Video) {
	m.pendingVideos = videos
	m.menuAudio = m.audioOnly
	m.showFormats = true
	m.formatDraft = max(slices.Index(m.formats(), m.format()), 0)
	m.overlay.Remove()
}

// handleFormatKey moves in the format menu. Enter starts the download.
func (m *Model) handleFormatKey(msg tea.KeyMsg) tea.Cmd {
	n := len(m.formats())

	switch msg.String() {
	case "j", "down", "tab", "ctrl+n":
		m.formatDraft = (m.formatDraft + 1) % n
	case "k", "up", "shift+tab", "ctrl+p":
		m.formatDraft = (m.formatDraft + n - 1) % n

	case "a":
		m.audioOnly = !m.audioOnly
		m.formatDraft = max(slices.Index(m.formats(), m.format()), 0)

	case "enter":
		m.showFormats = false
		m.showSelectedThumbnail()
		chosen := m.formats()[m.formatDraft]
		if m.audioOnly {
			m.audioFormat = chosen
		} else {
			m.videoFormat = chosen
		}
		m.formatSet[m.audioOnly] = true
		m.status = "Download format " + chosen

		return tea.Batch(m.startDownloads(m.pendingVideos), m.prefetchStreams())

	case "esc", "q", "d":
		m.showFormats = false
		m.audioOnly = m.menuAudio // [a] in the menu does not stay after Esc
		m.showSelectedThumbnail()
	}

	return nil
}

// renderFormats draws the format menu.
func (m *Model) renderFormats() string {
	kind, many := "VIDEO", len(m.pendingVideos) > 1
	switch {
	case m.audioOnly && many:
		kind = "AUDIO FILES"
	case m.audioOnly:
		kind = "AUDIO"
	case many:
		kind = "VIDEOS"
	}

	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("DOWNLOAD "+kind+" AS") + "\n\n")

	for i, f := range m.formats() {
		label := fmt.Sprintf("%-5s %s", f, formatNotes[f])
		if i == m.formatDraft {
			b.WriteString(selectedTitleStyle.Render("● "+label) + "\n")
		} else {
			b.WriteString(helpStyle.Render("○ "+label) + "\n")
		}
	}

	note := "[a] toggles video or audio"
	if many {
		note = fmt.Sprintf("%d selected · ", len(m.pendingVideos)) + note
	}
	b.WriteString("\n" + metaStyle.Render(note) + "\n\n")
	b.WriteString(helpStyle.Render("[j] [k] option · [Enter] choose · [Esc] cancel"))

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, helpBoxStyle.Render(b.String()))
}

// handleDownloadsKey is the keyboard of the downloads panel.
func (m *Model) handleDownloadsKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "p", " ", "enter":
		return m.toggleDownloads()
	case "x":
		for _, e := range slices.Clone(m.unfinished) {
			if _, running := m.downloading[e.ID]; !running {
				_ = download.Discard(m.cfg, e.URL) // its partial files too
				m.forget(e.ID)
			}
		}
	case "f":
		m.showDownloads = false
		m.openFormatMenu(nil)
	case "esc", "q", "D", "shift+d":
		m.showDownloads = false
		m.showSelectedThumbnail()
	}

	return nil
}

// renderDownloads lists every unfinished download with its state.
func (m *Model) renderDownloads() string {
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("DOWNLOADS") + "\n\n")

	width := max(20, min(60, m.width-24))
	if len(m.unfinished) == 0 {
		b.WriteString(metaStyle.Render("Nothing is downloading. Press [d] on a result.") + "\n")
	}

	for _, e := range m.unfinished {
		state := helpStyle.Render("⏸ paused  ")
		if progress, running := m.dlProgress[e.ID]; running {
			if p := progress.Load(); p >= 0 {
				state = searchStyle.Render("▶ ") + progressBar(float64(p)/100, 8) + fmt.Sprintf(" %3d%%", p)
			} else {
				state = helpStyle.Render("… waiting ")
			}
		}

		b.WriteString(state + "  " + truncate(clean(e.Title), width) + "\n")
	}

	b.WriteString("\n" + helpStyle.Render("[p] pause or resume · [x] clear paused · [f] format · [Esc] close"))

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, helpBoxStyle.Render(b.String()))
}

// unfinishedEntry is the queue entry for a job.
func unfinishedEntry(v media.Video, opts download.Options) download.Entry {
	return download.Entry{
		ID: v.ID, Title: v.Title, URL: v.CanonicalURL(),
		AudioOnly: opts.AudioOnly, Quality: opts.Quality, Format: opts.Format,
	}
}
