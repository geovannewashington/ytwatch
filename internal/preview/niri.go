package preview

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// niri up to version 26.04 does not say where a tiled window is, and ueberzugpp
// then takes it to be in the corner of the screen. For those its place is worked
// out here from the windows before it, as long as all columns fit on the screen.
type niri struct {
	socket string
	look   niriLook
}

// niriLook is what the config of niri says about the places of windows.
type niriLook struct {
	gap          float64 // between the windows
	left, right  float64 // that is kept free, called struts
	top          float64
	centerSingle bool // a column that is alone is in the middle
	centerAll    bool // the column in use is in the middle
}

const defaultNiriGap = 16

var (
	niriComments     = regexp.MustCompile(`(?m)(^|\s)//.*$`)
	niriStruts       = regexp.MustCompile(`struts\s*\{([^}]*)\}`)
	niriStrut        = regexp.MustCompile(`(left|right|top)\s+(-?[0-9.]+)`)
	niriGaps         = regexp.MustCompile(`(?m)^\s*gaps\s+([0-9.]+)`)
	niriCenterSingle = regexp.MustCompile(`(?m)^\s*always-center-single-column\s*($|;|true)`)
	niriCenterAll    = regexp.MustCompile(`(?m)^\s*center-focused-column\s+"always"`)
)

// readNiriLook reads the config of niri, which does not tell it in another way.
func readNiriLook(getenv func(string) string) niriLook {
	path := getenv("NIRI_CONFIG")
	if path == "" {
		folder := getenv("XDG_CONFIG_HOME")
		if folder == "" {
			folder = filepath.Join(getenv("HOME"), ".config")
		}
		path = filepath.Join(folder, "niri", "config.kdl")
	}

	data, _ := os.ReadFile(path) // without one, niri has its defaults
	data = niriComments.ReplaceAll(data, nil)
	look := niriLook{
		gap:          defaultNiriGap,
		centerSingle: niriCenterSingle.Match(data),
		centerAll:    niriCenterAll.Match(data),
	}
	if m := niriGaps.FindSubmatch(data); m != nil {
		if gap, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
			look.gap = gap
		}
	}
	if struts := niriStruts.Find(data); struts != nil {
		sides := map[string]*float64{"left": &look.left, "right": &look.right, "top": &look.top}
		for _, m := range niriStrut.FindAllSubmatch(struts, -1) {
			*sides[string(m[1])], _ = strconv.ParseFloat(string(m[2]), 64)
		}
	}

	return look
}

type niriWindow struct {
	ID        uint64  `json:"id"`
	PID       int     `json:"pid"`
	Workspace *uint64 `json:"workspace_id"`
	App       string  `json:"app_id"`
	Floating  bool    `json:"is_floating"`
	Focused   bool    `json:"is_focused"`
	Layout    struct {
		Place    *[2]int     `json:"pos_in_scrolling_layout"` // column and row, from 1
		TileSize [2]float64  `json:"tile_size"`
		Size     [2]int      `json:"window_size"`
		At       *[2]float64 `json:"tile_pos_in_workspace_view"`
		Inside   [2]float64  `json:"window_offset_in_tile"`
	} `json:"layout"`
}

type niriWorkspace struct {
	ID     uint64 `json:"id"`
	Output string `json:"output"`
	Active bool   `json:"is_active"`
}

type niriOutput struct {
	Logical *struct {
		Width float64 `json:"width"`
		Scale float64 `json:"scale"`
	} `json:"logical"`
}

func (n niri) windows() ([]deskWindow, error) {
	var windows struct{ Windows []niriWindow }
	var workspaces struct{ Workspaces []niriWorkspace }
	var outputs struct{ Outputs map[string]niriOutput }
	err := errors.Join(n.call(`"Windows"`, &windows), n.call(`"Workspaces"`, &workspaces), n.call(`"Outputs"`, &outputs))
	if err != nil {
		return nil, err
	}

	return niriDesktop(windows.Windows, workspaces.Workspaces, outputs.Outputs, n.look), nil
}

func niriDesktop(windows []niriWindow, workspaces []niriWorkspace, outputs map[string]niriOutput, look niriLook) []deskWindow {
	var list []deskWindow
	for _, w := range windows {
		if w.Workspace == nil {
			continue
		}

		d := deskWindow{
			id: strconv.FormatUint(w.ID, 10), pid: w.PID, floating: w.Floating,
			workspace: strconv.FormatUint(*w.Workspace, 10), scale: 1,
			focused: w.Focused && !strings.HasPrefix(w.App, "ueberzugpp_"), needsFocus: true,
		}
		width := 0.0
		for _, space := range workspaces {
			if space.ID != *w.Workspace {
				continue
			}
			d.visible = space.Active
			if output := outputs[space.Output].Logical; output != nil {
				d.scale, width = max(output.Scale, 0.1), output.Width
			}
		}

		x, y, ok := niriPlace(w, windows, width, look)
		d.lost, d.guessed = !ok, w.Layout.At == nil
		d.border = int(math.Round(w.Layout.Inside[0]))
		d.area = rect{int(math.Round(x + w.Layout.Inside[0])), int(math.Round(y + w.Layout.Inside[1])), w.Layout.Size[0], w.Layout.Size[1]}
		list = append(list, d)
	}

	return list
}

// niriPlace is where the tile of a window starts. ok is false when that cannot
// be known, because the columns are wider than the screen and can be scrolled.
func niriPlace(w niriWindow, windows []niriWindow, width float64, look niriLook) (x, y float64, ok bool) {
	if at := w.Layout.At; at != nil {
		return at[0], at[1], true
	}
	if w.Layout.Place == nil {
		return 0, 0, false
	}
	column, row, gap := w.Layout.Place[0], w.Layout.Place[1], look.gap

	columns := map[int]float64{} // the width of each
	x, y = look.left+gap, look.top+gap
	for _, other := range windows {
		place := other.Layout.Place
		if place == nil || other.Workspace == nil || *other.Workspace != *w.Workspace {
			continue
		}

		columns[place[0]] = max(columns[place[0]], other.Layout.TileSize[0])
		if place[0] == column && place[1] < row {
			y += other.Layout.TileSize[1] + gap
		}
	}

	total := gap
	for c, columnWidth := range columns {
		total += columnWidth + gap
		if c < column {
			x += columnWidth + gap
		}
	}

	if w.Layout.TileSize[0] >= width { // full screen
		return 0, 0, true
	}

	width -= look.left + look.right

	// A column as wide as the screen fills it when it is looked at.
	alone := len(columns) == 1 && (look.centerSingle || look.centerAll)
	if alone || w.Layout.TileSize[0]+2*gap+1 >= width {
		return look.left + (width-w.Layout.TileSize[0])/2, y, true
	}

	return x, y, total <= width+1 && !look.centerAll
}

func (n niri) apply(f fix, terminal deskWindow) error {
	var errs []error
	if f.follow {
		errs = append(errs, n.action(`"MoveWindowToWorkspace":{"window_id":%s,"reference":{"Id":%s},"focus":false}`, f.window.id, terminal.workspace))
	}
	if f.move {
		if !f.window.floating {
			errs = append(errs, n.action(`"MoveWindowToFloating":{"id":%s}`, f.window.id))
		}

		// niri counts a fixed place from below the bar, as the guess does. A
		// place that niri told is from the top of the screen.
		how, x, y := "SetFixed", f.x-f.window.border, f.y-f.window.border
		if !terminal.guessed {
			how, x, y = "AdjustFixed", f.x-f.window.area.X, f.y-f.window.area.Y
		}
		errs = append(errs, n.action(`"MoveFloatingWindow":{"id":%s,"x":{"%s":%d},"y":{"%s":%d}}`, f.window.id, how, x, how, y))
	}

	return errors.Join(errs...)
}

func (n niri) action(format string, values ...any) error {
	return n.call(`{"Action":{`+fmt.Sprintf(format, values...)+`}}`, nil)
}

// call sends a request, and puts the answer in to unless it is nil.
func (n niri) call(request string, to any) error {
	conn, err := dialDesktop(n.socket, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.Write([]byte(request + "\n")); err != nil {
		return err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return err
	}

	var answer struct {
		Ok  json.RawMessage
		Err string
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return err
	}
	if answer.Err != "" {
		return errors.New("niri: " + answer.Err)
	}
	if to == nil {
		return nil
	}

	return json.Unmarshal(answer.Ok, to)
}

func (n niri) watch(stop <-chan struct{}, changed func()) {
	conn, err := dialDesktop(n.socket, stop)
	if err != nil {
		return
	}
	if _, err := conn.Write([]byte("\"EventStream\"\n")); err != nil {
		return
	}

	lines := bufio.NewReader(conn)
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			return
		}
		for _, event := range []string{"WindowOpenedOrChanged", "WorkspaceActivated", "WindowFocusChanged", "WindowLayoutsChanged"} {
			if strings.HasPrefix(line, `{"`+event+`"`) {
				changed()
			}
		}
	}
}
