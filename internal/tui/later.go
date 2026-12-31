package tui

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/resume"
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
	m.laterSaved = slices.Clone(m.later)
}

// saveLater writes the changes of the list to the file, and takes over what
// another window changed there.
func (m *Model) saveLater() error {
	merged, err := later.Sync(m.laterPath, m.laterSaved, m.later)
	if err != nil {
		return err
	}
	m.later, m.laterSaved = merged, slices.Clone(merged)

	return nil
}

// dropWatchedLater takes the saved videos that were played to their end out of
// the list, when [later] remove_watched is on. The end is known from the place
// that mpv wrote (the same one that makes a video start over), so it needs
// the resume files. A video that was only skipped through stays.
//
// mpv does not save the place in a Short, so a Short is known to be watched
// from ended: mpv said it played to its end (see wantsEnd).
func (m *Model) dropWatchedLater(videos []media.Video, ended bool) {
	if !m.cfg.Later.RemoveWatched || m.laterPath == "" {
		return
	}

	removed := 0
	for _, v := range videos {
		if !m.isLater(v.ID) {
			continue
		}
		if v.Duration <= 0 {
			// The details may have come after the video was started.
			v.Duration = m.laterDuration(v.ID)
		}
		if v.IsShort() {
			if !ended || len(videos) != 1 {
				continue
			}
		} else if position, known := m.progress[v.ID]; !known || resume.Fraction(position, videoLength(v)) < resume.Finished {
			continue
		}
		m.later = later.Remove(m.later, v.ID)
		removed++
	}

	if removed == 0 {
		return
	}
	if err := m.saveLater(); err != nil {
		m.status = "Could not save the list" + noteMark + clean(err.Error())
		return
	}
	m.status = plural(removed, "video") + " left " + laterTitle + noteMark + "you watched it"
}

// laterDuration is the length of the saved video with id, or 0.
func (m *Model) laterDuration(id string) float64 {
	for _, entry := range m.later {
		if entry.ID == id {
			return entry.Duration
		}
	}

	return 0
}

// fillLater keeps the length of a video that was saved without one, as happens
// when its details could not be read then. Without a length it could never
// count as watched. It leaves the list at once when it was watched already.
func (m *Model) fillLater(v media.Video) {
	if m.laterPath == "" || v.Duration <= 0 {
		return
	}

	for i, entry := range m.later {
		if entry.ID != v.ID || entry.Duration > 0 {
			continue
		}

		m.later[i].Duration = v.Duration
		if err := m.saveLater(); err != nil {
			m.status = "Could not save the list" + noteMark + clean(err.Error())
			return
		}
		m.dropWatchedLater([]media.Video{v}, false)

		return
	}
}

// wantsEnd tells whether mpv is asked to report the end of the video: a single
// Short that is saved in Watch later, when watched videos leave the list.
func (m *Model) wantsEnd(videos []media.Video) bool {
	return len(videos) == 1 && videos[0].IsShort() && m.cfg.Later.RemoveWatched &&
		m.laterPath != "" && m.isLater(videos[0].ID)
}

// isLater reports whether the video with id is saved.
func (m *Model) isLater(id string) bool { return later.Has(m.later, id) }

// toggleLater saves the selected videos, or removes them when all of them are
// saved already.
func (m *Model) toggleLater() {
	if m.laterPath == "" {
		m.status = "Watch later is off" + noteMark + "ytwatch has no folder to save it in"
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
			}, m.cfg.Later.MaxVideos)
			full = full || !ok
		}
	}

	if err := m.saveLater(); err != nil {
		m.status = "Could not save the list" + noteMark + clean(err.Error())
		return
	}

	left := fmt.Sprintf("%d of %d", len(m.later), m.cfg.Later.MaxVideos)
	switch {
	case allSaved:
		m.status = "Removed from " + laterTitle + noteMark + left
	case full:
		m.status = laterTitle + " is full" + noteMark + fmt.Sprintf("%d videos at most, w on a saved video removes it", m.cfg.Later.MaxVideos)
	default:
		m.status = "Saved for later" + noteMark + left + ", gl opens the list"
	}
}

// askClearLater asks before it empties Watch later. The key only works in the
// list itself, so that the videos that go are on screen.
func (m *Model) askClearLater() {
	if !m.laterList || len(m.later) == 0 {
		return
	}

	m.ask("Remove all "+plural(len(m.later), "video")+" from "+laterTitle+"?", m.clearLater)
}

// clearLater removes every saved video and leaves the list, which has nothing
// left to show.
func (m *Model) clearLater() tea.Cmd {
	before := m.later
	m.later = nil
	if err := m.saveLater(); err != nil {
		m.later = before
		m.status = "Could not save the list" + noteMark + clean(err.Error())
		return nil
	}

	// gl can be pressed again inside the list, so it may be further down too.
	m.parents = slices.DeleteFunc(m.parents, func(r resultsState) bool { return r.laterList })
	cmd := m.closePlaylist()
	m.status = laterTitle + " is empty now"

	return cmd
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
		m.status = "Watch later is off" + noteMark + "ytwatch has no folder to save it in"
		return nil
	}

	videos := m.laterVideos()
	if len(videos) == 0 {
		m.status = "Nothing saved yet" + noteMark + "w on a video saves it for later"
		return nil
	}

	cmd := m.showList(laterTitle, videos)
	m.laterList = true

	return cmd
}
