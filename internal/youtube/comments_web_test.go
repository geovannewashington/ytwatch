package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/locale"
)

// fakeWebComments answers the comment requests of a test. The answer gets the
// decoded request.
func fakeWebComments(t *testing.T, answer func(map[string]any) (string, error)) {
	t.Helper()

	old := postComments
	t.Cleanup(func() { postComments, lastReader = old, nil })

	lastReader = nil
	postComments = func(_ context.Context, body []byte) ([]byte, error) {
		var request map[string]any
		if err := json.Unmarshal(body, &request); err != nil {
			t.Error(err)
		}
		text, err := answer(request)

		return []byte(text), err
	}
}

func continuationItem(token string) string {
	return fmt.Sprintf(`{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":%q}}}}`, token)
}

// webPage is a page with a comment for each ID, in the form YouTube sends. A
// comment with a token in replies has replies.
func webPage(ids []string, replies map[string]string, next string) string {
	var items, mutations []string
	for _, id := range ids {
		more := ""
		if token := replies[id]; token != "" {
			more = `,"replies":{"commentRepliesRenderer":{"contents":[` + continuationItem(token) + `]}}`
		}
		view := fmt.Sprintf(`"commentViewModel":{"commentId":%q,"commentKey":"k-%s","commentSurfaceKey":"s-%s"}`, id, id, id)
		if strings.Contains(id, ".") { // a reply
			items = append(items, "{"+view+"}")
		} else {
			items = append(items, `{"commentThreadRenderer":{"commentViewModel":{`+view+`}`+more+`}}`)
		}
		mutations = append(mutations, fmt.Sprintf(`{"entityKey":"k-%s","payload":{"commentEntityPayload":{
			"properties":{"commentId":%q,"content":{"content":"text of %s"},"publishedTime":"1 day ago"},
			"author":{"displayName":"@%s","isCreator":true},"toolbar":{"likeCountNotliked":"1.2K","replyCount":"12"}}}}`, id, id, id, id))
	}
	if next != "" {
		items = append(items, continuationItem(next))
	}

	return `{"onResponseReceivedEndpoints":[{"reloadContinuationItemsCommand":{"continuationItems":[` + strings.Join(items, ",") + `]}}],
		"frameworkUpdates":{"entityBatchUpdate":{"mutations":[` + strings.Join(mutations, ",") + `]}}}`
}

const webStart = `{"contents":{"results":[{"itemSectionRenderer":{"sectionIdentifier":"comment-item-section","contents":[
	{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"first"}}}}]}}]},
	"engagementPanels":[{"itemSectionRenderer":{"sectionIdentifier":"comment-item-section","contents":[
	{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"panel"}}}}]}}]}`

func TestCommentsAreReadPageByPageWithoutStartingOver(t *testing.T) {
	var asked []string
	fakeWebComments(t, func(request map[string]any) (string, error) {
		token := str(request["continuation"])
		asked = append(asked, token)
		switch token {
		case "":
			return webStart, nil
		case "first":
			return webPage([]string{"a", "b"}, map[string]string{"a": "ra"}, "second"), nil
		case "second":
			return webPage([]string{"b", "c"}, nil, ""), nil
		case "ra":
			return webPage([]string{"a.1", "a.2"}, nil, "ra2"), nil
		case "ra2":
			return webPage([]string{"a.2", "a.3"}, nil, ""), nil
		}

		return "", errors.New("unknown token " + token)
	})

	ctx, id := context.Background(), "abcdefghijk"

	got, err := FetchComments(ctx, id, locale.Locale{}, 2)
	if err != nil || commentIDs(got) != "a b" {
		t.Fatalf("first page = %v, %v", got, err)
	}
	if c := got[0]; c.Author != "@a" || c.Text != "text of a" || c.Likes != 1200 || !c.Uploader || c.When != "1 day ago" || c.ReplyCount != 12 {
		t.Errorf("comment = %+v", c)
	}
	if got[1].ReplyCount != 0 {
		t.Error("a comment without a page of replies has none")
	}

	got, err = FetchComments(ctx, id, locale.Locale{}, 4)
	if err != nil || commentIDs(got) != "a b c" {
		t.Fatalf("both pages, each comment once = %v, %v", got, err)
	}

	replies, rest, err := FetchThreadReplies(ctx, id, "a", locale.Locale{})
	if err != nil || commentIDs(replies) != "a.1 a.2" || !rest || replies[0].Parent != "a" {
		t.Errorf("replies = %v, rest = %v, %v", replies, rest, err)
	}
	replies, rest, err = FetchThreadReplies(ctx, id, "a", locale.Locale{})
	if err != nil || commentIDs(replies) != "a.1 a.2 a.3" || rest {
		t.Errorf("all replies = %v, rest = %v, %v", replies, rest, err)
	}

	if want := " first second ra ra2"; strings.Join(asked, " ") != want {
		t.Errorf("asked for %q, want %q: nothing is read twice", strings.Join(asked, " "), want)
	}
}

func TestAFailedPageKeepsThePlace(t *testing.T) {
	fail := false
	fakeWebComments(t, func(request map[string]any) (string, error) {
		switch token := str(request["continuation"]); {
		case token == "":
			return webStart, nil
		case token == "first":
			return webPage([]string{"a"}, nil, "second"), nil
		case fail:
			return "", errors.New("down")
		}

		return webPage([]string{"b"}, nil, ""), nil
	})

	ctx, id := context.Background(), "abcdefghijk"
	if _, err := FetchComments(ctx, id, locale.Locale{}, 1); err != nil {
		t.Fatal(err)
	}
	fail = true
	if _, err := FetchComments(ctx, id, locale.Locale{}, 2); err == nil {
		t.Fatal("a failed page is an error")
	}
	fail = false
	if got, err := FetchComments(ctx, id, locale.Locale{}, 2); err != nil || commentIDs(got) != "a b" {
		t.Errorf("after the error = %v, %v", got, err)
	}
}

func TestParseGIFOnlyTakesPicturesOfYouTube(t *testing.T) {
	entity := func(address string) map[string]any {
		var e map[string]any
		data := fmt.Sprintf(`{"commentSurfaceEntityPayload":{"imageAttachmentViewModel":{"commentImageAttachmentViewModel":{
			"image":{"sources":[{"url":%q,"width":498,"height":280}]}}}}}`, address)
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			t.Fatal(err)
		}

		return e
	}

	const good = "https://i.ytimg.com/c_exp/x/y.webp?sqp=1&rs=2"
	if got := parseGIF(entity(good)); got != (GIF{good, 498, 280}) {
		t.Errorf("GIF = %+v", got)
	}
	for _, bad := range []string{
		"http://i.ytimg.com/a.webp", "https://example.com/a.webp", "https://i.ytimg.com.example.com/a", "https://u@i.ytimg.com/a",
		"https://i.ytimg.com:8080/a", "file:///etc/passwd", "",
	} {
		if got := parseGIF(entity(bad)); got.URL != "" {
			t.Errorf("%q must not be opened", bad)
		}
	}
	if parseGIF(nil).URL != "" {
		t.Error("a comment without a picture has none")
	}
}

func TestParseLikesReadsRoundedNumbers(t *testing.T) {
	for text, want := range map[string]int64{
		"2": 2, "999": 999, "1.2K": 1200, "34K": 34000, "1.5M": 1500000, "1,2 mil": 1200, "3 mi": 3000000,
		"1,234": 1234, "1.234": 1234, " ": 0, "": 0, "many": 0, "1.2 тыс.": 0,
	} {
		if got := parseLikes(text); got != want {
			t.Errorf("parseLikes(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestANetworkErrorDoesNotTurnOffTheWebPage(t *testing.T) {
	down := true
	fakeWebComments(t, func(request map[string]any) (string, error) {
		switch {
		case down:
			return "", errors.New("timeout")
		case str(request["continuation"]) == "":
			return webStart, nil
		}

		return webPage([]string{"a"}, nil, ""), nil
	})

	reader := readerFor("abcdefghijk", locale.Locale{})
	if _, err := reader.top(context.Background(), 1); !errors.Is(err, errNoWebComments) {
		t.Fatalf("yt-dlp has to try: %v", err)
	}
	down = false
	if got, err := reader.top(context.Background(), 1); err != nil || len(got) != 1 {
		t.Errorf("r tries the page again: %v, %v", got, err)
	}

	reader.refuse()
	if _, err := reader.top(context.Background(), 1); !errors.Is(err, errNoWebComments) {
		t.Error("yt-dlp read the comments, so it goes on")
	}
}
