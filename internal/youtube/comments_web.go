package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/geovannewashington/ytwatch/internal/locale"
)

const (
	commentsURL = "https://www.youtube.com/youtubei/v1/next?prettyPrint=false"

	maxCommentsReply   = 16 << 20
	maxCommentTokenLen = 8192

	// replyWorkers is how many threads get their replies read at the same time.
	replyWorkers = 4
)

// errNoWebComments means that the pages of the website gave no comments, so
// yt-dlp has to read them.
var errNoWebComments = errors.New("no comments on the web page")

// commentReader reads the comments of one video from the pages that the website
// reads while it is scrolled: about 20 comments at a time, each page with the
// token of the next one. It keeps its place, so more comments cost one request
// and not all the earlier ones again.
type commentReader struct {
	id  string
	loc locale.Locale

	mu      sync.Mutex
	started bool
	refused bool   // yt-dlp reads this video
	next    string // the token of the next page, "" after the last one
	threads []*webThread
}

// webThread is a top comment, and where its replies are.
type webThread struct {
	comment Comment

	mu      sync.Mutex // held while a page of its replies is read
	token   string     // the next page of replies, "" when there are no more
	read    bool       // the first page was read
	replies []Comment
}

var (
	readerMu   sync.Mutex
	lastReader *commentReader
)

// readerFor returns the reader of a video. Only the last one is kept, as the
// comments of one video are open at a time.
func readerFor(id string, loc locale.Locale) *commentReader {
	readerMu.Lock()
	defer readerMu.Unlock()

	if lastReader == nil || lastReader.id != id || lastReader.loc != loc {
		lastReader = &commentReader{id: id, loc: loc}
	}

	return lastReader
}

// top returns the top comments, reading pages until there are at least want of
// them or no more.
func (r *commentReader) top(ctx context.Context, want int) ([]Comment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.refused {
		return nil, errNoWebComments
	}

	if !r.started {
		if err := r.start(ctx); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// After a network error the web page is asked again, unless yt-dlp
			// could read the comments: see FetchComments.
			r.refused = errors.Is(err, errNoWebComments)

			return nil, errNoWebComments
		}
	}

	for len(r.threads) < want && r.next != "" {
		page, err := r.read(ctx, r.next)
		if err != nil {
			return nil, err
		}
		r.add(page)
	}

	comments := make([]Comment, len(r.threads))
	for i, t := range r.threads {
		comments[i] = t.comment
	}

	return comments, nil
}

// refuse leaves the video to yt-dlp, so that its comments all come from the same
// place.
func (r *commentReader) refuse() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.refused = true
}

// start reads the token of the comments of the video, and the first page. A
// video with its comments turned off has no token, like a page YouTube refuses,
// so both are left to yt-dlp, which tells them apart.
func (r *commentReader) start(ctx context.Context) error {
	reply, err := r.post(ctx, map[string]any{"videoId": r.id})
	if err != nil {
		return err
	}

	token := commentsToken(reply)
	if token == "" {
		return errNoWebComments
	}

	page, err := r.read(ctx, token)
	if err != nil {
		return err
	}
	if len(page.threads) == 0 && page.next != "" {
		return errNoWebComments // the page has a form that is not read here
	}

	r.started = true
	r.add(page)

	return nil
}

// add appends a page. A page with nothing new ends the list, so that a token
// that leads to itself does not read forever.
func (r *commentReader) add(page commentPage) {
	known := make(map[string]bool, len(r.threads))
	for _, t := range r.threads {
		known[t.comment.ID] = true
	}

	before := len(r.threads)
	for _, t := range page.threads {
		if !known[t.comment.ID] {
			known[t.comment.ID] = true
			r.threads = append(r.threads, t)
		}
	}

	r.next = page.next
	if len(r.threads) == before {
		r.next = ""
	}
}

// replies returns the replies of the first parents comments, by the ID of the
// comment, and which comments have more. Each comment that has replies costs one
// request, once. One that fails is tried again the next time.
func (r *commentReader) replies(ctx context.Context, parents int) (map[string][]Comment, map[string]bool, error) {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()

		return nil, nil, errNoWebComments
	}
	threads := r.threads[:min(parents, len(r.threads))]
	r.mu.Unlock()

	var (
		wait    sync.WaitGroup
		slots   = make(chan struct{}, replyWorkers)
		mu      sync.Mutex
		replies = map[string][]Comment{}
		more    = map[string]bool{}
		failed  bool
	)

	for _, t := range threads {
		wait.Add(1)
		go func() {
			defer wait.Done()

			slots <- struct{}{}
			defer func() { <-slots }()

			list, rest, err := r.threadReplies(ctx, t, false)

			mu.Lock()
			defer mu.Unlock()

			failed = failed || err != nil
			if len(list) > 0 {
				replies[t.comment.ID], more[t.comment.ID] = list, rest
			}
		}()
	}
	wait.Wait()

	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if failed && len(replies) == 0 {
		return nil, nil, errors.New("could not read the replies")
	}

	return replies, more, nil
}

// thread finds a top comment that was read, or nil.
func (r *commentReader) thread(id string) *webThread {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, t := range r.threads {
		if t.comment.ID == id {
			return t
		}
	}

	return nil
}

// threadReplies returns the replies of t that were read, after reading the
// first page, or with more the next one. rest reports whether there are others.
func (r *commentReader) threadReplies(ctx context.Context, t *webThread, more bool) (replies []Comment, rest bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.token != "" && (more || !t.read) {
		page, err := r.read(ctx, t.token)
		if err != nil {
			return nil, true, err
		}

		known := map[string]bool{}
		for _, reply := range t.replies {
			known[reply.ID] = true
		}

		before := len(t.replies)
		for _, reply := range page.threads {
			if !known[reply.comment.ID] {
				reply.comment.Parent = t.comment.ID
				t.replies = append(t.replies, reply.comment)
			}
		}

		t.read, t.token = true, page.next
		if len(t.replies) == before {
			t.token = "" // a page with nothing new is the last
		}
	}

	return append([]Comment(nil), t.replies...), t.token != "", nil
}

func (r *commentReader) read(ctx context.Context, token string) (commentPage, error) {
	reply, err := r.post(ctx, map[string]any{"continuation": token})
	if err != nil {
		if ctx.Err() != nil {
			return commentPage{}, ctx.Err()
		}

		return commentPage{}, errors.New("could not read the comments")
	}

	return parseCommentPage(reply), nil
}

// post asks YouTube as the website does, in the language of the search.
func (r *commentReader) post(ctx context.Context, body map[string]any) (map[string]any, error) {
	client := map[string]any{"clientName": "WEB", "clientVersion": "2.20261215.01.00", "hl": "en"}
	if r.loc.Language != "" {
		client["hl"] = r.loc.Language
	}
	if r.loc.Region != "" {
		client["gl"] = r.loc.Region
	}
	body["context"] = map[string]any{"client": client}

	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	answer, err := postComments(ctx, data)
	if err != nil {
		return nil, err
	}

	var reply map[string]any
	if err := json.Unmarshal(answer, &reply); err != nil {
		return nil, err
	}

	return reply, nil
}

// postComments sends a comments request. It is a variable so that tests do not
// use the network.
var postComments = func(ctx context.Context, body []byte) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, commentsURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cookie", "SOCS=CAI")

	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube returned %s", response.Status)
	}

	return io.ReadAll(io.LimitReader(response.Body, maxCommentsReply))
}

// commentsToken finds the token of the first page of comments in what YouTube
// says about a video.
//
// The page has the comments twice: under the video and in a side panel, which
// sorts them in its own way. The ones under the video are wanted.
func commentsToken(reply map[string]any) string {
	token := ""
	walkObjects(reply["contents"], func(node map[string]any) {
		section, ok := node["itemSectionRenderer"].(map[string]any)
		if !ok || token != "" || str(section["sectionIdentifier"]) != "comment-item-section" {
			return
		}

		items, _ := section["contents"].([]any)
		for _, item := range items {
			if token == "" {
				token = continuationToken(item)
			}
		}
	})

	return token
}

// continuationToken is the token of an item that stands for the next page, or
// "" for any other item.
func continuationToken(item any) string {
	renderer := dig(item, "continuationItemRenderer")

	token := str(dig(renderer, "continuationEndpoint", "continuationCommand", "token"))
	if token == "" { // the button "Show more replies"
		token = str(dig(renderer, "button", "buttonRenderer", "command", "continuationCommand", "token"))
	}
	if len(token) > maxCommentTokenLen {
		return ""
	}

	return token
}

// commentPage is one page of top comments, or of the replies of one.
type commentPage struct {
	threads []*webThread
	next    string
}

// parseCommentPage reads a page. The items only have keys: what a comment says
// and its GIF are in a list of entities beside them.
func parseCommentPage(reply map[string]any) commentPage {
	entities := map[string]map[string]any{}
	mutations, _ := dig(reply, "frameworkUpdates", "entityBatchUpdate", "mutations").([]any)
	for _, m := range mutations {
		key, payload := str(dig(m, "entityKey")), dig(m, "payload")
		if object, ok := payload.(map[string]any); ok && key != "" {
			entities[key] = object
		}
	}

	var page commentPage

	endpoints, _ := reply["onResponseReceivedEndpoints"].([]any)
	for _, endpoint := range endpoints {
		items, ok := dig(endpoint, "reloadContinuationItemsCommand", "continuationItems").([]any)
		if !ok {
			items, _ = dig(endpoint, "appendContinuationItemsAction", "continuationItems").([]any)
		}

		for _, item := range items {
			if token := continuationToken(item); token != "" {
				page.next = token
				continue
			}

			if t := parseThread(item, entities); t != nil {
				page.threads = append(page.threads, t)
			}
		}
	}

	return page
}

// parseThread reads a top comment with the token of its replies, or a reply.
func parseThread(item any, entities map[string]map[string]any) *webThread {
	thread := dig(item, "commentThreadRenderer")
	view := dig(thread, "commentViewModel", "commentViewModel")
	if thread == nil {
		view = dig(item, "commentViewModel")
	}

	payload := dig(entities[str(dig(view, "commentKey"))], "commentEntityPayload")
	id := str(dig(payload, "properties", "commentId"))
	if id == "" {
		return nil
	}

	t := &webThread{comment: Comment{
		ID:     id,
		Parent: "root",
		Author: str(dig(payload, "author", "displayName")),
		Text:   shortComment(str(dig(payload, "properties", "content", "content"))),
		When:   str(dig(payload, "properties", "publishedTime")),
		Likes:  parseLikes(str(dig(payload, "toolbar", "likeCountNotliked"))),
		Pinned: dig(view, "pinnedText") != nil,
		GIF:    parseGIF(entities[str(dig(view, "commentSurfaceKey"))]),
	}}
	t.comment.Uploader, _ = dig(payload, "author", "isCreator").(bool)
	t.comment.Verified, _ = dig(payload, "author", "isVerified").(bool)

	contents, _ := dig(thread, "replies", "commentRepliesRenderer", "contents").([]any)
	for _, content := range contents {
		if token := continuationToken(content); token != "" {
			t.token = token
			break
		}
	}

	if t.token != "" { // the number may be written in a way that is not read
		t.comment.ReplyCount = max(1, int(parseLikes(str(dig(payload, "toolbar", "replyCount")))))
	}

	return t
}

// parseGIF reads the picture of a comment.
func parseGIF(entity map[string]any) GIF {
	attachment := dig(entity, "commentSurfaceEntityPayload", "imageAttachmentViewModel", "commentImageAttachmentViewModel")
	sources, _ := dig(attachment, "image", "sources").([]any)
	if len(sources) == 0 {
		return GIF{}
	}

	source := sources[len(sources)-1] // the biggest one
	width, _ := dig(source, "width").(float64)
	height, _ := dig(source, "height").(float64)
	gif := GIF{URL: str(dig(source, "url")), Width: int(width), Height: int(height)}

	if !gifAllowed(gif.URL) || gif.Width < 1 || gif.Height < 1 || gif.Width > 10000 || gif.Height > 10000 {
		return GIF{}
	}

	return gif
}

// gifAllowed reports whether raw is a picture on the image server of YouTube. A
// comment must not make ytwatch open any other address.
func gifAllowed(raw string) bool {
	u, err := url.Parse(raw)

	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && u.Hostname() == "i.ytimg.com"
}

// likeCount is a rounded number and the word or letter after it: "12", "1.2K",
// or "1,2 mil" in Portuguese and Spanish.
var likeCount = regexp.MustCompile(`^(\d{1,3}(?:[.,]\d{1,2})?|\d{1,3}(?:[.,]\d{3})+|\d+)\s*(\p{L}*)\.?$`)

// parseLikes reads the number of likes as the page shows it, or gives 0 when it
// is written in a way that is not known.
func parseLikes(text string) int64 {
	m := likeCount.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return 0
	}

	scale := 0.0
	switch strings.ToLower(m[2]) {
	case "":
		scale = 1
	case "k", "mil":
		scale = 1e3
	case "m", "mi":
		scale = 1e6
	default:
		return 0
	}

	digits := strings.ReplaceAll(m[1], ",", ".")
	if i := strings.LastIndexByte(digits, '.'); i >= 0 && len(digits)-i-1 == 3 {
		digits = strings.ReplaceAll(digits, ".", "") // 1.234 is a whole number
	}

	number, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return 0
	}

	return int64(math.Round(number * scale))
}
