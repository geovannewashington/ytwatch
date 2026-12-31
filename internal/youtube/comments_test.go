package youtube

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/locale"
)

func TestParseCommentsReadsIDsAndCapsTheirLength(t *testing.T) {
	long := strings.Repeat("a", maxCommentRunes+50)
	data := `{"comments":[
		{"id":"c1","author":"@a","text":"top","parent":"root","like_count":5,"_time_text":"1 day ago","is_pinned":true},
		{"id":"c1.r1","author":"@b","text":"a reply","parent":"c1"},
		{"id":"c2","author":"@c","text":"` + long + `","parent":"root","author_is_uploader":true,"author_is_verified":true}]}`
	got, err := parseComments([]byte(data))
	if err != nil || len(got) != 3 {
		t.Fatalf("comments = %v, err = %v", got, err)
	}
	if got[0].ID != "c1" || got[0].Likes != 5 || !got[0].Pinned || got[0].When != "1 day ago" || !got[0].isTop() {
		t.Errorf("comment = %+v", got[0])
	}
	if got[1].isTop() || got[1].Parent != "c1" || !got[2].Uploader || !got[2].Verified || got[0].Verified {
		t.Errorf("a reply names the comment it answers: %+v %+v", got[1], got[2])
	}
	if len([]rune(got[2].Text)) != maxCommentRunes+3 {
		t.Errorf("a long comment is cut: %d runes", len([]rune(got[2].Text)))
	}
	if _, err := parseComments([]byte("not json")); err == nil {
		t.Error("a dump that is not JSON is an error")
	}
	if got, err := parseComments([]byte(`{"comments":null}`)); err != nil || len(got) != 0 {
		t.Errorf("no comments is an empty list: %v, %v", got, err)
	}
}

func fakeCommentsYtDlp(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	log := filepath.Join(binDir, "args.log")
	fakeWebComments(t, func(map[string]any) (string, error) { return "", errors.New("refused") })
	fake := `#!/bin/sh
echo "$*" >> ` + log + `
printf '%s\n' '{"comments":[
 {"id":"c1","author":"@a","text":"first","parent":"root"},
 {"id":"c1.1","author":"@b","text":"r1","parent":"c1"},
 {"id":"c1.2","author":"@c","text":"r2","parent":"c1"},
 {"id":"c1.3","author":"@d","text":"r3","parent":"c1"},
 {"id":"c1.4","author":"@e","text":"r4","parent":"c1"},
 {"id":"c1.5","author":"@f","text":"r5","parent":"c1"},
 {"id":"c1.6","author":"@g","text":"r6","parent":"c1"},
 {"id":"c1.7","author":"@g","text":"r7","parent":"c1"},
 {"id":"c1.8","author":"@g","text":"r8","parent":"c1"},
 {"id":"c1.9","author":"@g","text":"r9","parent":"c1"},
 {"id":"c1.10","author":"@g","text":"r10","parent":"c1"},
 {"id":"c1.11","author":"@g","text":"r11","parent":"c1"},
 {"id":"c2","author":"@h","text":"second","parent":"root"}]}'
`
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

func TestFetchCommentsAsksForTopCommentsWithoutRepliesAndRefusesABadID(t *testing.T) {
	log := fakeCommentsYtDlp(t)

	got, err := FetchComments(context.Background(), "abcdefghijk", locale.Locale{}, 20)
	if err != nil || len(got) != 2 || got[0].ID != "c1" || got[1].ID != "c2" {
		t.Fatalf("only the top comments are kept: %v, err = %v", got, err)
	}
	data, _ := os.ReadFile(log)
	for _, want := range []string{"--write-comments", "comment_sort=top", "max_comments=20,20,0,0", "watch?v=abcdefghijk"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("yt-dlp was run without %q: %s", want, data)
		}
	}

	// An ID that could add to the address or to the options is refused.
	if _, err := FetchComments(context.Background(), "x&y --exec", locale.Locale{}, 20); err == nil {
		t.Error("an ID that is not a video ID must be refused")
	}
}

func TestFetchRepliesGroupsThemByCommentAndKeepsSomeOfEach(t *testing.T) {
	log := fakeCommentsYtDlp(t)

	got, _, err := FetchReplies(context.Background(), "abcdefghijk", locale.Locale{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got["c1"]) != RepliesPerThread || got["c1"][0].ID != "c1.1" {
		t.Errorf("replies = %v, want %d replies of c1 in order", got, RepliesPerThread)
	}
	data, _ := os.ReadFile(log)
	if !strings.Contains(string(data), "max_comments=220,20,200,10") {
		t.Errorf("yt-dlp should be asked for replies: %s", data)
	}
}

func TestGroupRepliesFollowsAnswersToRepliesUpToTheTopComment(t *testing.T) {
	all := []Comment{
		{ID: "top", Parent: "root"},
		{ID: "r1", Parent: "top"},
		{ID: "r2", Parent: "r1"}, // answers a reply
		{ID: "r3", Parent: "r2"},
		{ID: "top2", Parent: "root"},
		{ID: "s1", Parent: "top2"},
	}

	got := groupReplies(all)
	if ids := commentIDs(got["top"]); ids != "r1 r2 r3" {
		t.Errorf("replies of top = %s, want r1 r2 r3 in order", ids)
	}
	if ids := commentIDs(got["top2"]); ids != "s1" {
		t.Errorf("replies of top2 = %s, want s1", ids)
	}
	if len(got) != 2 {
		t.Errorf("only top comments hold replies: %v", got)
	}
}

func TestGroupRepliesSurvivesALoopAndKeepsSomeOfEach(t *testing.T) {
	groupReplies([]Comment{{ID: "a", Parent: "b"}, {ID: "b", Parent: "a"}})

	all := []Comment{{ID: "top", Parent: "root"}}
	for i := range RepliesPerThread + 3 {
		all = append(all, Comment{ID: "r" + strconv.Itoa(i), Parent: "top"})
	}
	if got := groupReplies(all); len(got["top"]) != RepliesPerThread {
		t.Errorf("kept %d replies, want %d", len(got["top"]), RepliesPerThread)
	}
}

func commentIDs(list []Comment) string {
	var ids []string
	for _, c := range list {
		ids = append(ids, c.ID)
	}

	return strings.Join(ids, " ")
}
