package tui

import (
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// Launch is what the command line asks ytwatch to do at the start. The zero
// value does nothing beyond the query given to New.
type Launch struct {
	Filters youtube.Filters
	Quality string // empty keeps the one of the config
	Audio   bool   // audio only, on top of the config
	History bool   // start in the list of what was played
	Later   bool   // start in the list of the videos saved for later
	Subs    bool   // start in the list of the followed channels
	Play    bool   // play the first result as soon as the list is complete
	FPS     int    // frames a second; zero keeps the one of the config
}

// SetLaunch applies the command line. Call it after SetConfig, which sets the
// quality and the audio mode from the config file.
func (m *Model) SetLaunch(l Launch) {
	m.filters = l.Filters
	if l.Quality != "" {
		m.quality = quality.Normalize(l.Quality)
	}
	m.audioOnly = m.audioOnly || l.Audio
	m.launchHistory, m.launchLater, m.launchSubs, m.playFirst = l.History, l.Later, l.Subs, l.Play
}
