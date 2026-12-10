package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/resume"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// Watch later is a short list of videos that were picked to watch some other
// time. w saves the selected video, or removes it when it is saved already, and
// gl opens the list, the newest first. A video leaves the list when it was
// watched to its end ([later] remove_watched); the limit keeps it from growing
// into a list that nobody watches.

// laterTitle is the name of the list.
const laterTitle = "Watch later"

// laterMark is drawn before the title of a saved video.
const laterMark = "★ "

// SetLater turns Watch later on, with the list in the file at path. Without it
// the keys say that the list is not available. Call it after SetConfig.
func (m *Model) SetLater(path string) {
	m.laterPath = path
	m.later = later.Load(path)
}

// dropWatchedLater takes the saved videos that were played to their end out of
// the list, when [later] remove_watched is on. The end is known from the place
// that mpv wrote (the same one that makes a video start over), so it needs
// the resume files. A video that was only skipped through stays.
func (m *Model) dropWatchedLater(videos []media.Video) {
	if !m.cfg.Later.RemoveWatched || m.laterPath == "" {
		return
	}

	removed := 0
	for _, v := range videos {
		position, known := m.progress[v.ID]
		if !known || !m.isLater(v.ID) || resume.Fraction(position, videoLength(v)) < resume.Finished {
			continue
		}
		m.later = later.Remove(m.later, v.ID)
		removed++
	}

	if removed == 0 {
		return
	}
	if err := later.Save(m.laterPath, m.later); err != nil {
		m.status = "Could not save the list" + noteMark + clean(err.Error())
		return
	}
	m.status = plural(removed, "video") + " left " + laterTitle + noteMark + "you watched it"
}

// isLater reports whether the video with id is saved.
func (m *Model) isLater(id string) bool { return later.Has(m.later, id) }

// toggleLater saves the selected videos, or removes them when all of them are
// saved already.
func (m *Model) toggleLater() {
	if m.laterPath == "" {
		m.status = "Watch later is not available" + noteMark + "ytwatch has no folder for it"
		return
	}

	var videos []media.Video
	if m.selecting() {
		all, _ := m.selectedVideos(false)
		for _, v := range all {
			if !v.IsChannel() && !v.IsPlaylist() && v.HasVideoID() {
				videos = append(videos, v) // a channel in the marks cannot be saved
			}
		}
		m.endVisual()
	} else if v, ok := m.selectedVideo(); ok && !v.IsChannel() && !v.IsPlaylist() && v.HasVideoID() {
		videos = []media.Video{v}
	}

	if len(videos) == 0 {
		m.status = "Only videos can be saved for later"
		return
	}

	allSaved := true
	for _, v := range videos {
		allSaved = allSaved && m.isLater(v.ID)
	}

	full := false
	for _, v := range videos {
		switch {
		case allSaved:
			m.later = later.Remove(m.later, v.ID)
		case v.HasVideoID():
			var ok bool
			m.later, ok = later.Add(m.later, later.Entry{
				ID: v.ID, Title: v.Title, Channel: v.Channel, Duration: v.Duration,
				Short: v.IsShort(), Added: m.now().Unix(),
			})
			full = full || !ok
		}
	}

	if err := later.Save(m.laterPath, m.later); err != nil {
		m.status = "Could not save the list" + noteMark + clean(err.Error())
		return
	}

	left := fmt.Sprintf("%d of %d", len(m.later), later.Limit)
	switch {
	case allSaved:
		m.status = "Removed from " + laterTitle + noteMark + left
	case full:
		m.status = laterTitle + " is full" + noteMark + fmt.Sprintf("%d videos at most, w on a saved video removes it", later.Limit)
	default:
		m.status = "Saved for later" + noteMark + left + ", gl opens the list"
	}
}

// laterVideos are the saved videos as results, the newest first.
func (m *Model) laterVideos() []media.Video {
	videos := make([]media.Video, len(m.later))
	for i, e := range m.later {
		address := "https://www.youtube.com/watch?v=" + e.ID
		videos[i] = media.Video{
			ID: e.ID, Title: e.Title, Channel: e.Channel, Duration: e.Duration, Short: e.Short,
			URL: address, WebpageURL: address,
		}
	}

	return videos
}

// openLater lists the saved videos. Esc returns to what was on screen.
func (m *Model) openLater() tea.Cmd {
	if m.laterPath == "" {
		m.status = "Watch later is not available" + noteMark + "ytwatch has no folder for it"
		return nil
	}

	videos := m.laterVideos()
	if len(videos) == 0 {
		m.status = "Nothing saved yet" + noteMark + "w on a video saves it for later"
		return nil
	}

	m.clearNarrow()
	m.pushResults()
	m.channel = nil
	m.listTitle = laterTitle

	return m.startStream("Opening...", func(_ context.Context, emit func(youtube.Event)) {
		for i, v := range videos {
			emit(youtube.Event{Kind: youtube.EventResult, Video: v, Count: i + 1, Rank: i * 10})
		}
		emit(youtube.Event{Kind: youtube.EventSearchDone, Count: len(videos)})
		emit(youtube.Event{Kind: youtube.EventDetailsEnd, Count: len(videos)})
	})
}
