package tui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/preview"
)

// maxNativeImages is how many drawn thumbnails are kept, so that going back to
// a result shows its thumbnail at once.
const maxNativeImages = 16

// nativeKey is an image at one size. The pixel size of a cell belongs to it: a
// new font size needs a new bitmap in kitty mode.
type nativeKey struct {
	path         string
	width, rows  int
	cellW, cellH int
}

// nativeImage is a drawn thumbnail. It has no lines when it could not be drawn.
type nativeImage struct {
	key   nativeKey
	lines []string
	kitty *preview.KittyImage // nil for half-blocks
}

// nativeRenderedMsg brings a thumbnail that was drawn in the background.
type nativeRenderedMsg struct {
	image nativeImage
	epoch int
}

// nativeThumbs is the state of the native thumbnail modes. Drawing one takes
// tens of milliseconds, so it runs in a command, one at a time: moving fast
// through the list then skips the thumbnails that were only passed by.
type nativeThumbs struct {
	shown nativeImage // what renderPreview puts on the screen
	stale bool        // shown is an old version of its file

	cache []nativeImage // the newest is last

	next  *nativeKey // to draw as soon as nothing else is drawn
	busy  bool
	epoch int // a new one makes what is being drawn useless
}

// reset forgets all drawn thumbnails.
func (n *nativeThumbs) reset() {
	*n = nativeThumbs{busy: n.busy, epoch: n.epoch + 1}
}

// changed forgets the drawings of a file that has new content. The one on the
// screen stays until the new one is ready.
func (n *nativeThumbs) changed(path string) {
	n.cache = slices.DeleteFunc(n.cache, func(img nativeImage) bool { return img.key.path == path })
	n.stale = n.stale || n.shown.key.path == path
	n.epoch++
}

func (n *nativeThumbs) cached(key nativeKey) (nativeImage, bool) {
	i := slices.IndexFunc(n.cache, func(img nativeImage) bool { return img.key == key })
	if i < 0 {
		return nativeImage{}, false
	}

	img := n.cache[i]
	n.cache = append(slices.Delete(n.cache, i, i+1), img)

	return img, true
}

func (n *nativeThumbs) keep(img nativeImage) {
	n.cache = append(n.cache, img)
	if len(n.cache) > maxNativeImages {
		n.cache = slices.Delete(n.cache, 0, 1)
	}
}

// showNative shows the thumbnail of the selected result, or asks for it to be
// drawn: Update starts that with drawNative. In kitty mode this also sends the
// image to the terminal, which View must not do: Bubble Tea only rewrites the
// lines that changed.
func (m *Model) showNative() {
	m.native.next = nil

	v, ok := m.selectedVideo()
	if !ok || m.width < wideWidth || m.splitAnimating() {
		return
	}

	path := m.thumbnailPaths[v.ID]
	_, width, rows, _ := m.previewGeometry()
	if path == "" || rows < 3 || width < 8 {
		return
	}

	key := nativeKey{path: path, width: width, rows: rows}
	if m.output.Mode == preview.ModeKitty && m.kitty != nil {
		key.cellW, key.cellH = m.kitty.CellSize()
	}
	if m.native.shown.key == key && !m.native.stale {
		return
	}

	img, ok := m.native.cached(key)
	if !ok {
		m.native.next = &key
		return
	}

	if img.kitty != nil && m.kitty.Show(img.kitty) != nil {
		img = nativeImage{}
	}
	m.native.shown, m.native.stale = img, false
}

// drawNative draws the thumbnail that showNative asked for.
func (m *Model) drawNative() tea.Cmd {
	if m.native.next == nil || m.native.busy {
		return nil
	}

	key, epoch := *m.native.next, m.native.epoch
	mode, kitty := m.output.Mode, m.kitty
	m.native.next, m.native.busy = nil, true

	return func() tea.Msg {
		img := nativeImage{key: key}

		switch {
		case mode == preview.ModeKitty && kitty != nil:
			if drawn, err := kitty.Prepare(key.path, key.width, key.rows); err == nil {
				img.kitty, img.lines = drawn, drawn.Lines
			}
		case mode == preview.ModeHalfBlocks:
			img.lines, _ = preview.HalfBlocks(key.path, key.width, key.rows)
		}

		return nativeRenderedMsg{image: img, epoch: epoch}
	}
}

// nativeRendered keeps a drawn thumbnail and shows it if it is still the
// selected one. Otherwise showNative asks for the one that is.
func (m *Model) nativeRendered(msg nativeRenderedMsg) {
	m.native.busy = false
	if msg.epoch == m.native.epoch {
		m.native.keep(msg.image)
	}

	m.showNative()
}
