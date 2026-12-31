package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// The comments of a video take the place of the preview while they are open.
// Comments are read a page at a time, when the end of the list is near, and the
// replies of a comment come after it and are folded until they are opened.

// thread is a top comment and its replies.
type thread struct {
	youtube.Comment
	replies []youtube.Comment // each after what it answers, see arrangeReplies
	levels  []int             // how deep each reply is, from 1
	reading bool              // its next replies are being read
}

// commentRow is a comment on screen: the thread it is in, and which reply it
// is, or -1 for the top comment itself.
type commentRow struct{ thread, reply int }

// commentsView is the comments of one video.
type commentsView struct {
	id, title string
	threads   []thread
	wanted    int  // the top comments asked for so far
	loading   bool // a read of top comments is running
	done      bool // the last read had fewer than asked: there are no more
	err       string

	repliesBusy   bool // a read of replies is running
	repliesFor    int  // for how many top comments replies were read, or are being read
	repliesFailed bool
	repliesAgain  bool // more threads were opened while it ran

	unfolded map[string]bool // threads whose replies are shown, by comment ID
	cursor   commentRow
	top      commentRow // the first comment on screen

	// A comment taller than the pane is read by scrolling inside it: skip is
	// how many of its lines are above the pane, and skipFor is its row.
	skip    int
	skipFor commentRow
	// find is the text typed with /: only the comments that have it are listed.
	// finding is set while it is being typed.
	find    string
	finding bool
	// width and room are the size of the last draw, which scrolling needs.
	width, room int
	more        bool // the comment under the cursor goes on below the pane
	// lineRows is the comment that each line of the last draw belongs to, so a
	// click on a line finds its comment.
	lineRows []commentRow

	// gifLine is the line of the last draw where the GIF of the comment under
	// the cursor starts, or less than 0. gifAt is the same inside the comment.
	gifLine, gifAt int
	// picture draws the GIF of a comment. It is nil until the first draw.
	picture func(youtube.Comment, int) []string
}

// commentsMsg is the answer of a read of top comments.
type commentsMsg struct {
	id     string
	wanted int
	items  []youtube.Comment
	err    error
}

// repliesMsg is the answer of a read of replies.
type repliesMsg struct {
	id      string
	parents int
	replies map[string][]youtube.Comment
	err     error

	// thread is the one comment whose replies were read, or "" for the first
	// parents comments. rest reports whether it has more, and more is the same
	// for each of the first comments.
	thread string
	rest   bool
	more   map[string]bool
}

// menuOpen reports whether a menu covers the preview, which draws on top of
// the terminal and must not be shown then. The comments do not: they are in the
// place of the results.
func (m *Model) menuOpen() bool {
	return m.showHelp || m.showFilters || m.showQuality || m.showFormats || m.showDownloads
}

// rows lists the comments that are on screen: every top comment, and the
// replies of the threads that are open.
func (c *commentsView) rows() []commentRow {
	var rows []commentRow
	for i, t := range c.threads {
		if c.find != "" { // the comments that match, with their replies read so far
			if c.matches(t.Comment) {
				rows = append(rows, commentRow{i, -1})
			}
			for j, reply := range t.replies {
				if c.matches(reply) {
					rows = append(rows, commentRow{i, j})
				}
			}

			continue
		}

		rows = append(rows, commentRow{i, -1})
		if c.unfolded[t.ID] {
			for j := range t.replies {
				rows = append(rows, commentRow{i, j})
			}
		}
	}

	return rows
}

// matches reports whether the author or the text of cm has the text of find,
// without regard to case.
func (c *commentsView) matches(cm youtube.Comment) bool {
	return strings.Contains(strings.ToLower(cm.Author+" "+cm.Text), strings.ToLower(c.find))
}

func (c *commentsView) comment(r commentRow) youtube.Comment {
	if r.reply < 0 {
		return c.threads[r.thread].Comment
	}

	return c.threads[r.thread].replies[r.reply]
}

func indexOf(rows []commentRow, r commentRow) int {
	for i, row := range rows {
		if row == r {
			return i
		}
	}

	return -1
}

// openComments shows the comments of the selected video in place of the
// list, beside the preview. They are read once per video, so opening them again is instant.
func (m *Model) openComments() tea.Cmd {
	v, ok := m.selectedVideo()
	switch {
	case !ok:
		m.status = "No result selected"
		return nil
	case v.IsPlaylist() || v.IsChannel() || !v.HasVideoID():
		m.status = "Only videos have comments" + noteMark + "Enter opens a playlist or a channel"
		return nil
	case m.width < minWidth:
		return nil
	}

	m.showComments = true
	m.focus = resultsPane
	if m.comments.id == v.ID && (len(m.comments.threads) > 0 || m.comments.loading) {
		return nil
	}

	m.comments = commentsView{id: v.ID, title: displayTitle(v), wanted: youtube.CommentPage, loading: true, unfolded: map[string]bool{}, cursor: commentRow{0, -1}}

	return m.readComments(youtube.CommentPage)
}

func (m *Model) readComments(parents int) tea.Cmd {
	ctx, id, loc := m.ctx, m.comments.id, m.locale()

	return func() tea.Msg {
		items, err := youtube.FetchComments(ctx, id, loc, parents)
		return commentsMsg{id: id, wanted: parents, items: items, err: err}
	}
}

func (m *Model) readReplies(parents int) tea.Cmd {
	m.comments.repliesBusy, m.comments.repliesFor = true, parents
	ctx, id, loc := m.ctx, m.comments.id, m.locale()

	return func() tea.Msg {
		replies, more, err := youtube.FetchReplies(ctx, id, loc, parents)
		return repliesMsg{id: id, parents: parents, replies: replies, more: more, err: err}
	}
}

// moreReplies reads the replies of the comments that have not got theirs, up
// to the limit, one read at a time.
//
// The website says how many replies a comment has, and they are read when they
// are opened. Only yt-dlp, which reads them slowly, is asked ahead of time.
func (m *Model) moreReplies() tea.Cmd {
	c := &m.comments
	for _, t := range c.threads {
		if t.ReplyCount > 0 {
			return nil
		}
	}
	if want := min(len(c.threads), youtube.MaxReplyThreads); !c.repliesBusy && !c.repliesFailed && c.repliesFor < want {
		return m.readReplies(want)
	}

	return nil
}

// applyComments adds the top comments that came, and goes on to their replies.
// An answer for another video, which was asked for before, is dropped.
func (m *Model) applyComments(msg commentsMsg) tea.Cmd {
	c := &m.comments
	if msg.id != c.id {
		return nil
	}

	c.loading = false
	if msg.err != nil {
		if !errors.Is(msg.err, context.Canceled) {
			c.err = clean(msg.err.Error())
		}

		return nil
	}

	c.err = ""
	known := map[string]bool{}
	for _, t := range c.threads {
		known[t.ID] = true
	}
	for _, item := range msg.items {
		if !known[item.ID] {
			c.threads = append(c.threads, thread{Comment: item})
		}
	}
	c.done = len(msg.items) < msg.wanted

	return m.moreReplies()
}

// applyReplies puts the replies that came under their comments.
func (m *Model) applyReplies(msg repliesMsg) tea.Cmd {
	c := &m.comments
	if msg.id != c.id {
		return nil
	}

	if msg.thread != "" {
		m.applyThread(msg)
		return nil
	}

	again := c.repliesAgain && msg.err == nil
	c.repliesBusy, c.repliesAgain = false, false
	c.repliesFailed = msg.err != nil && !errors.Is(msg.err, context.Canceled)

	selected := c.selectedID()
	for i := range c.threads {
		t := &c.threads[i]
		replies, ok := msg.replies[t.ID]
		if !ok || len(replies) < len(t.replies) { // more of them were read meanwhile
			continue
		}

		t.setReplies(replies)
		if t.ReplyCount > 0 { // yt-dlp does not know it
			t.countReplies(msg.more[t.ID])
		}
	}
	c.selectReply(selected)

	if again {
		return m.readReplies(min(len(c.threads), youtube.MaxReplyThreads))
	}
	if m.foldUnread() && !errors.Is(msg.err, context.Canceled) {
		m.status = "Could not read all the replies" + noteMark + "try again"
	}
	if msg.err != nil {
		return nil
	}

	return m.moreReplies()
}

// foldUnread closes the threads that were opened but got no replies, as nothing
// reads them any more. It reports whether there were any.
func (m *Model) foldUnread() bool {
	c := &m.comments
	found := false
	for _, t := range c.threads {
		if c.unfolded[t.ID] && len(t.replies) == 0 && !t.reading {
			delete(c.unfolded, t.ID)
			found = true
		}
	}

	return found
}

// countReplies corrects the number of replies after a read. The number of
// YouTube also counts replies that it hides, and it can be missing.
func (t *thread) countReplies(rest bool) {
	if rest {
		t.ReplyCount = max(t.ReplyCount, len(t.replies)+1)
	} else {
		t.ReplyCount = len(t.replies)
	}
}

// setReplies puts the replies of a thread in the order of the conversation.
func (t *thread) setReplies(replies []youtube.Comment) {
	t.replies, t.levels = arrangeReplies(t.Comment, replies)
}

// selectReply keeps the cursor on the reply with this ID, which can have
// another place after more replies came.
func (c *commentsView) selectReply(id string) {
	if c.cursor.reply < 0 || c.cursor.thread >= len(c.threads) {
		return
	}
	for i, reply := range c.threads[c.cursor.thread].replies {
		if reply.ID == id {
			if c.skipFor == c.cursor {
				c.skipFor.reply = i
			}
			c.cursor.reply = i
		}
	}
}

// readThread reads the next replies of a thread.
func (m *Model) readThread(at int) tea.Cmd {
	t := &m.comments.threads[at]
	if t.reading {
		return nil
	}
	t.reading = true
	ctx, id, comment, loc := m.ctx, m.comments.id, t.ID, m.locale()

	return func() tea.Msg {
		replies, rest, err := youtube.FetchThreadReplies(ctx, id, comment, loc)
		return repliesMsg{id: id, thread: comment, replies: map[string][]youtube.Comment{comment: replies}, rest: rest, err: err}
	}
}

// applyThread puts the replies that readThread read in their thread.
func (m *Model) applyThread(msg repliesMsg) {
	c := &m.comments
	for i := range c.threads {
		t := &c.threads[i]
		if t.ID != msg.thread {
			continue
		}

		t.reading = false
		if msg.err != nil {
			if len(t.replies) == 0 {
				delete(c.unfolded, t.ID)
			}
			if !errors.Is(msg.err, context.Canceled) {
				m.status = "Could not read the replies" + noteMark + "try again"
			}

			return
		}

		selected := c.selectedID()
		t.setReplies(msg.replies[t.ID])
		if c.cursor.thread == i {
			c.selectReply(selected)
		}

		t.countReplies(msg.rest)
	}
}

// moreComments reads the next page when the cursor is near the end of what was
// read, which is how all the comments can be reached without reading them at
// once.
func (m *Model) moreComments() tea.Cmd {
	c := &m.comments
	if c.loading || c.done || c.err != "" || len(c.threads) == 0 {
		return nil // after an error the user asks again, with r
	}

	rows := c.rows()
	if indexOf(rows, c.cursor) < len(rows)-3 {
		return nil
	}

	c.loading = true
	c.err = ""
	c.wanted += youtube.CommentPage

	return m.readComments(c.wanted)
}

// handleCommentsKey moves through the comments, folds and opens them, or
// closes them.
func (m *Model) handleCommentsKey(msg tea.KeyMsg) tea.Cmd {
	c := &m.comments
	if c.finding {
		return m.handleCommentsFind(msg)
	}

	rows := c.rows()
	at := max(indexOf(rows, c.cursor), 0)
	page := max(1, m.commentsRows()/2)

	if c.skipFor != c.cursor {
		c.skip = 0 // another comment was reached: it is read from its start
	}

	move := func(to int) {
		if len(rows) > 0 {
			c.cursor = rows[min(max(to, 0), len(rows)-1)]
		}
	}

	key := msg.String()
	switch key {
	case "esc":
		if c.find != "" { // the first Esc shows all the comments again
			c.find = ""

			return nil
		}

		fallthrough
	case "q", "C", "shift+c":
		c.find = ""
		m.showComments = false
		m.focus = resultsPane

		return nil
	case "left":
		return m.resizePanes(-shareStep)
	case "right":
		return m.resizePanes(shareStep)
	case "=":
		return m.resetPanes()
	case "/":
		if m.focus == resultsPane {
			c.finding = true
		}

		return nil
	case "h", "l", "tab":
		if m.width >= wideWidth { // two panes: switch between them
			m.focus = map[paneFocus]paneFocus{resultsPane: previewPane, previewPane: resultsPane}[m.focus]
		}

		return nil
	}

	// Counts and the link keys (16o, 3y) act on the description, and nothing in
	// the comments uses them. A bare 0 would jump the list, which the comments
	// must not allow.
	isDigit := len(key) == 1 && key[0] >= '0' && key[0] <= '9'
	if key == "o" || key == "y" || isDigit && (key != "0" || m.countPrefix != "" || m.focus == previewPane) {
		return m.handleKey(msg)
	}

	if !(m.focus == previewPane && previewScrollKeys[key]) {
		m.countPrefix = "" // a count only lives until the next command
	}

	// These do not change the list or the selection, so they work whichever
	// pane has the focus.
	if commentsPassKeys[key] {
		return m.handleKey(msg)
	}

	// With the preview focused, only the keys that scroll it work.
	if m.focus == previewPane {
		if previewScrollKeys[key] {
			return m.handleKey(msg)
		}

		return nil
	}

	switch key {
	case "j", "down", "ctrl+n":
		if !c.scrollWithin(1) {
			move(at + 1)
		}
	case "k", "up", "ctrl+p":
		if !c.scrollWithin(-1) {
			move(at - 1)
		}
	case "ctrl+d", "pgdown":
		move(at + page)
	case "ctrl+u", "pgup":
		move(at - page)
	case "g", "home":
		move(0)
	case "G", "end":
		move(len(rows) - 1)
	case "enter", " ":
		if cmd := m.toggleThread(); cmd != nil {
			return cmd
		}
	case "n":
		if len(c.threads) > 0 {
			if t := c.threads[c.cursor.thread]; c.unfolded[t.ID] && t.ReplyCount > len(t.replies) {
				return m.readThread(c.cursor.thread)
			}
		}
	case "e":
		return m.openThreads()
	case "E":
		clear(c.unfolded)
		c.cursor.reply = -1
	case "r":
		if c.err != "" && !c.loading {
			c.err, c.loading = "", true

			return m.readComments(c.wanted)
		}
	}

	return m.moreComments()
}

// toggleThread opens the replies of the thread under the cursor, or closes
// them when they are open.
func (m *Model) toggleThread() tea.Cmd {
	c := &m.comments
	if len(c.threads) == 0 {
		return nil
	}

	t := c.threads[c.cursor.thread]
	switch {
	case t.replyTotal() == 0:
		return nil
	case c.unfolded[t.ID]:
		m.foldThread()
	default:
		c.unfolded[t.ID] = true
		if len(t.replies) == 0 {
			return m.readThread(c.cursor.thread)
		}
	}

	return nil
}

// openThreads opens the replies of all the comments, and reads the ones that
// were not read yet.
func (m *Model) openThreads() tea.Cmd {
	c := &m.comments
	missing := false
	for i, t := range c.threads {
		if t.replyTotal() == 0 || i >= youtube.MaxReplyThreads && len(t.replies) == 0 {
			continue
		}
		c.unfolded[t.ID] = true
		missing = missing || len(t.replies) == 0
	}

	if !missing {
		return nil
	}
	if c.repliesBusy {
		c.repliesAgain = true
		return nil
	}

	return m.readReplies(min(len(c.threads), youtube.MaxReplyThreads))
}

// foldThread closes the replies of the thread under the cursor, and moves the
// cursor to its top comment, which stays.
func (m *Model) foldThread() {
	c := &m.comments
	if len(c.threads) == 0 {
		return
	}

	delete(c.unfolded, c.threads[c.cursor.thread].ID)
	c.cursor.reply = -1
}

// handleCommentsFind types the text that the comments are narrowed to. Enter
// keeps it, Esc drops it.
func (m *Model) handleCommentsFind(msg tea.KeyMsg) tea.Cmd {
	c := &m.comments

	switch msg.Type {
	case tea.KeyEnter:
		c.finding = false
	case tea.KeyEsc:
		c.find, c.finding = "", false
	case tea.KeyCtrlU:
		c.find = ""
	case tea.KeyBackspace:
		if runes := []rune(c.find); len(runes) > 0 {
			c.find = string(runes[:len(runes)-1])
		}
	case tea.KeyRunes, tea.KeySpace:
		if len([]rune(c.find)) < 100 {
			c.find += strings.ReplaceAll(string(msg.Runes), "\n", " ")
		}
	}

	// The cursor must be on a comment that shows. More comments are read only
	// when moving near the end, so typing does not read pages for each key.
	if rows := c.rows(); len(rows) > 0 && indexOf(rows, c.cursor) < 0 {
		c.cursor, c.skip = rows[0], 0
	}

	return nil
}

// scrollWithin scrolls the comment under the cursor by delta lines when it is
// taller than the pane and has more to show that way. It reports whether it
// did, and if not, the key moves to the next or previous comment.
func (c *commentsView) scrollWithin(delta int) bool {
	if len(c.threads) == 0 || c.room <= 0 {
		return false
	}

	height := len(c.commentBlock(c.cursor, c.width))
	next := c.offset() + delta
	if next < 0 || next > max(0, height-c.room) {
		return false
	}

	c.skip, c.skipFor = next, c.cursor

	return true
}

// offset is how far the comment under the cursor is scrolled.
func (c *commentsView) offset() int {
	if c.skipFor != c.cursor {
		return 0
	}

	return c.skip
}

// commentsRows is how many rows of text the comments pane has.
func (m *Model) commentsRows() int {
	return max(3, m.bodyHeight()-3)
}

// maxCommentWidth is the longest line of a comment. Longer ones are hard to
// read: the eye loses the start of the next line.
const maxCommentWidth = 88

// guides are the lines on the left of a reply, one for each level. Each level
// has its own colour, so it is easy to see which replies belong together.
func guides(level int) string {
	styles := []lipgloss.Style{searchStyle, savedStyle, shortBadgeStyle}

	var b strings.Builder
	for i := range min(level, maxReplyLevel) {
		b.WriteString(styles[i%len(styles)].Render("│") + " ")
	}

	return b.String()
}

// textWidth is the room for the text of a comment in a pane of width columns:
// what is left beside the mark of the cursor and the guides.
func (c *commentsView) textWidth(r commentRow, width int) int {
	return max(8, min(width-c.indentWidth(r), maxCommentWidth))
}

// indentWidth is the room of the mark of the cursor and the guides.
func (c *commentsView) indentWidth(r commentRow) int {
	if r.reply < 0 || c.find != "" {
		return 2
	}

	return 2 + 2*min(c.threads[r.thread].level(r.reply), maxReplyLevel)
}

// commentsHeadLines is how many lines are above the comments: the title, the
// count and a blank line.
const commentsHeadLines = 3

// commentBlock draws a comment: a line about it, its text and its GIF, and a
// gap when it ends a thread. Comments come from anyone, so everything is
// cleaned of what a terminal would act on.
func (c *commentsView) commentBlock(r commentRow, width int) []string {
	t := c.threads[r.thread]
	comment := c.comment(r)
	selected := r == c.cursor

	// A bar marks all the lines of the comment under the cursor.
	mark := "  "
	if selected {
		mark = selectedTitleStyle.Render("▌") + " "
	}

	// A search lists matches without what is around them, so there is no tree.
	level := 0
	if r.reply >= 0 && c.find == "" {
		level = t.level(r.reply)
	}
	indent := mark + guides(level)
	width = c.textWidth(r, width)

	var lines []string
	if level > 0 {
		// The gap above a reply has the guides that go on through it.
		above := 1
		if r.reply > 0 {
			above = min(level, t.level(r.reply-1))
		}
		lines = append(lines, strings.TrimRight("  "+guides(above), " "))
	}

	lines = append(lines, indent+strings.Join(commentHead(t, comment, r, level, selected), metaStyle.Render(" · ")))
	if comment.Text != "" {
		for _, line := range wrapDescription(comment.Text, width) {
			lines = append(lines, strings.TrimRight(indent+descriptionStyle.Render(line), " "))
		}
	}

	if selected {
		c.gifAt = len(lines)
	}
	if c.picture != nil {
		lines = append(lines, indentLines(indent, c.picture(comment, width))...)
	}
	if comment.Text == "" && comment.GIF.URL == "" {
		lines = append(lines, indent+metaStyle.Render("[no text: maybe a GIF]"))
	}

	open := c.unfolded[t.ID] && c.find == ""
	if r.reply < 0 && t.replyTotal() > 0 {
		lines = append(lines, indent+searchStyle.Render(replyLabel(t, open)))
	}

	last := r.reply == len(t.replies)-1 // also a comment without replies
	if open && last && len(t.replies) > 0 && t.ReplyCount > len(t.replies) {
		more := fmt.Sprintf("n loads more · %d of %d read", len(t.replies), t.ReplyCount)
		if t.reading {
			more = "loading more replies..."
		}
		lines = append(lines, "  "+strings.TrimRight(guides(1), " "), "  "+guides(1)+metaStyle.Render(more))
	}

	if c.find != "" || last || r.reply < 0 && !open { // the end of a thread
		lines = append(lines, "")
	}

	return lines
}

// commentHead are the facts in the first line of a comment.
func commentHead(t thread, comment youtube.Comment, r commentRow, level int, selected bool) []string {
	author, badge := clean(comment.Author), ""
	if comment.Verified {
		badge = " " + metaStyle.Render(media.Video{ChannelVerified: true}.ChannelBadge())
	}
	switch {
	case comment.Uploader:
		author = searchStyle.Bold(true).Render(author) + badge + metaStyle.Render(" (creator)")
	case selected:
		author = selectedTitleStyle.Bold(true).Render(author) + badge
	default:
		author = playlistBadgeStyle.Render(author) + badge
	}

	// Where the tree does not show who is answered, the name does.
	if r.reply >= 0 && (level == 0 || level > maxReplyLevel) {
		if name := clean(t.answers(comment)); name != "" {
			author += metaStyle.Render(" replying to " + name)
		}
	}

	head := []string{author}
	if comment.When != "" {
		head = append(head, metaStyle.Render(clean(comment.When)))
	}
	if comment.Likes > 0 {
		head = append(head, likesStyle(comment.Likes).Render("♥ "+media.CompactCount(comment.Likes)))
	}
	if comment.Pinned {
		head = append(head, searchStyle.Render("pinned"))
	}

	return head
}

// replyLabel is the line under a comment that has replies.
func replyLabel(t thread, open bool) string {
	n := t.replyTotal()
	label := strconv.Itoa(n) + " " + pluralWord(n, "reply", "replies")

	switch {
	case !open:
		return "▸ " + label
	case len(t.replies) == 0:
		return "▾ " + label + " · loading..."
	}

	return "▾ " + label
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// renderComments draws the comments in the area of the preview.
func (m *Model) renderComments(width, height int) string {
	c := &m.comments
	c.picture = m.gifLines
	width = max(12, width)

	info := []string{fmt.Sprintf("%d comments", len(c.threads))}
	switch {
	case c.err != "":
		info = []string{errorStyle.Render(truncate(c.err, max(4, width-12))) + metaStyle.Render(" · r retries")}
	case c.loading:
		info = append(info, "loading...")
	case c.done:
		info = append(info, "all loaded")
	}
	if c.repliesBusy {
		info = append(info, "loading replies...")
	}
	if c.find != "" {
		n := len(c.rows())
		info[0] = fmt.Sprintf("%d %s", n, pluralWord(n, "match", "matches"))
	}

	lines := []string{
		panelTitleStyle.Render("COMMENTS") + metaStyle.Render(" · "+truncate(c.title, max(4, width-12))),
		metaStyle.Render(truncate(strings.Join(info, " · "), width)),
		"",
	}

	room := max(1, height-len(lines)-1)
	rows := c.rows()
	switch {
	case len(c.threads) == 0 && c.loading:
		lines = append(lines, "", metaStyle.Render("Loading comments..."))
	case len(c.threads) == 0 && c.err == "":
		lines = append(lines, "", metaStyle.Render("No comments: there are none, or the video has them turned off."))
	case len(rows) > 0:
		if indexOf(rows, c.cursor) < 0 {
			c.cursor = rows[0]
		}
		lines = append(lines, c.visibleLines(rows, width, room)...)
		if c.more { // known only after the draw
			lines[1] = metaStyle.Render(truncate(strings.Join(append(info, "j loads more"), " · "), width))
		}
	}

	// A line wider than the pane would wrap, and the extra rows push the top of
	// the screen out of the terminal.
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "~")
	}

	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}

	hint := "j/k move · Enter replies · e/E all replies · / find · Esc close"
	switch {
	case c.finding:
		hint = "/" + c.find + "▏ · Enter keep · Esc clear"
	case c.find != "":
		hint = "find: " + c.find + " · / edit · Esc show all"
	}

	return strings.Join(append(lines, helpStyle.Render(truncate(hint, width))), "\n")
}

// visibleLines are the comments from the first one on screen, which moves down
// just enough to keep the cursor in view.
func (c *commentsView) visibleLines(rows []commentRow, width, room int) []string {
	cursor := indexOf(rows, c.cursor)
	top := indexOf(rows, c.top)
	if top < 0 || top > cursor {
		top = cursor
	}

	blocks := map[int][]string{}
	block := func(i int) []string {
		if _, ok := blocks[i]; !ok {
			blocks[i] = c.commentBlock(rows[i], width)
		}

		return blocks[i]
	}

	for top < cursor {
		total := 0
		for i := top; i <= cursor; i++ {
			total += len(block(i))
		}
		if total <= room {
			break
		}
		top++
	}
	c.top = rows[top]
	c.width, c.room = width, room

	// Only a comment taller than the pane is scrolled, and it is alone then.
	skip := 0
	if len(block(cursor)) > room {
		skip = min(c.offset(), len(block(cursor))-room)
	}
	c.more = len(block(cursor))-skip > room

	var lines []string
	c.lineRows = c.lineRows[:0]
	for i := top; i < len(rows) && len(lines) < room; i++ {
		shown := block(i)
		if i == cursor {
			c.gifLine = len(lines) + c.gifAt - skip
			shown = shown[skip:]
		}
		lines = append(lines, shown...)
		for range shown {
			c.lineRows = append(c.lineRows, rows[i])
		}
	}

	c.lineRows = c.lineRows[:min(len(c.lineRows), room)]

	return lines[:min(len(lines), room)]
}

// commentsPassKeys are the commands that still work while the comments are
// open. The comments own the keyboard so that nothing changes the list under
// them: a search, a filter, a mark, an undo or opening a channel would. These
// only change how ytwatch looks or acts, or act on the video whose comments
// are open, and leave the list as it is: theme, mouse, audio only, quality, the
// downloads and the help, the keys of the audio player, downloading, saving for later, following the channel,
// the transcript and playing from the start.
var commentsPassKeys = map[string]bool{
	"t": true, "m": true, "a": true, "Q": true, "shift+q": true, "D": true, "shift+d": true, "?": true,
	"d": true, "w": true, "S": true, "T": true, "Y": true, "s": true, "p": true,
}

// previewScrollKeys are the keys that still work while the comments are open
// and the preview has the focus: they only scroll the preview.
var previewScrollKeys = map[string]bool{
	"j": true, "k": true, "up": true, "down": true, "ctrl+n": true, "ctrl+p": true,
	"pgup": true, "pgdown": true, "ctrl+u": true, "ctrl+d": true, "ctrl+f": true, "ctrl+b": true,
	"G": true, "end": true, "home": true, "g": true, // gg

}
