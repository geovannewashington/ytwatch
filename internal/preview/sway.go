package preview

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// sway counts the place of a window from below the bar, while ueberzugpp counts
// from the top of the screen, so an image is as much too low as the bar is high.
type sway struct{ socket string }

const (
	swayCommand   = 0
	swaySubscribe = 2
	swayTree      = 4

	swayMagic   = "i3-ipc"
	maxSwayBody = 32 << 20
)

// swayNode is a part of the tree of sway: a screen, a workspace or a window.
type swayNode struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	PID        int    `json:"pid"`
	Focused    bool   `json:"focused"`
	Rect       rect   `json:"rect"`
	WindowRect rect   `json:"window_rect"` // inside Rect, without borders

	Scale     float64 `json:"scale"`             // of a screen
	Workspace string  `json:"current_workspace"` // that a screen shows

	Nodes    []swayNode `json:"nodes"`
	Floating []swayNode `json:"floating_nodes"`
}

func (s sway) windows() ([]deskWindow, error) {
	data, err := s.call(swayTree, "")
	if err != nil {
		return nil, err
	}

	return parseSwayTree(data)
}

func parseSwayTree(data []byte) ([]deskWindow, error) {
	var root swayNode
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}

	return root.windows(deskWindow{}, ""), nil
}

// windows lists the windows below a node of the tree. in has what is known from
// the nodes above it, and front is the workspace that the screen shows.
func (n swayNode) windows(in deskWindow, front string) []deskWindow {
	switch n.Type {
	case "output":
		in.scale, front = max(n.Scale, 0.1), n.Workspace
	case "workspace":
		in.workspace, in.visible = n.Name, n.Name == front
	case "floating_con":
		in.floating = true
	}

	if n.PID != 0 && len(n.Nodes) == 0 && len(n.Floating) == 0 {
		in.id, in.pid, in.area, in.focused = strconv.FormatInt(n.ID, 10), n.PID, n.Rect, n.Focused
		if inner := n.WindowRect; inner.W > 0 && inner.H > 0 {
			in.area = rect{n.Rect.X + inner.X, n.Rect.Y + inner.Y, inner.W, inner.H}
		}

		return []deskWindow{in}
	}

	var found []deskWindow
	for _, child := range append(n.Nodes, n.Floating...) {
		found = append(found, child.windows(in, front)...)
	}

	return found
}

func (s sway) apply(f fix, terminal deskWindow) error {
	var commands []string
	if f.follow {
		name := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(terminal.workspace)
		commands = append(commands, `move --no-auto-back-and-forth container to workspace "`+name+`"`)
	}
	if f.move {
		commands = append(commands, fmt.Sprintf("move absolute position %d px %d px", f.x, f.y))
	}

	_, err := s.call(swayCommand, "[con_id="+f.window.id+"] "+strings.Join(commands, ", "))

	return err
}

func (s sway) watch(stop <-chan struct{}, changed func()) {
	conn, err := dialDesktop(s.socket, stop)
	if err != nil || swayWrite(conn, swaySubscribe, `["window","workspace"]`) != nil {
		return
	}

	for {
		body, err := swayRead(conn)
		if err != nil {
			return
		}

		var event struct {
			Change string `json:"change"`
		}
		if json.Unmarshal(body, &event) == nil && event.Change != "title" {
			changed()
		}
	}
}

// call sends one message and reads the answer.
func (s sway) call(kind uint32, body string) ([]byte, error) {
	conn, err := dialDesktop(s.socket, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if err := swayWrite(conn, kind, body); err != nil {
		return nil, err
	}

	return swayRead(conn)
}

func swayWrite(w io.Writer, kind uint32, body string) error {
	message := []byte(swayMagic)
	message = binary.NativeEndian.AppendUint32(message, uint32(len(body)))
	message = binary.NativeEndian.AppendUint32(message, kind)
	_, err := w.Write(append(message, body...))

	return err
}

func swayRead(r io.Reader) ([]byte, error) {
	header := make([]byte, len(swayMagic)+8)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}

	size := binary.NativeEndian.Uint32(header[len(swayMagic):])
	if !bytes.HasPrefix(header, []byte(swayMagic)) || size > maxSwayBody {
		return nil, errors.New("not an answer of sway")
	}
	body := make([]byte, size)
	_, err := io.ReadFull(r, body)

	return body, err
}
