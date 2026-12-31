package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"time"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

const (
	// CommentPage is how many top comments one read adds.
	CommentPage = 20

	// RepliesPerThread is how many replies of a comment are read. YouTube lists
	// them in pages of its own, and each page is one more request.
	RepliesPerThread = 10

	// MaxReplyThreads is how many of the first comments get their replies read.
	// Reading replies takes a request for every comment that has them, so it
	// costs far more than the comments do. The rest are shown without replies.
	MaxReplyThreads = 60

	// maxCommentRunes keeps a very long comment from filling the screen.
	maxCommentRunes = 1500
)

// Comment is a comment of a video. Its text is not checked: it comes from
// anyone, so it must be cleaned before it is drawn in a terminal.
type Comment struct {
	ID       string `json:"id"`
	Author   string `json:"author"`
	Text     string `json:"text"`
	When     string `json:"_time_text"`
	Likes    int64  `json:"like_count"`
	Pinned   bool   `json:"is_pinned"`
	Uploader bool   `json:"author_is_uploader"`
	// Verified is set for a verified channel. yt-dlp does not say which of them
	// are official artist channels, so those have no music note here.
	Verified bool `json:"author_is_verified"`
	// Parent is "root" for a comment, and the ID of the comment it answers for a
	// reply.
	Parent string `json:"parent"`
	// ReplyCount is how many replies the comment has, also the ones that were not
	// read. It is 0 when that is not known: yt-dlp does not say it.
	ReplyCount int `json:"-"`
	// GIF is the moving picture of the comment. yt-dlp does not know of it.
	GIF GIF `json:"-"`
}

// GIF is a moving picture that someone added to a comment, often with no text.
type GIF struct {
	// URL is where the picture is, or "" when the comment has none.
	URL string
	// Width and Height are its size in pixels.
	Width, Height int
}

// FetchComments reads the first top comments of the video id, without replies.
// They come from the pages the website reads, see commentReader. When YouTube
// refuses those, yt-dlp reads them instead: it starts over each time, so more
// comments cost more, and it does not see GIFs. The list is empty when the
// video has none or has them turned off.
func FetchComments(ctx context.Context, id string, loc locale.Locale, parents int) ([]Comment, error) {
	if !(media.Video{ID: id}).HasVideoID() {
		return nil, errors.New("not a video")
	}

	reader := readerFor(id, loc)
	comments, err := reader.top(ctx, parents)
	if !errors.Is(err, errNoWebComments) {
		return comments, err
	}

	all, err := runComments(ctx, id, loc, commentSpec(parents, 0))
	if err != nil {
		return nil, err
	}

	reader.refuse()
	for _, c := range all {
		if c.isTop() {
			comments = append(comments, c)
		}
	}

	return comments, nil
}

// FetchReplies reads the replies of the first comments of the video id, up to
// RepliesPerThread of each, by the ID of the comment they answer. rest has the
// comments that have more, as far as that is known.
func FetchReplies(ctx context.Context, id string, loc locale.Locale, parents int) (replies map[string][]Comment, rest map[string]bool, err error) {
	replies, rest, err = readerFor(id, loc).replies(ctx, parents)
	if !errors.Is(err, errNoWebComments) {
		return replies, rest, err
	}

	all, err := runComments(ctx, id, loc, commentSpec(parents, RepliesPerThread))
	if err != nil {
		return nil, nil, err
	}

	return groupReplies(all), nil, nil
}

// FetchThreadReplies reads the next replies of the comment commentID, and
// returns all that were read of it. rest reports whether there are more. It
// only works for a comment that has a ReplyCount.
func FetchThreadReplies(ctx context.Context, id, commentID string, loc locale.Locale) (replies []Comment, rest bool, err error) {
	reader := readerFor(id, loc)

	t := reader.thread(commentID)
	if t == nil {
		return nil, false, errors.New("could not read the replies")
	}

	return reader.threadReplies(ctx, t, true)
}

// groupReplies puts the replies under the top comment of their thread, in the
// order yt-dlp gives them. A reply to a reply has the other reply as its
// Parent, so the chain is followed up to the top comment. Looking at the direct
// Parent only would lose the answers to replies, which are most of a long
// thread.
func groupReplies(all []Comment) map[string][]Comment {
	parents := make(map[string]string, len(all))
	for _, c := range all {
		parents[c.ID] = c.Parent
	}

	replies := map[string][]Comment{}
	for _, c := range all {
		if c.isTop() {
			continue
		}

		top := c.Parent
		for range len(all) { // a loop in the data ends here
			next, ok := parents[top]
			if !ok || next == "root" || next == "" {
				break
			}
			top = next
		}

		if len(replies[top]) < RepliesPerThread {
			replies[top] = append(replies[top], c)
		}
	}

	return replies
}

func (c Comment) isTop() bool { return c.Parent == "root" || c.Parent == "" }

// commentSpec is the max_comments option of yt-dlp: the most comments in all,
// the most top comments, the most replies in all and the most of one comment.
func commentSpec(parents, perThread int) string {
	return strconv.Itoa(parents*(1+perThread)) + "," + strconv.Itoa(parents) + "," +
		strconv.Itoa(parents*perThread) + "," + strconv.Itoa(perThread)
}

func runComments(ctx context.Context, id string, loc locale.Locale, spec string) ([]Comment, error) {
	if !(media.Video{ID: id}).HasVideoID() {
		return nil, errors.New("not a video")
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	args := loc.YtDlpArgs("max_comments="+spec, "comment_sort=top", "player_skip=js")
	args = append(args,
		"--skip-download", "--write-comments", "--no-warnings", "--no-playlist", "--ignore-no-formats-error",
		"--socket-timeout", "7", "--extractor-retries", "1", "--retries", "1", "--dump-single-json",
		"https://www.youtube.com/watch?v="+id,
	)
	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	lowPriority(cmd)

	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, errors.New("could not read the comments")
	}

	return parseComments(out)
}

// parseComments reads the dump of yt-dlp.
func parseComments(data []byte) ([]Comment, error) {
	var dump struct {
		Comments []Comment `json:"comments"`
	}
	if err := json.Unmarshal(data, &dump); err != nil {
		return nil, errors.New("could not read the comments")
	}

	for i, c := range dump.Comments {
		dump.Comments[i].Text = shortComment(c.Text)
	}

	return dump.Comments, nil
}

// shortComment cuts a text that is too long for the screen.
func shortComment(text string) string {
	if runes := []rune(text); len(runes) > maxCommentRunes {
		return string(runes[:maxCommentRunes]) + "..."
	}

	return text
}
