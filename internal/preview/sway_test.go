package preview

import (
	"strings"
	"testing"
)

// swayDesktop is a screen with a bar of 25 pixels, a terminal on workspace 2
// below a title of 22, and a browser on workspace 5.
func swayDesktop(t *testing.T, front string, image string) []deskWindow {
	t.Helper()

	windows, err := parseSwayTree([]byte(`{"type":"root","nodes":[{"type":"output","scale":1.0,"current_workspace":"` + front + `","nodes":[
		{"type":"workspace","name":"2","nodes":[{"id":7,"type":"con","pid":100,"app_id":"Alacritty",
			"rect":{"x":1080,"y":47,"width":2560,"height":1393},"window_rect":{"x":0,"y":0,"width":2560,"height":1393}}],
			"floating_nodes":[` + image + `]},
		{"type":"workspace","name":"5","nodes":[{"id":8,"type":"con","pid":200,"app_id":"firefox"}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}

	return windows
}

var swayGrid = grid{pids: []int{300}, cols: 170, rows: 39, cellW: 15, cellH: 35}

func parents(pid int) int { return map[int]int{300: 250, 250: 100, 100: 1}[pid] }

func TestSwayPutsAnImageOverItsCells(t *testing.T) {
	const image = `{"id":9,"type":"floating_con","pid":400,"rect":{"x":1130,"y":261,"width":459,"height":315}}`
	windows := swayDesktop(t, "2", image)
	terminal, ok := swayGrid.find(windows, parents, "", false)
	if !ok || terminal.id != "7" || !terminal.visible {
		t.Fatalf("terminal = %+v", terminal)
	}

	gif := placement{path: "a", x: 3, y: 5, w: 32, h: 9, imageW: 498, imageH: 342}
	thumbnail := placement{path: "b", x: 100, y: 5, w: 60, h: 16, imageW: 1280, imageH: 720}

	// 5 pixels are left at the side of the cells and 14 above them.
	got := findFixes(windows, terminal, swayGrid, 400, []placement{thumbnail, gif})
	if len(got) != 1 || got[0].window.id != "9" || !got[0].move || got[0].follow || got[0].x != 1130 || got[0].y != 236 {
		t.Errorf("fixes = %+v", got)
	}

	placed := swayDesktop(t, "2", strings.Replace(image, `"y":261`, `"y":236`, 1))
	if got := findFixes(placed, terminal, swayGrid, 400, []placement{thumbnail, gif}); got != nil {
		t.Errorf("it is in its place: %+v", got)
	}
	if got := findFixes(windows, terminal, swayGrid, 401, []placement{gif}); got != nil {
		t.Errorf("a window of another program was moved: %+v", got)
	}
}

func TestAnImageStaysOnTheWorkspaceOfTheTerminal(t *testing.T) {
	windows := swayDesktop(t, "5", "")
	terminal, _ := swayGrid.find(windows, parents, "", false)
	if terminal.visible {
		t.Fatal("workspace 5 is in front")
	}

	windows = append(windows, deskWindow{id: "9", pid: 400, workspace: "5", visible: true})
	got := findFixes(windows, terminal, swayGrid, 400, []placement{{path: "a", w: 10, h: 5}})
	if len(got) != 1 || !got[0].follow || got[0].move {
		t.Errorf("only a move back, as a new position would show it here: %+v", got)
	}
}

func TestAnImageWaitsForAPlaceToOpen(t *testing.T) {
	terminal := deskWindow{id: "1", visible: true, needsFocus: true}
	if takesImages([]deskWindow{terminal}, terminal) {
		t.Error("no window has the focus")
	}

	other := deskWindow{id: "2", focused: true}
	if !takesImages([]deskWindow{terminal, other}, terminal) {
		t.Error("another window may have the focus")
	}

	terminal.visible = false
	if takesImages([]deskWindow{terminal, other}, terminal) {
		t.Error("the image would open on another workspace")
	}
}

func TestTheGridInTmux(t *testing.T) {
	g, ok := swayGrid.inTmux("55 170 40 85 3 on top\n")
	if !ok || g.pids[0] != 55 || g.cols != 170 || g.rows != 40 || g.left != 85 || g.top != 4 {
		t.Errorf("grid = %+v, %v", g, ok)
	}
	if g, _ := swayGrid.inTmux("55 170 40 0 0 2 top"); g.top != 2 {
		t.Errorf("two status lines: %+v", g)
	}
	if g, _ := swayGrid.inTmux("55 170 40 0 0 on bottom"); g.top != 0 {
		t.Errorf("a status line below: %+v", g)
	}
	if _, ok := swayGrid.inTmux(" 0 0 0 0 on bottom"); ok {
		t.Error("a session without a client has no window")
	}
}
