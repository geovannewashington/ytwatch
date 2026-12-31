package preview

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// On Wayland an image of ueberzugpp is a floating window, and ueberzugpp does
// not always keep it in its place: it can open on the workspace that is looked
// at, which need not be the one of the terminal, or beside the cells it belongs
// to. So the windows are put right here, with the commands of the compositor.
//
// On X11 an image is inside the window of the terminal, where none of this can
// happen.

const desktopTimeout = time.Second

// desktop is a compositor that can say where windows are, and move them.
type desktop interface {
	windows() ([]deskWindow, error)
	// apply does what a fix says.
	apply(f fix, terminal deskWindow) error
	// watch calls changed after each event that can put an image in the wrong
	// place, until stop is closed.
	watch(stop <-chan struct{}, changed func())
}

// deskWindow is a window on the desktop.
type deskWindow struct {
	id         string
	pid        int
	area       rect    // what the program draws, without borders
	border     int     // around it, only for niri
	workspace  string  // its name or number for the compositor
	scale      float64 // of its screen
	visible    bool    // its workspace is on a screen
	floating   bool
	focused    bool
	needsFocus bool // ueberzugpp crashes here when no window has the focus
	guessed    bool // its place is worked out, so it can be off by a bar
	lost       bool // its place is not known
}

// takesImages reports whether an image can be added now. It would open on the
// workspace that is looked at, which has to be the one of the terminal.
func takesImages(windows []deskWindow, terminal deskWindow) bool {
	return terminal.visible && (!terminal.needsFocus || slices.ContainsFunc(windows, func(w deskWindow) bool { return w.focused }))
}

type rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"width"`
	H int `json:"height"`
}

// detectDesktop is the compositor of this session, or nil. The order is the one
// in which ueberzugpp looks for them.
func detectDesktop(getenv func(string) string) desktop {
	if socket := getenv("NIRI_SOCKET"); socket != "" {
		return niri{socket: socket, look: readNiriLook(getenv)}
	}
	if socket := getenv("SWAYSOCK"); socket != "" {
		return sway{socket: socket}
	}
	if signature := getenv("HYPRLAND_INSTANCE_SIGNATURE"); signature != "" {
		return hyprland{folder: hyprlandFolder(getenv, signature)}
	}

	return nil
}

// dialDesktop opens a connection that ends when stop is closed, or without stop
// after a short time.
func dialDesktop(socket string, stop <-chan struct{}) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", socket, desktopTimeout)
	if err != nil {
		return nil, err
	}

	if stop == nil {
		_ = conn.SetDeadline(time.Now().Add(desktopTimeout))
		return conn, nil
	}
	go func() {
		<-stop
		conn.Close()
	}()

	return conn, nil
}

// grid is where the cells of a program are in the window of its terminal.
type grid struct {
	pids         []int // the terminal is one of them, or a parent of one
	cols, rows   int   // of the whole window
	cellW, cellH int   // in pixels
	left, top    int   // cells before the ones of the program
}

// terminalGrid measures the terminal. Inside tmux the program has only a pane
// of the window, and the terminal is a parent of the tmux client.
func terminalGrid() (grid, bool) {
	size := terminalSize()
	if size.cols == 0 || size.rows == 0 || size.w == 0 || size.h == 0 {
		return grid{}, false
	}

	g := grid{pids: []int{os.Getpid()}, cols: size.cols, rows: size.rows, cellW: size.w / size.cols, cellH: size.h / size.rows}

	pane := os.Getenv("TMUX_PANE")
	if os.Getenv("TMUX") == "" || pane == "" {
		return g, true
	}

	const format = "#{client_pid} #{client_width} #{client_height} #{pane_left} #{pane_top} #{status} #{status-position}"
	out, err := exec.Command("tmux", "display-message", "-p", "-t", pane, format).Output()
	if err != nil {
		return grid{}, false
	}

	return g.inTmux(string(out))
}

// inTmux adds what tmux says about the pane.
func (g grid) inTmux(answer string) (grid, bool) {
	fields := strings.Fields(answer)
	if len(fields) != 7 {
		return grid{}, false // for example without a client
	}

	var numbers [5]int
	for i := range numbers {
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			return grid{}, false
		}
		numbers[i] = n
	}

	g.pids = []int{numbers[0]}
	g.cols, g.rows, g.left, g.top = numbers[1], numbers[2], numbers[3], numbers[4]
	if fields[6] == "top" && fields[5] != "off" {
		lines, err := strconv.Atoi(fields[5]) // "on", or the number of lines
		if err != nil {
			lines = 1
		}
		g.top += lines
	}

	return g, true
}

// position is where on the desktop the cell x, y of the program starts. The
// terminal centres its cells in the window, as ueberzugpp also takes it to do.
func (g grid) position(terminal deskWindow, x, y int) (int, int) {
	place := func(start, size, cells, cell, at int) int {
		used := float64(cells*cell) / terminal.scale
		margin := max(0, (float64(size)-used)/2)

		return start + int(math.Floor(margin+float64(at*cell)/terminal.scale))
	}

	return place(terminal.area.X, terminal.area.W, g.cols, g.cellW, g.left+x),
		place(terminal.area.Y, terminal.area.H, g.rows, g.cellH, g.top+y)
}

// find is the terminal among the windows. known is the id it had the last time,
// and focused is set when the terminal must have the focus now.
func (g grid) find(windows []deskWindow, parent func(int) int, known string, focused bool) (deskWindow, bool) {
	for _, pid := range g.pids {
		for range 64 { // a loop in the data ends here
			var found []deskWindow
			for _, w := range windows {
				if w.pid == pid {
					found = append(found, w)
				}
			}
			if len(found) > 0 {
				return g.pick(found, known, focused)
			}
			if pid = parent(pid); pid <= 1 {
				break
			}
		}
	}

	return deskWindow{}, false
}

// pick chooses between the windows of one process, as some terminals have all
// their windows in one. ok is false when it cannot be known which one it is.
func (g grid) pick(found []deskWindow, known string, focused bool) (window deskWindow, ok bool) {
	var fitting []deskWindow
	for _, w := range found {
		if g.fills(w) {
			fitting = append(fitting, w)
		}
	}
	if len(fitting) > 0 {
		found = fitting
	}
	if len(found) == 1 {
		return found[0], true
	}

	for _, w := range found {
		if focused && w.focused {
			return w, true
		}
	}
	for _, w := range found {
		if w.id == known {
			return w, true
		}
	}

	return deskWindow{}, false
}

// fills reports whether the cells take all of the window, but for less than a
// few cells at the sides.
func (g grid) fills(w deskWindow) bool {
	const off, padding = 2, 4 // in pixels, and in cells

	fits := func(size, cells, cell int) bool {
		left := float64(size) - float64(cells*cell)/w.scale
		return left >= -off && left < float64(padding*cell)/w.scale
	}

	return w.scale > 0 && fits(w.area.W, g.cols, g.cellW) && fits(w.area.H, g.rows, g.cellH)
}

// parentPID is the process that started pid, or 0.
func parentPID(pid int) int {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}

	// The name is in brackets and may have spaces and brackets in it.
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) < 2 {
		return 0
	}
	parent, _ := strconv.Atoi(fields[1])

	return parent
}

// fix is what has to change for the window of an image.
type fix struct {
	window deskWindow
	follow bool // it is not on the workspace of the terminal
	move   bool // it is not over its cells, which are at x, y
	x, y   int
}

// findFixes compares the images of the ueberzugpp process pid with where they
// belong. Images are known by their size, and by the closest place when two
// have the same.
func findFixes(windows []deskWindow, terminal deskWindow, g grid, pid int, images []placement) []fix {
	var fixes []fix
	for _, w := range windows {
		if w.pid != pid {
			continue
		}
		f := fix{window: w, follow: w.workspace != terminal.workspace}

		// Moving a window on a hidden workspace can bring it to the one in front.
		// It is done when the terminal is seen again.
		best := math.MaxInt
		for _, image := range images {
			if !terminal.visible || terminal.lost || !image.fits(w, terminal.scale, g) {
				continue
			}
			x, y := g.position(terminal, image.x, image.y)
			if away := abs(x-w.area.X) + abs(y-w.area.Y); away < best {
				best, f.x, f.y = away, x, y
			}
		}
		f.move = best != math.MaxInt && (best > 0 || !w.floating || terminal.guessed)

		if f.follow || f.move {
			fixes = append(fixes, f)
		}
	}

	return fixes
}

// fits reports whether w has the size that ueberzugpp gives the image.
func (p placement) fits(w deskWindow, scale float64, g grid) bool {
	if p.imageW == 0 || p.imageH == 0 {
		return true // unknown
	}

	boxW, boxH := float64(p.w*g.cellW), float64(p.h*g.cellH)
	zoom := min(boxW/float64(p.imageW), boxH/float64(p.imageH)) / math.Ceil(scale)

	const off = 3 // ueberzugpp rounds more than once
	return math.Abs(float64(w.area.W)-float64(p.imageW)*zoom) <= off &&
		math.Abs(float64(w.area.H)-float64(p.imageH)*zoom) <= off
}

func abs(n int) int { return max(n, -n) }
