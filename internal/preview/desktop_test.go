package preview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTheOrderOfTheDesktopsIsTheOneOfUeberzugpp(t *testing.T) {
	set := map[string]string{"NIRI_SOCKET": "/n", "SWAYSOCK": "/s", "HYPRLAND_INSTANCE_SIGNATURE": "h"}
	getenv := func(name string) string { return set[name] }

	if _, ok := detectDesktop(getenv).(niri); !ok {
		t.Error("niri is first")
	}
	delete(set, "NIRI_SOCKET")
	if _, ok := detectDesktop(getenv).(sway); !ok {
		t.Error("then sway")
	}
	delete(set, "SWAYSOCK")
	if _, ok := detectDesktop(getenv).(hyprland); !ok {
		t.Error("then Hyprland")
	}
	delete(set, "HYPRLAND_INSTANCE_SIGNATURE")
	if detectDesktop(getenv) != nil {
		t.Error("on X11 the images are inside the terminal")
	}
}

func TestHyprlandWindows(t *testing.T) {
	const clients = `[
		{"address":"0xa","mapped":true,"at":[32,32],"size":[872,984],"workspace":{"id":1,"name":"1"},"monitor":0,"pid":100},
		{"address":"0xb","mapped":true,"at":[60,70],"size":[80,60],"workspace":{"name":"video"},"monitor":0,"pid":400,"floating":true},
		{"address":"0xc","mapped":true,"at":[0,0],"size":[80,60],"workspace":{"id":-98,"name":"special:magic"},"monitor":0,"pid":401},
		{"address":"0xd","mapped":false,"pid":402}]`
	const monitors = `[{"id":0,"scale":1.5,"activeWorkspace":{"id":1,"name":"1"},"specialWorkspace":{"address":"","name":""}}]`

	windows, err := parseHyprland([]byte(clients), []byte(monitors), []byte(`{"address":"0xa"}`))
	if err != nil || len(windows) != 3 {
		t.Fatalf("windows = %+v, %v", windows, err)
	}

	if w := windows[0]; w.workspace != "1" || !w.visible || !w.focused || w.scale != 1.5 || w.area != (rect{32, 32, 872, 984}) {
		t.Errorf("terminal = %+v", w)
	}
	// A new version gives no number to a workspace with a name.
	if w := windows[1]; w.workspace != "name:video" || w.visible || w.focused || !w.floating {
		t.Errorf("image = %+v", w)
	}
	if w := windows[2]; w.workspace != "special:magic" || w.visible {
		t.Errorf("special = %+v", w)
	}
}

func niriWindows(t *testing.T, data string) []niriWindow {
	t.Helper()
	var windows []niriWindow
	if err := json.Unmarshal([]byte(data), &windows); err != nil {
		t.Fatal(err)
	}

	return windows
}

func TestNiriWindows(t *testing.T) {
	spaces := []niriWorkspace{{ID: 1, Output: "DP-1", Active: true}, {ID: 2, Output: "DP-1"}}
	var outputs map[string]niriOutput
	if err := json.Unmarshal([]byte(`{"DP-1":{"logical":{"width":1920,"scale":1.0}},"DP-2":{"logical":null}}`), &outputs); err != nil {
		t.Fatal(err)
	}
	look := niriLook{gap: 20}

	// The second window of the second column. Version 26.04 does not say where.
	const old = `[
		{"id":1,"pid":10,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[1,1],"tile_size":[600,1000],"window_size":[594,994],"window_offset_in_tile":[3,3]}},
		{"id":2,"pid":11,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[2,1],"tile_size":[700,400],"window_size":[694,394],"window_offset_in_tile":[3,3]}},
		{"id":3,"pid":12,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[2,2],"tile_size":[700,580],"window_size":[694,574],"window_offset_in_tile":[3,3]}},
		{"id":4,"pid":13,"workspace_id":2,"layout":{"pos_in_scrolling_layout":[1,1],"tile_size":[1880,1000],"window_size":[1874,994],"window_offset_in_tile":[3,3]}}]`
	windows := niriDesktop(niriWindows(t, old), spaces, outputs, look)
	if w := windows[2]; w.area != (rect{643, 443, 694, 574}) || !w.guessed || w.lost || !w.visible || w.workspace != "1" {
		t.Errorf("window = %+v", w)
	}
	if w := windows[3]; w.area.X != 23 || w.area.Y != 23 || w.visible {
		t.Errorf("a window as wide as the screen = %+v", w)
	}

	bars := niriDesktop(niriWindows(t, old), spaces, outputs, niriLook{gap: 20, left: 10, top: 30})
	if w := bars[0]; w.area.X != 33 || w.area.Y != 53 || w.border != 3 {
		t.Errorf("struts move it: %+v", w)
	}

	// Three columns that do not fit can be anywhere.
	const wide = `[
		{"id":1,"pid":10,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[1,1],"tile_size":[930,1000]}},
		{"id":2,"pid":11,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[2,1],"tile_size":[930,1000]}},
		{"id":3,"pid":12,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[3,1],"tile_size":[930,1000]}}]`
	if w := niriDesktop(niriWindows(t, wide), spaces, outputs, look)[0]; !w.lost {
		t.Errorf("its place is not known: %+v", w)
	}

	const told = `[{"id":1,"pid":10,"workspace_id":1,"layout":{"pos_in_scrolling_layout":[1,1],"tile_size":[930,1000],"window_size":[924,994],
		"tile_pos_in_workspace_view":[-400.0,45.0],"window_offset_in_tile":[3,3]}}]`
	if w := niriDesktop(niriWindows(t, told), spaces, outputs, look)[0]; w.area.X != -397 || w.area.Y != 48 || w.guessed || w.lost {
		t.Errorf("a new version says it: %+v", w)
	}
}

func TestTheLookOfNiri(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.kdl")
	getenv := func(name string) string { return map[string]string{"NIRI_CONFIG": path}[name] }

	if look := readNiriLook(getenv); look != (niriLook{gap: defaultNiriGap}) {
		t.Errorf("without a config: %+v", look)
	}

	config := "layout {\n    // gaps 3\n    gaps 8.5\n    always-center-single-column // yes\n    struts {\n        left 64\n        top -5\n    }\n    // center-focused-column \"always\"\n}\n"
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if look := readNiriLook(getenv); look != (niriLook{gap: 8.5, left: 64, top: -5, centerSingle: true}) {
		t.Errorf("look = %+v", look)
	}
}

func TestTheTerminalAmongTheWindowsOfOneProcess(t *testing.T) {
	g := grid{pids: []int{100}, cols: 100, rows: 40, cellW: 10, cellH: 20}
	parent := func(int) int { return 0 }
	big := rect{0, 0, 1006, 810}
	first := deskWindow{id: "1", pid: 100, scale: 1, area: big}
	second := deskWindow{id: "2", pid: 100, scale: 1, area: big, focused: true}
	small := deskWindow{id: "3", pid: 100, scale: 1, area: rect{0, 0, 500, 810}, focused: true}

	if w, ok := g.find([]deskWindow{small, first}, parent, "", true); !ok || w.id != "1" {
		t.Errorf("only one has the size: %+v, %v", w, ok)
	}
	if w, ok := g.find([]deskWindow{first, second}, parent, "1", true); !ok || w.id != "2" {
		t.Errorf("a key was pressed in the one with the focus: %+v, %v", w, ok)
	}
	if w, ok := g.find([]deskWindow{first, second}, parent, "1", false); !ok || w.id != "1" {
		t.Errorf("later the focus can be in another one: %+v, %v", w, ok)
	}
	if w, ok := g.find([]deskWindow{first, second}, parent, "", false); ok {
		t.Errorf("it is not known which one: %+v", w)
	}
}
