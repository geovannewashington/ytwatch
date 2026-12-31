// Package mpvui gives mpv the controls of the YouTube player: a progress bar
// with the "most replayed" graph and the small pictures of the video under the
// mouse, and the usual buttons. The drawing is done by a script that runs in
// mpv (ytwatch-ui.lua). This package gives it what it needs for one video and
// the mpv arguments that load it.
package mpvui

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/geovannewashington/ytwatch/internal/storyboard"
)

// script is the Lua script that draws the controls.
//
//go:embed ytwatch-ui.lua
var script []byte

const (
	scriptName = "ytwatch-ui.lua"
	dataName   = "ytwatch-ui.json"

	maxTitle = 200
)

// videoID is what the ID of a YouTube video looks like.
var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

// Input is what is known of the video that plays. Everything is optional: with
// nothing the controls still work, without the graph and the pictures.
type Input struct {
	// VideoID is the YouTube ID, which the translation of the captions needs.
	VideoID  string
	Title    string
	Duration time.Duration
	// Heatmap is the "most replayed" graph, scores from 0 to 1.
	Heatmap []float64
	// StoryboardSpec is the description of the pictures from the watch page.
	StoryboardSpec string
	// StoryboardSheets are used when there is no StoryboardSpec.
	StoryboardSheets []storyboard.Sheets
	// LiveStart is when a live stream began, or zero. The pictures of a live
	// stream are found by the time from its start, so without it there are none.
	// It is the start time of the watch page, and the pictures count from a little
	// before it (see storyboard.LiveOriginShift).
	LiveStart time.Time
}

type boardData struct {
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Cols     int    `json:"cols"`
	Rows     int    `json:"rows"`
	Interval int    `json:"interval"`
	Count    int    `json:"count"`
	Dir      string `json:"dir"`
	// Live and Start are for a live stream, whose pictures have no count and are
	// found by the seconds since Start (Unix time), where they begin to count.
	Live  bool    `json:"live,omitempty"`
	Start float64 `json:"start,omitempty"`
}

type fileData struct {
	ID           string      `json:"id,omitempty"`
	Exe          string      `json:"exe,omitempty"`
	Translations [][2]string `json:"translations,omitempty"`
	Title        string      `json:"title,omitempty"`
	Duration     float64     `json:"duration,omitempty"`
	Heatmap      []float64   `json:"heatmap,omitempty"`
	Storyboard   *boardData  `json:"storyboard,omitempty"`
}

// Prepare writes the script and the data of the video into dir, which is a
// folder only the user can open, and returns the arguments that make mpv use
// them. The pictures of the video are downloaded in the background into dir, and
// the returned channel is closed when that is over, which is soon after ctx
// ends. mpv draws a picture once its file is there.
func Prepare(ctx context.Context, dir string, in Input) (args []string, done <-chan struct{}, err error) {
	// The paths go into an mpv option, which is split at commas and equal signs.
	if !safeOption(dir) {
		return nil, nil, errors.New("the folder of the controls has a character that mpv options cannot hold")
	}

	data := fileData{Title: cleanTitle(in.Title), Duration: in.Duration.Seconds(), Heatmap: in.Heatmap}

	// The menu can translate the automatic captions when there is a video to ask
	// for and a ytwatch to ask with: the script runs "ytwatch --captions". The
	// path goes in the data file, which has no limit on its characters. A ytwatch
	// that was replaced while it runs has " (deleted)" after its path.
	if exe, err := os.Executable(); err == nil && videoID.MatchString(in.VideoID) && in.LiveStart.IsZero() {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if filepath.IsAbs(exe) {
			data.ID, data.Exe, data.Translations = in.VideoID, exe, translations
		}
	}

	var spec storyboard.Spec
	var level int
	var origin time.Time // where the pictures of a live stream start to count
	parsed, err := storyboard.Parse(in.StoryboardSpec)
	if err != nil {
		parsed, err = storyboard.FromSheets(in.StoryboardSheets)
	}
	if err == nil {
		if index, chosen, ok := parsed.Choose(in.Duration); ok && (!chosen.Live || !in.LiveStart.IsZero()) {
			spec, level = parsed, index
			width, height := storyboard.FrameSize(chosen)
			data.Storyboard = &boardData{
				Width: width, Height: height, Cols: chosen.Cols, Rows: chosen.Rows,
				Interval: chosen.Interval, Count: chosen.Count, Dir: dir,
			}
			if chosen.Live {
				origin = in.LiveStart.Add(-storyboard.LiveOriginShift)
				data.Storyboard.Live, data.Storyboard.Start = true, float64(origin.Unix())
			}
		}
	}

	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, nil, err
	}

	scriptPath, dataPath := filepath.Join(dir, scriptName), filepath.Join(dir, dataName)
	if err := os.WriteFile(scriptPath, script, 0o600); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(dataPath, encoded, 0o600); err != nil {
		return nil, nil, err
	}

	finished := make(chan struct{})
	if data.Storyboard != nil {
		go func() {
			defer close(finished)
			if data.Storyboard.Live {
				storyboard.FollowLive(ctx, spec, level, dir, origin)
			} else {
				storyboard.Download(ctx, spec, level, dir)
			}
		}()
	} else {
		close(finished)
	}

	return []string{
		// The controls of mpv are replaced, and so is the bar it draws when the
		// volume or the position changes.
		"--osc=no",
		"--osd-bar=no",
		"--script=" + scriptPath,
		"--script-opts-append=ytwatch-ui-data=" + dataPath,
	}, finished, nil
}

// safeOption reports whether a path can be put in an mpv option as it is. A
// colon splits a list of scripts, and a comma or an equal sign splits options.
func safeOption(path string) bool {
	return path != "" && !strings.ContainsAny(path, ",=%:\"'\n\r\t ") && utf8.ValidString(path)
}

// cleanTitle makes the title short and free of control characters. The script
// checks what it draws too, but there is no reason to hand it more than it
// needs.
func cleanTitle(title string) string {
	var b strings.Builder
	count := 0

	for _, r := range title {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			r = ' '
		}
		if count == maxTitle {
			break
		}
		b.WriteRune(r)
		count++
	}

	return strings.TrimSpace(b.String())
}
