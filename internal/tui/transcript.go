package tui

import (
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/clipboard"
	"github.com/geovannewashington/ytwatch/internal/download"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/transcript"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// The transcript of a video is its captions as text to read: T saves it in a
// file, Y copies it, for example to paste it into an LLM. ytwatch sends it
// nowhere by itself.

// transcriptMsg is the answer of a read of captions.
type transcriptMsg struct {
	video      media.Video
	paragraphs []string
	language   string
	copy       bool
	err        error
}

// readTranscript starts reading the captions of the selected video. With copy
// the text goes to the clipboard, else to a file.
func (m *Model) readTranscript(copy bool) tea.Cmd {
	v, ok := m.selectedVideo()
	switch {
	case !ok:
		return nil
	case v.IsChannel() || v.IsPlaylist() || !v.HasVideoID():
		m.status = "Only a video has a transcript"
		return nil
	case v.CaptionsKnown && !v.Captions:
		m.status = "No transcript" + noteMark + "this video has no captions"
		return nil
	case m.transcribing:
		m.status = "Still reading a transcript"
		return nil
	case copy:
		if _, err := clipboard.Tool(); err != nil {
			m.status = clean(err.Error())
			return nil
		}
	}

	m.transcribing = true
	m.status = "Reading the transcript" + noteMark + "this can take a few seconds"
	ctx, loc, languages := m.ctx, m.locale(), m.cfg.MPV.Subtitles

	return func() tea.Msg {
		paragraphs, language, err := youtube.FetchTranscript(ctx, v.ID, loc, languages)
		return transcriptMsg{video: v, paragraphs: paragraphs, language: language, copy: copy, err: err}
	}
}

func (m *Model) onTranscript(msg transcriptMsg) {
	m.transcribing = false

	if msg.err != nil {
		m.status = "No transcript" + noteMark + clean(msg.err.Error())
		return
	}

	v := msg.video
	text := transcript.Render(transcript.Header{
		Title: v.Title, Channel: v.Channel, Duration: v.DurationText(), URL: v.CanonicalURL(), Language: msg.language,
	}, msg.paragraphs)
	words := plural(transcript.Words(msg.paragraphs), "word")

	if msg.copy {
		if err := clipboard.Copy(text); err != nil {
			m.status = clean(err.Error())
			return
		}
		m.status = "Copied the transcript" + noteMark + words + ", paste it where you want"
		return
	}

	dir, err := download.ExpandDir(m.cfg.Download.Dir)
	if err == nil {
		dir = filepath.Join(dir, "transcripts")
		if err = os.MkdirAll(dir, 0o755); err == nil {
			path := filepath.Join(dir, transcript.FileName(v.Title))
			if err = os.WriteFile(path, []byte(text), 0o644); err == nil {
				m.status = "Saved the transcript" + noteMark + words + " in " + clean(path)
				return
			}
		}
	}

	m.status = "Could not save the transcript" + noteMark + clean(err.Error())
}
