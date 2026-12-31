package tui

import (
	"strings"
	"unicode"

	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// maxReplyLevel is how deep replies are indented. A deeper one stays at this
// level and says who it answers, so that long talks do not run out of room.
const maxReplyLevel = 3

// arrangeReplies turns the replies of a comment into a conversation: each one
// comes after what it answers. levels says how deep each one is, 1 for an answer
// to the comment itself.
//
// YouTube gives the replies as a flat list, in the order they were written. The
// only sign of who is answered is the @name that the website puts at the start
// of the text, so the reply belongs to the last thing that person wrote before
// it. The name is taken out of the text then, because the place of the reply
// says the same. A name that is not found stays in the text.
func arrangeReplies(top youtube.Comment, replies []youtube.Comment) (list []youtube.Comment, levels []int) {
	list = append([]youtube.Comment(nil), replies...)

	known := map[string]bool{top.ID: true}
	last := map[string]string{authorKey(top.Author): top.ID} // the last words of each person
	children := map[string][]youtube.Comment{}

	for _, reply := range list {
		if known[reply.ID] {
			continue // the same reply twice
		}

		if name, rest := splitMention(reply.Text); name != "" {
			if id, ok := last[authorKey(name)]; ok {
				reply.Text = rest
				if reply.Parent == top.ID || !known[reply.Parent] {
					reply.Parent = id
				}
			}
		}
		if !known[reply.Parent] {
			reply.Parent = top.ID
		}

		// A parent always comes before its reply here, so there are no loops.
		known[reply.ID] = true
		last[authorKey(reply.Author)] = reply.ID
		children[reply.Parent] = append(children[reply.Parent], reply)
	}

	list = list[:0]

	var walk func(id string, level int)
	walk = func(id string, level int) {
		for _, reply := range children[id] {
			list, levels = append(list, reply), append(levels, level)
			walk(reply.ID, level+1)
		}
	}
	walk(top.ID, 1)

	return list, levels
}

func authorKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// invisible reports whether r is a space, or one of the marks without a width
// that YouTube puts around a name.
func invisible(r rune) bool {
	return unicode.IsSpace(r) || r == '\u200b' || r == '\u2060' || r == '\ufeff'
}

// splitMention takes the @name off the start of a text. A text with nothing
// else keeps it, as it would be empty.
func splitMention(text string) (name, rest string) {
	text = strings.TrimLeftFunc(text, invisible)
	if !strings.HasPrefix(text, "@") {
		return "", text
	}

	end := strings.IndexFunc(text, func(r rune) bool { return invisible(r) || r == ',' || r == ':' })
	if end < 0 {
		return "", text
	}

	rest = strings.TrimLeftFunc(text[end:], func(r rune) bool { return invisible(r) || r == ',' || r == ':' })
	if rest == "" {
		return "", text
	}

	return text[:end], rest
}

// level is how deep a reply is, from 1.
func (t thread) level(reply int) int {
	if reply < len(t.levels) {
		return t.levels[reply]
	}

	return 1
}

// answers is the author of what a reply answers, or "".
func (t thread) answers(reply youtube.Comment) string {
	if reply.Parent == t.ID {
		return t.Author
	}
	for _, other := range t.replies {
		if other.ID == reply.Parent {
			return other.Author
		}
	}

	return ""
}

// replyTotal is how many replies a comment has, also the ones not read yet.
func (t thread) replyTotal() int { return max(t.ReplyCount, len(t.replies)) }
