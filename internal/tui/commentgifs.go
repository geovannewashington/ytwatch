package tui

import (
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/geovannewashington/ytwatch/internal/preview"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// The GIFs of the comments near the screen show their first frame. The one of
// the comment under the cursor moves, so a page of them stays calm and cheap.

const (
	gifMaxCols    = 32
	gifKittyRows  = 8
	gifBlockRows  = 10 // half-blocks are coarse, so they get a little more room
	gifDownloads  = 3  // pictures that are read at the same time
	gifRowsBefore = 3  // comments above the first one on screen that are read too
)

// gifKey is a GIF at one size. The pixel size of a cell belongs to it, as for
// the thumbnail: see nativeKey.
type gifKey struct {
	id           string // of the comment
	cols, rows   int
	cellW, cellH int
}

// gifStill is the first frame of a GIF.
type gifStill struct {
	key     gifKey
	slot    int // its place in the terminal, see preview.StillGIF
	path    string
	lines   []string
	loading bool
	failed  bool
}

// commentGIFs are the pictures of the comments that are open.
type commentGIFs struct {
	stills []*gifStill // the newest is last
	epoch  int         // a new one makes what is being read useless

	frames  []preview.GIFFrame // of the GIF that moves
	moving  gifKey             // which one that is, also while its frames are read
	reading bool               // frames are being read
	frame   int
	ticking bool

	window  gifKey // the GIF that ueberzugpp shows
	covered bool   // its window is there, so the half-blocks below can go
}

// gifCoverDelay is how long the window of ueberzugpp takes to open. Until then
// the half-blocks fill its place.
const gifCoverDelay = 250 * time.Millisecond

type gifCoveredMsg struct{ key gifKey }

type gifStillMsg struct {
	key   gifKey
	epoch int
	path  string
	lines []string
	err   error
}

type gifFramesMsg struct {
	key    gifKey
	epoch  int
	frames []preview.GIFFrame
}

type gifTickMsg struct{}

// gifMode is how the pictures in the comments are drawn as text. With ueberzugpp
// they are half-blocks, which scroll with the text, and a window covers the one
// that moves: see placeGIF. Without colours half-blocks would show nothing, and
// only a label is left.
func (m *Model) gifMode() preview.Mode {
	switch {
	case m.output.Mode == preview.ModeKitty && m.kitty != nil:
		return preview.ModeKitty
	case m.output.Mode == preview.ModeOff || lipgloss.ColorProfile() == termenv.Ascii:
		return preview.ModeOff
	}

	return preview.ModeHalfBlocks
}

// gifWindow reports whether ueberzugpp shows the GIF of the selected comment.
func (m *Model) gifWindow() bool {
	return m.output.Mode == preview.ModeUeberzug && preview.ShowsGIFs(m.output.Ueberzug) && m.gifMode() != preview.ModeOff
}

// gifKeyOf is the size of the GIF of a comment in width columns. The size is
// known before the picture is, so the text does not jump when it comes.
func (m *Model) gifKeyOf(comment youtube.Comment, width int) gifKey {
	key := gifKey{id: comment.ID, cellW: 1, cellH: 2}
	limit := gifBlockRows
	switch {
	case m.gifMode() == preview.ModeKitty:
		key.cellW, key.cellH = m.kitty.CellSize()
		limit = gifKittyRows
	case m.gifWindow():
		key.cellW, key.cellH = preview.TerminalCellSize() // the window fills the cells
	}
	limit = min(limit, max(3, m.commentsRows()/2))
	key.cols, key.rows = preview.GIFCells(comment.GIF.Width, comment.GIF.Height, key.cellW, key.cellH, min(width, gifMaxCols), limit)

	return key
}

// gifLines are the lines that show the GIF of a comment, or say that there is
// one. There are none for a comment without a GIF.
func (m *Model) gifLines(comment youtube.Comment, width int) []string {
	if comment.GIF.URL == "" {
		return nil
	}
	if m.gifMode() == preview.ModeOff {
		return []string{metaStyle.Render("[GIF]")}
	}

	key := m.gifKeyOf(comment, width)
	if m.gifs.moving == key && len(m.gifs.frames) > 0 && comment.ID == m.comments.selectedID() {
		return m.gifs.frames[m.gifs.frame%len(m.gifs.frames)].Lines
	}

	// A picture keeps its shape, so it can be a little smaller than its cells,
	// and half-blocks would stick out around it.
	if m.gifs.covered && m.gifs.window == key {
		return make([]string, max(1, key.rows))
	}

	label := "GIF loading..."
	if still := m.gifs.still(key); still != nil {
		if still.failed {
			label = "[GIF] could not be read"
		}
		if len(still.lines) > 0 {
			return still.lines
		}
	}

	lines := make([]string, max(1, key.rows))
	lines[0] = metaStyle.Render(label)

	return lines
}

func (g *commentGIFs) still(key gifKey) *gifStill {
	i := slices.IndexFunc(g.stills, func(s *gifStill) bool { return s.key == key })
	if i < 0 {
		return nil
	}

	return g.stills[i]
}

// selectedID is the ID of the comment under the cursor, or "".
func (c *commentsView) selectedID() string {
	if c.cursor.thread >= len(c.threads) || c.cursor.reply >= len(c.threads[c.cursor.thread].replies) {
		return ""
	}

	return c.comment(c.cursor).ID
}

// nearbyGIFs lists the comments with a GIF that are on the screen or close to
// it, the one under the cursor first.
func (m *Model) nearbyGIFs() []commentRow {
	c := &m.comments
	rows := c.rows()
	cursor := indexOf(rows, c.cursor)
	if cursor < 0 {
		return nil
	}

	first := cursor
	if top := indexOf(rows, c.top); top >= 0 && top < cursor {
		first = top
	}
	// A comment takes two lines at least.
	first, last := max(0, first-gifRowsBefore), min(len(rows), cursor+max(6, m.commentsRows()/2))

	var found []commentRow
	for _, row := range append([]commentRow{c.cursor}, rows[first:last]...) {
		if c.comment(row).GIF.URL != "" && !slices.Contains(found, row) && len(found) < preview.MaxGIFStills/2 {
			found = append(found, row)
		}
	}

	return found
}

// syncGIFs reads the pictures that are needed now, and moves the one of the
// selected comment. Update calls it after every message.
func (m *Model) syncGIFs() tea.Cmd {
	g := &m.gifs
	if !m.showComments {
		if len(g.stills) > 0 || g.reading || len(g.frames) > 0 {
			m.closeGIFs()
		}

		return nil
	}
	if m.gifMode() == preview.ModeOff || m.comments.width == 0 {
		return nil
	}

	var cmds []tea.Cmd

	near := m.nearbyGIFs()
	keys := make([]gifKey, len(near))
	for i, row := range near {
		keys[i] = m.gifKeyOf(m.comments.comment(row), m.comments.textWidth(row, m.comments.width))
	}

	loading := 0
	for _, s := range g.stills {
		if s.loading {
			loading++
		}
	}
	for i, row := range near {
		if loading >= gifDownloads {
			break
		}
		if keys[i].rows < 1 || g.still(keys[i]) != nil {
			continue
		}
		slot, ok := g.freeSlot(keys)
		if !ok {
			break
		}

		g.stills = append(g.stills, &gifStill{key: keys[i], slot: slot, loading: true})
		cmds = append(cmds, m.readStill(keys[i], slot, m.comments.comment(row).GIF.URL))
		loading++
	}

	return tea.Batch(append(cmds, m.moveGIF(near, keys))...)
}

// freeSlot finds a place for a new still picture. When all are taken the oldest
// picture that is not in keep leaves.
func (g *commentGIFs) freeSlot(keep []gifKey) (int, bool) {
	if len(g.stills) >= preview.MaxGIFStills {
		old := slices.IndexFunc(g.stills, func(s *gifStill) bool { return !s.loading && !slices.Contains(keep, s.key) })
		if old < 0 {
			return 0, false
		}
		g.stills = slices.Delete(g.stills, old, old+1)
	}

	for slot := range preview.MaxGIFStills {
		if !slices.ContainsFunc(g.stills, func(s *gifStill) bool { return s.slot == slot }) {
			return slot, true
		}
	}

	return 0, false
}

func (m *Model) readStill(key gifKey, slot int, address string) tea.Cmd {
	ctx, epoch, mode, kitty, turn := m.ctx, m.gifs.epoch, m.gifMode(), m.kitty, m.kittyTurn()

	return func() tea.Msg {
		msg := gifStillMsg{key: key, epoch: epoch}

		if msg.path, msg.err = downloadGIF(ctx, address); msg.err != nil {
			return msg
		}

		var frames []preview.GIFFrame
		if mode == preview.ModeKitty {
			if frames, msg.err = kitty.StillGIF(msg.path, key.cols, key.rows, slot); msg.err == nil {
				msg.err = kitty.SendGIF(turn, frames)
			}
		} else {
			frames, msg.err = preview.HalfBlockGIF(msg.path, key.cols, key.rows, 1)
		}
		if msg.err == nil && len(frames) > 0 {
			msg.lines = frames[0].Lines
		}

		return msg
	}
}

// kittyTurn is what the pictures that are read now are sent with, so that late
// ones do not replace those of other comments.
func (m *Model) kittyTurn() int {
	if m.kitty == nil {
		return 0
	}

	return m.kitty.GIFTurn()
}

// downloadGIF is a variable so that tests do not use the network.
var downloadGIF = preview.DownloadGIF

func (m *Model) gifStillRead(msg gifStillMsg) {
	if msg.epoch != m.gifs.epoch {
		return
	}
	if s := m.gifs.still(msg.key); s != nil {
		s.loading, s.failed = false, msg.err != nil
		s.path, s.lines = msg.path, msg.lines
	}
}

// gifMoves reports whether pictures may move now: not while nobody looks, and
// not with [ui] animations turned down.
func (m *Model) gifMoves() bool {
	return m.animations == animFull && !m.unfocused && !m.menuOpen()
}

// moveGIF reads the frames of the GIF under the cursor, and keeps it moving.
func (m *Model) moveGIF(near []commentRow, keys []gifKey) tea.Cmd {
	g := &m.gifs

	var key gifKey
	if len(near) > 0 && near[0] == m.comments.cursor {
		key = keys[0]
	}
	if key != g.moving && !g.reading {
		g.moving, g.frames, g.frame = gifKey{}, nil, 0
	}

	still := g.still(key)
	if still == nil || len(still.lines) == 0 || !m.gifMoves() || g.reading || m.gifWindow() {
		return nil
	}

	if g.moving != key {
		g.moving, g.reading = key, true
		epoch, mode, kitty, path, turn := g.epoch, m.gifMode(), m.kitty, still.path, m.kittyTurn()

		return func() tea.Msg {
			msg := gifFramesMsg{key: key, epoch: epoch}

			var err error
			if mode == preview.ModeKitty {
				if msg.frames, err = kitty.MovingGIF(path, key.cols, key.rows); err == nil {
					err = kitty.SendGIF(turn, msg.frames)
				}
			} else {
				msg.frames, err = preview.HalfBlockGIF(path, key.cols, key.rows, preview.MaxGIFFrames)
			}
			if err != nil {
				msg.frames = nil // the first frame stays
			}

			return msg
		}
	}

	if len(g.frames) < 2 || g.ticking {
		return nil
	}
	g.ticking = true

	return tea.Tick(g.frames[g.frame%len(g.frames)].Delay, func(time.Time) tea.Msg { return gifTickMsg{} })
}

func (m *Model) gifFramesRead(msg gifFramesMsg) {
	if msg.epoch != m.gifs.epoch {
		return
	}
	m.gifs.reading, m.gifs.frame = false, 0
	if msg.key == m.gifs.moving {
		m.gifs.frames = msg.frames
	}
}

// gifTick shows the next frame. Update starts the next tick if it still moves.
func (m *Model) gifTick() {
	m.gifs.ticking = false
	if len(m.gifs.frames) > 0 && m.gifMoves() {
		m.gifs.frame = (m.gifs.frame + 1) % len(m.gifs.frames)
	}
}

// placeGIF puts the ueberzugpp window of the selected GIF over its half-blocks,
// or takes it away. ueberzugpp plays the file by itself. Update calls it after
// every message, as any of them can move the text under the window.
func (m *Model) placeGIF() tea.Cmd {
	if !m.gifWindow() {
		return nil
	}

	path, x, y, key, ok := m.gifPlace()
	if !ok || !m.overlay.ShowGIF(path, x, y, key.cols, key.rows) {
		m.overlay.RemoveGIF()
		m.gifs.window, m.gifs.covered = gifKey{}, false

		return nil
	}
	if m.gifs.window == key && (!m.gifs.covered || m.overlay.GIFShown()) {
		return nil
	}
	m.gifs.window, m.gifs.covered = key, false // the half-blocks are back until it is there

	return tickGIFCover(key)
}

func tickGIFCover(key gifKey) tea.Cmd {
	return tea.Tick(gifCoverDelay, func(time.Time) tea.Msg { return gifCoveredMsg{key} })
}

// coverGIF takes the half-blocks away when the window is over them, or looks
// again later: the window can wait, or fail to open.
func (m *Model) coverGIF(key gifKey) tea.Cmd {
	if m.gifs.window != key || m.gifs.covered {
		return nil
	}

	m.gifs.covered = m.overlay.GIFShown()
	if m.gifs.covered {
		return nil
	}

	return tickGIFCover(key)
}

// gifPlace is where on the screen the GIF of the selected comment is. ok is
// false when there is none, or when a part of it is scrolled out of the pane:
// a window cannot be cut.
func (m *Model) gifPlace() (path string, x, y int, key gifKey, ok bool) {
	c := &m.comments
	if !m.showComments || m.blurred || m.menuOpen() || m.splitAnimating() || m.animations != animFull ||
		m.width < minWidth || m.height < minHeight || c.selectedID() == "" {
		return
	}

	comment := c.comment(c.cursor)
	if comment.GIF.URL == "" {
		return
	}

	// The last draw can be older than this message, so the lines are laid out
	// again.
	width, _ := m.paneWidths()
	m.renderComments(width, m.bodyHeight())

	key = m.gifKeyOf(comment, c.textWidth(c.cursor, c.width))
	still := m.gifs.still(key)
	if still == nil || len(still.lines) == 0 || c.gifLine < 0 || c.gifLine+key.rows > c.room {
		return
	}

	x = m.margin + paneBorder + panePadding + c.indentWidth(c.cursor)
	y = headerLines + paneBorder + commentsHeadLines + c.gifLine

	return still.path, x, y, key, true
}

// closeGIFs forgets the pictures, here and in the terminal.
func (m *Model) closeGIFs() {
	m.gifs = commentGIFs{epoch: m.gifs.epoch + 1, ticking: m.gifs.ticking}
	if m.kitty != nil {
		m.kitty.DeleteGIFs()
	}
}

// indentLines puts indent before each line of a picture.
func indentLines(indent string, lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimRight(indent+line, " ")
	}

	return out
}
