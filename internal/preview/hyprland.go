package preview

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// hyprland opens an image on the workspace that is looked at. Inside tmux
// ueberzugpp also places it from the window that has the focus, and not from the
// terminal.
type hyprland struct{ folder string }

// hyprlandFolder is where the sockets are.
func hyprlandFolder(getenv func(string) string, signature string) string {
	folder := filepath.Join(getenv("XDG_RUNTIME_DIR"), "hypr", signature)
	if _, err := os.Stat(folder); err != nil {
		return filepath.Join("/tmp/hypr", signature) // before version 0.40
	}

	return folder
}

// hyprlandRules keep the window of an image from taking the focus or a place
// among the other windows. ueberzugpp adds such rules itself, but in a way that
// Hyprland does not know when its config is in Lua.
const hyprlandRules = `hl.window_rule({ name = "ytwatch-images", match = { title = "ueberzugpp_.*" }, ` +
	`float = true, no_focus = true, no_anim = true, no_shadow = true, no_blur = true, border_size = 0, rounding = 0 })`

func (h hyprland) addRules() {
	_, _ = h.call("/eval " + hyprlandRules) // an older one does not know eval
}

// hyprlandWorkspace has a name in every version. Only numbers are an ID in all.
type hyprlandWorkspace struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// selector is how a dispatcher calls the workspace.
func (w hyprlandWorkspace) selector() string {
	switch {
	case w.ID > 0:
		return strconv.Itoa(w.ID)
	case strings.HasPrefix(w.Name, "special"):
		return w.Name
	}

	return "name:" + w.Name
}

type hyprlandClient struct {
	Address   string            `json:"address"`
	Mapped    bool              `json:"mapped"`
	At        [2]int            `json:"at"`
	Size      [2]int            `json:"size"`
	Floating  bool              `json:"floating"`
	Monitor   int               `json:"monitor"`
	PID       int               `json:"pid"`
	Workspace hyprlandWorkspace `json:"workspace"`
}

type hyprlandMonitor struct {
	ID        int               `json:"id"`
	Scale     float64           `json:"scale"`
	Workspace hyprlandWorkspace `json:"activeWorkspace"`
	Special   hyprlandWorkspace `json:"specialWorkspace"`
}

func (h hyprland) windows() ([]deskWindow, error) {
	clients, err := h.call("j/clients")
	if err != nil {
		return nil, err
	}
	monitors, err := h.call("j/monitors")
	if err != nil {
		return nil, err
	}
	active, err := h.call("j/activewindow")
	if err != nil {
		return nil, err
	}

	return parseHyprland(clients, monitors, active)
}

func parseHyprland(clientData, monitorData, activeData []byte) ([]deskWindow, error) {
	var clients []hyprlandClient
	var monitors []hyprlandMonitor
	var active hyprlandClient // without an address when no window has the focus
	if err := errors.Join(json.Unmarshal(clientData, &clients),
		json.Unmarshal(monitorData, &monitors), json.Unmarshal(activeData, &active)); err != nil {
		return nil, err
	}

	var windows []deskWindow
	for _, c := range clients {
		if !c.Mapped {
			continue
		}

		w := deskWindow{
			id: c.Address, pid: c.PID, floating: c.Floating, scale: 1,
			area:       rect{c.At[0], c.At[1], c.Size[0], c.Size[1]},
			workspace:  c.Workspace.selector(),
			focused:    c.Address == active.Address,
			needsFocus: true,
		}

		for _, m := range monitors {
			if m.ID == c.Monitor {
				w.scale = max(m.Scale, 0.1)
			}
			w.visible = w.visible || c.Workspace.Name == m.Workspace.Name || c.Workspace.Name == m.Special.Name
		}
		windows = append(windows, w)
	}

	return windows, nil
}

func (h hyprland) apply(f fix, terminal deskWindow) error {
	window := "address:" + f.window.id

	var errs []error
	if !f.window.floating {
		errs = append(errs, h.dispatch("setfloating "+window, "hl.dsp.window.float({ action = \"set\", window = %s })", window))
	}
	if f.follow {
		errs = append(errs, h.dispatch("movetoworkspacesilent "+terminal.workspace+","+window,
			"hl.dsp.window.move({ workspace = %s, follow = false, window = %s })", terminal.workspace, window))
	}
	if f.move {
		errs = append(errs, h.dispatch(fmt.Sprintf("movewindowpixel exact %d %d,%s", f.x, f.y, window),
			fmt.Sprintf("hl.dsp.window.move({ x = %d, y = %d, relative = false, window = %%s })", f.x, f.y), window))
	}

	return errors.Join(errs...)
}

// dispatch runs a dispatcher. Hyprland with a config in Lua does not know the
// old way to write one, so the same is then sent as Lua, with values as its
// strings.
func (h hyprland) dispatch(command, lua string, values ...string) error {
	if answer, err := h.call("/dispatch " + command); err != nil || string(answer) == "ok" {
		return err
	}

	quoted := make([]any, len(values))
	for i, v := range values {
		quoted[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v) + `"`
	}
	answer, err := h.call("/eval hl.dispatch(" + fmt.Sprintf(lua, quoted...) + ")")
	if err == nil && string(answer) != "ok" {
		err = errors.New("Hyprland: " + string(answer))
	}

	return err
}

func (h hyprland) watch(stop <-chan struct{}, changed func()) {
	conn, err := dialDesktop(filepath.Join(h.folder, ".socket2.sock"), stop)
	if err != nil {
		return
	}

	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		switch event, _, _ := strings.Cut(lines.Text(), ">>"); event {
		case "configreloaded": // which drops the rules
			h.addRules()
		case "openwindow", "movewindow", "changefloatingmode", "fullscreen",
			"workspace", "focusedmon", "activespecial", "moveworkspace", "activewindow":
			changed()
		}
	}
}

func (h hyprland) call(request string) ([]byte, error) {
	conn, err := dialDesktop(filepath.Join(h.folder, ".socket.sock"), nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if _, err := io.WriteString(conn, request); err != nil {
		return nil, err
	}

	return io.ReadAll(conn)
}
