// Package screen finds how big the screens of the user are, so that a video is
// not fetched in more pixels than any screen can show. It only reads the sizes
// from the window system on this machine, and does nothing when it cannot.
package screen

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sync"
	"time"
)

// size is the pixels of a screen as it stands, so a screen turned on its side
// is higher than it is wide.
type size struct{ w, h int }

// run reads the output of a command. It is a variable so tests can replace it.
var run = func(ctx context.Context, name string, args ...string) []byte {
	out, _ := exec.CommandContext(ctx, name, args...).Output()

	return out
}

// heights are the heights of the videos YouTube has.
var heights = []int{144, 240, 360, 480, 720, 1080, 1440, 2160, 4320}

// cacheFor is how long Cached remembers the height.
const cacheFor = time.Minute

var (
	cacheMu   sync.Mutex
	cachedAt  time.Time
	cachedVal int
)

// Cached is Height, remembered for a minute. Height asks the window system,
// which takes a moment, and playing a video asks more than once. A screen that
// is plugged in is seen within a minute.
func Cached() int {
	cacheMu.Lock()
	defer cacheMu.Unlock()

	if cachedAt.IsZero() || time.Since(cachedAt) > cacheFor {
		cachedVal, cachedAt = Height(), time.Now()
	}

	return cachedVal
}

// Height is the height of the video that suits the biggest connected screen,
// or 0 when it cannot tell. A video is wider than it is high, so a screen on
// its side shows less than its height: a 1080 by 1920 screen shows 607 lines,
// and the next video height, 720, is the one that fills it.
func Height() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var screens []size
	switch {
	case os.Getenv("SWAYSOCK") != "":
		screens = fromSway(run(ctx, "swaymsg", "-t", "get_outputs", "-r"))
	case os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "":
		screens = fromHyprland(run(ctx, "hyprctl", "monitors", "-j"))
	case os.Getenv("DISPLAY") != "":
		screens = fromXrandr(run(ctx, "xrandr", "--current"))
	case runtime.GOOS == "darwin":
		screens = fromMacOS(run(ctx, "system_profiler", "SPDisplaysDataType"))
	}

	best := 0
	for _, s := range screens {
		best = max(best, min(s.h, s.w*9/16))
	}

	if best == 0 {
		return 0
	}
	for _, h := range heights {
		if h >= best {
			return h
		}
	}

	return best
}

// fromSway reads the outputs of swaymsg. The rectangle is in logical pixels,
// after the turn, so the scale gives the real ones.
func fromSway(data []byte) []size {
	var outputs []struct {
		Active bool `json:"active"`
		Rect   struct{ Width, Height int }
		Scale  float64
	}
	if json.Unmarshal(data, &outputs) != nil {
		return nil
	}

	var screens []size
	for _, o := range outputs {
		scale := max(o.Scale, 1)
		if o.Active {
			screens = append(screens, size{int(math.Round(float64(o.Rect.Width) * scale)), int(math.Round(float64(o.Rect.Height) * scale))})
		}
	}

	return screens
}

// fromHyprland reads the monitors of hyprctl. Their size is before the turn,
// which an odd transform makes a quarter turn.
func fromHyprland(data []byte) []size {
	var monitors []struct {
		Width, Height, Transform int
	}
	if json.Unmarshal(data, &monitors) != nil {
		return nil
	}

	var screens []size
	for _, m := range monitors {
		if m.Transform%2 == 1 {
			m.Width, m.Height = m.Height, m.Width
		}
		screens = append(screens, size{m.Width, m.Height})
	}

	return screens
}

var geometry = regexp.MustCompile(`\b(\d+)x(\d+)\+\d+\+\d+`)

// fromXrandr reads the connected outputs that are on, as xrandr prints them:
// "HDMI-1 connected 2560x1440+1080+0 ...", after the turn.
func fromXrandr(data []byte) []size {
	var screens []size
	for _, line := range regexp.MustCompile(`(?m)^\S+ connected .*$`).FindAll(data, -1) {
		if m := geometry.FindSubmatch(line); m != nil {
			screens = append(screens, size{atoi(m[1]), atoi(m[2])})
		}
	}

	return screens
}

var macResolution = regexp.MustCompile(`(?m)^\s*Resolution: (\d+) x (\d+)`)

// fromMacOS reads the displays that system_profiler lists, as "Resolution: 3456
// x 2234 Retina". These are the real pixels.
func fromMacOS(data []byte) []size {
	var screens []size
	for _, m := range macResolution.FindAllSubmatch(data, -1) {
		screens = append(screens, size{atoi(m[1]), atoi(m[2])})
	}

	return screens
}

func atoi(digits []byte) int {
	n := 0
	for _, d := range digits {
		n = n*10 + int(d-'0')
	}

	return n
}
