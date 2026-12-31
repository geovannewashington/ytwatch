package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/preview"
	"github.com/geovannewashington/ytwatch/internal/resume"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func commentsModel(t *testing.T) *Model {
	t.Helper()
	m := New("test")
	m.width, m.height = 140, 40
	// A test must never open a real browser.
	m.openURL = func(string, config.Config) error { return nil }
	m.items = []media.Video{{ID: "video0001", Title: "Result One"}, {ID: "video0002", Title: "Result Two"}}
	m.handleKey(runeKey('C'))
	m.applyComments(commentsMsg{id: "video0001", wanted: youtube.CommentPage, items: []youtube.Comment{
		{ID: "c1", Author: "@fan", Text: "First!\nSecond line", When: "2 days ago", Likes: 1500, Pinned: true, Parent: "root"},
		{ID: "c2", Author: "@maker", Text: "Thanks", Uploader: true, Verified: true, Parent: "root"},
	}})

	return m
}

func TestCommentsTakeThePlaceOfTheListAndEscBringsItBack(t *testing.T) {
	m := New("test")
	m.width, m.height = 140, 40
	m.items = []media.Video{{ID: "video0001", Title: "Result One"}}

	if cmd := m.handleKey(runeKey('C')); cmd == nil || !m.showComments || !m.comments.loading {
		t.Fatalf("C should start reading the comments: open = %v, %+v", m.showComments, m.comments)
	}
	out := m.View()
	if !strings.Contains(out, "COMMENTS") || !strings.Contains(out, "Loading comments...") || !strings.Contains(out, "PREVIEW") || !strings.Contains(out, "DESCRIPTION") {
		t.Errorf("the comments replace the list and the preview stays:\n%s", out)
	}

	m = commentsModel(t)
	out = m.View()
	for _, want := range []string{"Result One", "@fan", "2 days ago", "♥ 1.5K", "pinned", "First!", "Second line", "(creator)", "2 comments", "@maker \uf058"} {
		if !strings.Contains(out, want) {
			t.Errorf("comments are missing %q:\n%s", want, out)
		}
	}

	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showComments || !strings.Contains(m.View(), "PREVIEW") {
		t.Fatal("Esc should close the comments and bring the preview back")
	}
	if cmd := m.handleKey(runeKey('C')); cmd != nil || !m.showComments || len(m.comments.threads) != 2 {
		t.Error("opening them again should show what was read, without reading again")
	}
}

func TestRepliesAreFoldedUntilTheyAreOpened(t *testing.T) {
	m := commentsModel(t)
	cmd := m.applyReplies(repliesMsg{id: "video0001", parents: 2, replies: map[string][]youtube.Comment{
		"c1": {{ID: "c1.1", Author: "@r1", Text: "reply one", Parent: "c1"}, {ID: "c1.2", Author: "@r2", Text: "reply two", Parent: "c1"}},
	}})
	if cmd != nil {
		t.Error("replies were read for every comment, so nothing more is asked")
	}

	out := m.View()
	if !strings.Contains(out, "▸ 2 replies") || strings.Contains(out, "reply one") {
		t.Fatalf("replies are folded at first:\n%s", out)
	}

	m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter})
	out = m.View()
	if !strings.Contains(out, "▾ 2 replies") || !strings.Contains(out, "reply one") || !strings.Contains(out, "reply two") {
		t.Fatalf("Enter opens the replies:\n%s", out)
	}

	// j moves into the replies, and Enter there folds the thread and returns to its top.
	m.commentsKey(runeKey('j'))
	if m.comments.cursor != (commentRow{0, 0}) {
		t.Fatalf("cursor = %+v, want the first reply", m.comments.cursor)
	}
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.comments.cursor != (commentRow{0, -1}) || strings.Contains(m.View(), "reply one") {
		t.Fatalf("Enter folds the thread: cursor = %+v", m.comments.cursor)
	}

	// e opens every thread and E closes them all.
	m.commentsKey(runeKey('e'))
	if !strings.Contains(m.View(), "reply two") {
		t.Error("e opens all threads")
	}
	m.commentsKey(runeKey('E'))
	if strings.Contains(m.View(), "reply two") {
		t.Error("E folds all threads")
	}

	// A comment without replies has nothing to open.
	m.commentsKey(runeKey('j'))
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.comments.unfolded) != 0 {
		t.Errorf("unfolded = %v", m.comments.unfolded)
	}
}

func TestMoreCommentsAreReadWhenTheEndIsNear(t *testing.T) {
	m := commentsModel(t)
	m.comments.done = false

	// Two comments are loaded and the cursor is on the first: near the end.
	if cmd := m.commentsKey(runeKey('j')); cmd == nil || !m.comments.loading || m.comments.wanted != 2*youtube.CommentPage {
		t.Fatalf("the next page should be asked for: loading = %v, wanted = %d", m.comments.loading, m.comments.wanted)
	}
	// While it is read, no second read starts.
	if cmd := m.commentsKey(runeKey('k')); cmd != nil {
		t.Error("only one page is read at a time")
	}

	// The page comes: new comments are added after the ones shown, in place.
	items := []youtube.Comment{{ID: "c1", Parent: "root"}, {ID: "c2", Parent: "root"}}
	for i := 3; i <= 40; i++ {
		items = append(items, youtube.Comment{ID: fmt.Sprintf("c%d", i), Author: "@x", Text: "more", Parent: "root"})
	}
	m.applyComments(commentsMsg{id: "video0001", wanted: 2 * youtube.CommentPage, items: items})
	if len(m.comments.threads) != 40 || m.comments.threads[0].ID != "c1" || m.comments.loading || m.comments.done {
		t.Errorf("threads = %d, loading = %v, done = %v", len(m.comments.threads), m.comments.loading, m.comments.done)
	}

	// A page with fewer than asked is the last.
	m.comments.wanted = 3 * youtube.CommentPage
	m.applyComments(commentsMsg{id: "video0001", wanted: 3 * youtube.CommentPage, items: items})
	if !m.comments.done {
		t.Error("fewer comments than asked mean there are no more")
	}
}

func TestCommentsAreNotForPlaylistsOrChannels(t *testing.T) {
	m := New("test")
	m.items = []media.Video{{ID: "PLplaylist0001", Title: "List", URL: "https://www.youtube.com/playlist?list=PLplaylist0001"}}
	if cmd := m.handleKey(runeKey('C')); cmd != nil || m.showComments || !strings.Contains(m.status, "videos") {
		t.Errorf("status = %q, open = %v", m.status, m.showComments)
	}
}

func TestACommentCannotSendTerminalCommands(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads = []thread{{Comment: youtube.Comment{
		ID: "c9", Author: "\x1b[2Jevil", Text: "hello \x1b]0;pwned\x07 \x1b[31mred\x1b[0m world", When: "\x1b[H1 day ago", Parent: "root",
	}}}
	m.comments.cursor = commentRow{0, -1}
	if out := m.View(); strings.ContainsRune(out, '\x1b') || strings.ContainsRune(out, '\x07') {
		t.Errorf("an escape sequence of a comment reaches the terminal: %q", out)
	}
}

func TestAnAnswerForAnotherVideoIsIgnored(t *testing.T) {
	m := commentsModel(t)
	m.applyComments(commentsMsg{id: "video0002", items: []youtube.Comment{{ID: "x", Parent: "root"}}})
	if len(m.comments.threads) != 2 {
		t.Error("the answer for another video must be ignored")
	}
}

// commentsKey sends a key the way Update does and returns its command.
func (m *Model) commentsKey(msg tea.KeyMsg) tea.Cmd {
	_, cmd := m.Update(msg)

	return cmd
}

func TestTheCommentsAndThePreviewShareTheKeyboardByFocus(t *testing.T) {
	m := commentsModel(t)
	for _, key := range []rune{'i', 'f'} {
		m.commentsKey(runeKey(key))
		if m.showFilters || m.searchMode || !m.showComments {
			t.Fatalf("%q must not reach the list while comments are open", key)
		}
	}

	// l goes to the preview, where j scrolls it and the comments stay put.
	m.commentsKey(runeKey('l'))
	if m.focus != previewPane {
		t.Fatal("l should focus the preview")
	}
	before := m.comments.cursor
	m.commentsKey(runeKey('j'))
	m.commentsKey(runeKey('n')) // would move the selection in the list
	if m.comments.cursor != before || m.selectedID() != "video0001" {
		t.Error("only scrolling works while the preview is focused")
	}

	m.commentsKey(tea.KeyMsg{Type: tea.KeyTab})
	if m.focus != resultsPane {
		t.Error("Tab should switch back to the comments")
	}
	m.commentsKey(runeKey('l'))
	m.commentsKey(runeKey('h'))
	if m.focus != resultsPane {
		t.Error("h should focus the comments")
	}
}

func TestArrowsMoveTheBorderBetweenThePanes(t *testing.T) {
	m := New("test")
	m.width, m.height = 140, 40
	m.items = []media.Video{{ID: "video0001", Title: "Result One"}}

	results, preview := m.paneWidths()
	m.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	grown, shrunk := m.paneWidths()
	if grown <= results || shrunk >= preview {
		t.Fatalf("Right should widen the results: %d,%d -> %d,%d", results, preview, grown, shrunk)
	}
	if left, right, _, _ := m.previewGeometry(); left != grown+4 || right != shrunk {
		t.Errorf("the thumbnail must follow the border: %d,%d", left, right)
	}

	for range 30 {
		m.handleKey(tea.KeyMsg{Type: tea.KeyLeft})
	}
	if r, p := m.paneWidths(); r < 25 || p < minPreviewWidth || r+p > m.width-8 {
		t.Errorf("a pane got too small or too big: %d,%d", r, p)
	}
	for range 60 {
		m.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	}
	if r, p := m.paneWidths(); p < minPreviewWidth || r+p > m.width-8 {
		t.Errorf("the preview got too small: %d,%d", r, p)
	}

	// It works while reading comments, and does not change the focus.
	m = commentsModel(t)
	m.commentsKey(tea.KeyMsg{Type: tea.KeyLeft})
	if m.leftShare >= config.Default().UI.ResultsWidth || m.focus != resultsPane || !m.showComments {
		t.Errorf("share = %d, focus = %v", m.leftShare, m.focus)
	}

	// With one pane there is no border to move.
	m.width = 80
	m.leftShare = 0
	m.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	if m.leftShare != 0 {
		t.Error("a narrow terminal has no border to move")
	}
}

func TestTheConfigSetsTheWidthOfTheResults(t *testing.T) {
	cfg := config.Default()
	cfg.UI.ResultsWidth = 30
	m := New("test")
	m.width = 140
	before, _ := m.paneWidths()
	m.SetConfig(cfg)
	if after, _ := m.paneWidths(); after >= before {
		t.Errorf("results_width = 30 should narrow the results: %d -> %d", before, after)
	}
}

func TestStreamsAreLookedUpOnlyForVideosThatCanPlay(t *testing.T) {
	m := New("test")
	m.items = []media.Video{
		{ID: "video000001", Title: "Video"},
		{ID: "PLplaylist0001", Title: "List", URL: "https://www.youtube.com/playlist?list=PLplaylist0001"},
	}
	if m.prefetchStreams() == nil {
		t.Error("a video should be looked up")
	}
	m.selected = 1
	if m.prefetchStreams() != nil {
		t.Error("a playlist has no stream to look up")
	}
	m.selected = 0
	if m.prefetchStreams() == nil {
		t.Error("going back to a video looks it up again")
	}
	if m.prefetchStreams() != nil {
		t.Error("the same video is not looked up twice in a row")
	}
	m.quality = "720p"
	m.cfg.MPV.Prefetch = false
	if m.prefetchStreams() != nil {
		t.Error("prefetch = false turns it off")
	}
}

func TestAThumbnailIsNotDrawnOverAMenu(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no ueberzugpp: drawing a thumbnail fails with a status
	m := New("test")
	m.width, m.height = 140, 40
	m.output = preview.Output{Mode: preview.ModeUeberzug}
	m.items = []media.Video{{ID: "video0001", Title: "One"}}
	m.thumbnailPaths = map[string]string{"video0001": "/tmp/none.jpg"}

	m.showSelectedThumbnail()
	if !strings.Contains(m.status, "Thumbnails are off") {
		t.Fatalf("without a menu the thumbnail is drawn, status = %q", m.status)
	}

	m.status = ""
	m.showFilters = true // opened while the thumbnail was still loading
	m.showSelectedThumbnail()
	if m.status != "" {
		t.Error("a thumbnail must not be drawn over the filter menu")
	}

	// The comments sit in the place of the results, so the preview stays.
	m.showFilters, m.showComments = false, true
	m.showSelectedThumbnail()
	if !strings.Contains(m.status, "Thumbnails are off") {
		t.Error("the thumbnail stays while the comments are open")
	}
}

func TestLaunchSetsFiltersQualityAndModeAfterTheConfig(t *testing.T) {
	m := New("")
	m.SetConfig(config.Default())
	m.SetLaunch(Launch{Filters: youtube.Filters{Type: youtube.TypeLive}, Quality: "720P", Audio: true})
	if m.filters.Type != youtube.TypeLive || m.quality != "720p" || !m.audioOnly {
		t.Errorf("filters = %+v, quality = %q, audio = %v", m.filters, m.quality, m.audioOnly)
	}

	m.SetLaunch(Launch{})
	if m.quality != "720p" {
		t.Error("no quality on the command line keeps what is there")
	}
}

func TestPlayStartsTheFirstResultWhenTheListIsComplete(t *testing.T) {
	out := fakeMPV(t)
	m := New("")
	m.SetConfig(config.Default())
	m.SetLaunch(Launch{Play: true})
	m.items = []media.Video{
		{ID: "video000001", Title: "One", Detailed: true, URL: "https://www.youtube.com/watch?v=video000001"},
		{ID: "video000002", Title: "Two", Detailed: true, URL: "https://www.youtube.com/watch?v=video000002"},
	}
	m.selected = 1
	m.generation = 1

	_, cmd := m.Update(searchEventMsg{generation: 1, event: youtube.Event{Kind: youtube.EventSearchDone}})
	startMPV(t, m, cmd)
	if args := mpvArgs(t, out); !strings.Contains(args, "video000001") || strings.Contains(args, "video000002") || m.playFirst {
		t.Errorf("the first result should play, once:\n%s", args)
	}
}

func TestHistoryAtTheStartLeavesTheSearchLine(t *testing.T) {
	m, dir := newResumeModel(t)
	positionFile(t, dir, "midvideo001", 2160)
	m.SetResume(dir)
	m.searchMode = true // how ytwatch opens without a query
	m.query = ""
	m.SetLaunch(Launch{History: true})

	if cmd := m.Init(); cmd == nil || m.searchMode {
		t.Errorf("the list should have the keys, searchMode = %v", m.searchMode)
	}

	// With nothing to show the search line stays, so the user can type.
	empty, _ := newResumeModel(t)
	empty.searchMode, empty.query = true, ""
	empty.SetLaunch(Launch{History: true})
	empty.Init()
	if !empty.searchMode || empty.status == "" {
		t.Errorf("without a history the search line stays: %v, %q", empty.searchMode, empty.status)
	}
}

func TestVideosOfTheHistoryRespectTheFiltersOfTheSearch(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	entry := resume.Entry{Duration: 600, Uploaded: "20261201", CC: true}
	short := resume.Entry{Duration: 30, Short: true, Uploaded: "20261203"}
	unknown := resume.Entry{Duration: 600} // played before the day was kept

	for name, tc := range map[string]struct {
		filters youtube.Filters
		entry   resume.Entry
		want    bool
	}{
		"no filters":                 {youtube.Filters{}, unknown, true},
		"videos":                     {youtube.Filters{Type: youtube.TypeVideos}, entry, true},
		"videos exclude a short":     {youtube.Filters{Type: youtube.TypeVideos}, short, false},
		"shorts":                     {youtube.Filters{Type: youtube.TypeShorts}, short, true},
		"shorts exclude a video":     {youtube.Filters{Type: youtube.TypeShorts}, entry, false},
		"live is never a played one": {youtube.Filters{Type: youtube.TypeLive}, entry, false},
		"channels":                   {youtube.Filters{Type: youtube.TypeChannels}, entry, false},
		"medium length":              {youtube.Filters{Duration: 2}, entry, true},
		"under 4 minutes":            {youtube.Filters{Duration: 1}, entry, false},
		"over 20 minutes":            {youtube.Filters{Duration: 3}, entry, false},
		"length not known":           {youtube.Filters{Duration: 2}, resume.Entry{}, false},
		"this week":                  {youtube.Filters{Date: 2}, entry, true},
		"today":                      {youtube.Filters{Date: 1}, entry, false},
		"a day that is not known":    {youtube.Filters{Date: 4}, unknown, false},
		"this year":                  {youtube.Filters{Date: 4}, entry, true},
		"creative commons":           {youtube.Filters{License: 1}, entry, true},
		"not creative commons":       {youtube.Filters{License: 1}, unknown, false},
		"all of them":                {youtube.Filters{Type: youtube.TypeVideos, Duration: 2, Date: 2, License: 1}, entry, true},
	} {
		if got := allowedByFilters(tc.filters, tc.entry, now); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestTheDayAndLicenseOfAPlayedVideoAreKept(t *testing.T) {
	m, _ := newResumeModel(t)
	v := media.Video{ID: "dated000001", Title: "Dated", Duration: 300, UploadDate: "20261130", License: "Creative Commons Attribution license (reuse allowed)"}
	m.recordMeta([]media.Video{v}, 100)
	got := m.meta[v.ID]
	if got.Uploaded != "20261130" || !got.CC {
		t.Fatalf("entry = %+v", got)
	}

	// The same video seen again without details keeps what was learned.
	v.UploadDate, v.License = "", ""
	m.recordMeta([]media.Video{v}, 200)
	if got := m.meta[v.ID]; got.Uploaded != "20261130" || !got.CC {
		t.Errorf("a result without details must not erase them: %+v", got)
	}
}

func TestALongCommentIsReadByScrollingInsideIt(t *testing.T) {
	m := New("test")
	m.width, m.height = 140, 20
	m.items = []media.Video{{ID: "video0001", Title: "Result One"}}
	m.handleKey(runeKey('C'))
	var long []string
	for i := 1; i <= 60; i++ {
		long = append(long, fmt.Sprintf("line-%02d", i))
	}
	m.applyComments(commentsMsg{id: "video0001", wanted: youtube.CommentPage, items: []youtube.Comment{
		{ID: "c1", Author: "@fan", Text: strings.Join(long, "\n"), Parent: "root"},
		{ID: "c2", Author: "@maker", Text: "Next comment", Parent: "root"},
	}})

	out := m.View()
	if !strings.Contains(out, "line-01") || strings.Contains(out, "line-60") || !strings.Contains(out, "j loads more") {
		t.Fatalf("the start shows, the end does not yet:\n%s", out)
	}

	for i := 0; i < 80 && m.comments.cursor.thread == 0; i++ {
		m.commentsKey(runeKey('j'))
		if m.comments.cursor.thread == 0 {
			m.View()
		}
	}
	// j must reach the last line before it moves to the next comment.
	m.comments.cursor = commentRow{0, -1}
	m.comments.skip, m.comments.skipFor = 0, commentRow{0, -1}
	for strings.Contains(m.View(), "j loads more") {
		m.commentsKey(runeKey('j'))
		if m.comments.cursor.thread != 0 {
			t.Fatal("j left the comment before its end was shown")
		}
	}
	if out := m.View(); !strings.Contains(out, "line-60") {
		t.Fatalf("the end of the comment is never shown:\n%s", out)
	}

	m.commentsKey(runeKey('j')) // now the next comment
	if m.comments.cursor.thread != 1 {
		t.Fatal("j should move on after the end")
	}
	m.commentsKey(runeKey('k')) // and back to the long one from its start
	if m.comments.cursor.thread != 0 || !strings.Contains(m.View(), "line-01") {
		t.Fatal("k should go back to the previous comment")
	}
}

func TestSlashFindsInTheCommentsAndEscShowsAllAgain(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads[0].replies = []youtube.Comment{{ID: "c1.r1", Author: "@other", Text: "a MAKER fan", Parent: "c1"}}

	m.commentsKey(runeKey('/'))
	if !m.comments.finding || !strings.Contains(m.View(), "Enter keep") {
		t.Fatal("/ should start typing the find")
	}
	for _, r := range "maker" {
		m.commentsKey(runeKey(r))
	}
	// The author of one comment and the text of a reply match, in any case.
	if rows := m.comments.rows(); len(rows) != 2 || rows[0] != (commentRow{0, 0}) || rows[1] != (commentRow{1, -1}) {
		t.Fatalf("rows = %+v", rows)
	}
	out := m.View()
	if !strings.Contains(out, "2 matches") || strings.Contains(out, "First!") {
		t.Errorf("only the matches show:\n%s", out)
	}

	m.commentsKey(tea.KeyMsg{Type: tea.KeyBackspace})
	m.commentsKey(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if m.comments.find != "make " {
		t.Fatalf("find = %q", m.comments.find)
	}

	// Enter keeps it and the list keys work again; the first Esc clears it.
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.comments.finding || !strings.Contains(m.View(), "find: make") {
		t.Fatal("Enter should keep the find")
	}
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.showComments || m.comments.find != "" || len(m.comments.rows()) != 2 {
		t.Fatalf("Esc should only clear the find: open=%v find=%q", m.showComments, m.comments.find)
	}
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showComments {
		t.Fatal("a second Esc closes the comments")
	}
}

func TestEscWhileTypingTheFindClearsIt(t *testing.T) {
	m := commentsModel(t)
	m.commentsKey(runeKey('/'))
	m.commentsKey(runeKey('z'))
	if rows := m.comments.rows(); len(rows) != 0 {
		t.Fatalf("nothing matches z: %+v", rows)
	}
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.comments.finding || m.comments.find != "" || len(m.comments.rows()) != 2 || !m.showComments {
		t.Fatal("Esc should clear the find and stay in the comments")
	}
}

func TestLongCommentLinesDoNotMakeTheScreenTallerThanTheTerminal(t *testing.T) {
	for _, share := range []int{config.MinResultsWidth, 53, config.MaxResultsWidth} {
		m := commentsModel(t)
		m.width, m.height = 120, 30
		m.leftShare = share
		m.comments.threads[0].Author = "@a_rather_long_channel_name"
		m.comments.threads[0].replies = []youtube.Comment{{
			ID: "r", Author: "@another_long_name_here", Text: "x", When: "3 days ago", Likes: 12, Verified: true, Parent: "c1",
		}}
		m.comments.unfolded["c1"] = true

		// A line that wraps adds rows, and the top of the screen scrolls away.
		if lines := len(strings.Split(m.View(), "\n")); lines != m.height {
			t.Errorf("share %d: the screen has %d lines, the terminal %d", share, lines, m.height)
		}
	}
}

func TestRelativeNumbersShowTheDistanceToTheSelectedRow(t *testing.T) {
	cfg := config.Default()
	cfg.UI.RelativeNumbers = true
	m := New("")
	m.SetConfig(cfg)
	for _, id := range []string{"video000001", "video000002", "video000003"} {
		m.items = append(m.items, media.Video{ID: id, Title: id, Detailed: true})
	}
	m.selected = 1

	rows := strings.Split(ansi.Strip(m.renderResultRows(40, 20)), "\n")
	for i, want := range []string{"1", "0", "1"} {
		if got := strings.TrimSpace(rows[i*2])[:1]; got != want {
			t.Errorf("row %d starts with %q, want %q:\n%s", i, got, want, strings.Join(rows, "\n"))
		}
	}
}

func TestCommandsThatLeaveTheListAloneWorkWhileCommentsAreOpen(t *testing.T) {
	m := commentsModel(t)
	selected, items := m.selected, len(m.items)

	themeBefore := m.themeName
	m.commentsKey(runeKey('t'))
	if m.themeName == themeBefore || !m.showComments {
		t.Errorf("t should change the theme and keep the comments: %q -> %q", themeBefore, m.themeName)
	}

	mouse := m.mouseOn
	m.commentsKey(runeKey('m'))
	if m.mouseOn == mouse {
		t.Error("m should turn the mouse on or off")
	}

	audio := m.audioOnly
	m.commentsKey(runeKey('a'))
	if m.audioOnly == audio {
		t.Error("a should toggle audio only")
	}

	for key, open := range map[rune]func() bool{
		'Q': func() bool { return m.showQuality },
		'D': func() bool { return m.showDownloads },
		'?': func() bool { return m.showHelp },
	} {
		m.showQuality, m.showDownloads, m.showHelp = false, false, false
		m.commentsKey(runeKey(key))
		if !open() || !m.showComments {
			t.Errorf("%c should open its menu and keep the comments", key)
		}
	}
	m.showQuality, m.showDownloads, m.showHelp = false, false, false

	if m.selected != selected || len(m.items) != items {
		t.Error("none of these may change the list")
	}
}

func TestCommandsThatChangeTheListStayOffWhileCommentsAreOpen(t *testing.T) {
	m := commentsModel(t)
	for _, key := range []rune{'c', 'B', 'f', 'i', 'V', 'u', 'R', 'A', 'r', 'g'} {
		before := m.status
		m.commentsKey(runeKey(key))
		if !m.showComments || m.searchMode || m.showFilters || m.visual || m.channel != nil || m.status != before && key != 'r' {
			t.Errorf("%c must not act while the comments are open (status %q)", key, m.status)
		}
	}
}

func TestPassKeysAlsoWorkWithThePreviewFocused(t *testing.T) {
	m := commentsModel(t)
	m.focus = previewPane
	before := m.themeName
	m.commentsKey(runeKey('t'))
	if m.themeName == before {
		t.Error("t should work in the preview pane too")
	}
}
