// Package subs keeps the channels the user follows and what their feeds said
// the last time they were refreshed.
//
// YouTube publishes a public feed for every channel with its 15 newest videos,
// so following a channel needs no account. The feeds are refreshed when the user asks
// (R). Each channel remembers when the user last looked at it, and the videos
// that came after that are the new ones. Everything is a small private file.
package subs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/geovannewashington/ytwatch/internal/statefile"
)

const (
	// Limit is how many channels can be followed. A feed is a request, and a list
	// that nobody can keep up with is not useful.
	Limit = 50

	// MaxEntries is how many videos a feed has.
	MaxEntries = 15

	maxFileSize = 4 << 20
	maxTextLen  = 200

	// MaxDescription is how many characters of the about text are kept.
	MaxDescription = 1000
	maxAvatarLen   = 500
	maxTagLen      = 200
)

var (
	// ChannelIDPattern is the form of a channel ID. It is safe in an address.
	channelID = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)
	videoID   = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)
)

// ValidChannelID reports whether id is the ID of a channel.
func ValidChannelID(id string) bool { return channelID.MatchString(id) }

// Entry is a video of a feed.
type Entry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Published is when the video was published, in seconds since 1970.
	Published int64 `json:"published"`
	Short     bool  `json:"short,omitempty"`
	Views     int64 `json:"views,omitempty"`
}

// Sub is a channel that is followed.
type Sub struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// What the page of the channel said, so a card has it before the page is
	// read again.
	Handle      string `json:"handle,omitempty"`
	Subscribers int64  `json:"subscribers,omitempty"`
	Verified    bool   `json:"verified,omitempty"`
	Artist      bool   `json:"artist,omitempty"`
	// Avatar is the address of the logo and Description the start of the about
	// text, so the card has them at once instead of after the page is read.
	Avatar      string `json:"avatar,omitempty"`
	Description string `json:"description,omitempty"`
	// HideShorts keeps the Shorts of this channel out of its list and out of
	// what counts as new. The feed still has them, so turning it off brings
	// them back.
	HideShorts bool `json:"hide_shorts,omitempty"`
	// PageAt is when the page of the channel was last read, in seconds since 1970,
	// so a channel whose page lacks something is not read again at every refresh.
	PageAt int64 `json:"page_at,omitempty"`
	// SeenAt is the publish time of the newest video that the user has seen. The
	// videos that are newer are the new ones.
	SeenAt int64 `json:"seen_at"`
	// Checked is when the feed was read, in seconds since 1970. It is 0 for a
	// feed that was never read.
	Checked int64 `json:"checked,omitempty"`
	// ETag and LastModified let the next read ask for the feed only if it
	// changed.
	ETag         string  `json:"etag,omitempty"`
	LastModified string  `json:"last_modified,omitempty"`
	Entries      []Entry `json:"entries,omitempty"` // the newest first
}

// NewCount is how many videos of the feed are newer than what was seen.
func (s Sub) NewCount() int {
	n := 0
	for _, e := range s.Shown() {
		if e.Published > s.SeenAt {
			n++
		}
	}

	return n
}

// Shown is the videos of the feed that are listed: all of them, or without the
// Shorts when HideShorts is on.
func (s Sub) Shown() []Entry {
	if !s.HideShorts {
		return s.Entries
	}

	var shown []Entry
	for _, e := range s.Entries {
		if !e.Short {
			shown = append(shown, e)
		}
	}

	return shown
}

// Latest is when the newest listed video of the feed was published, or 0.
func (s Sub) Latest() int64 {
	if shown := s.Shown(); len(shown) > 0 {
		return shown[0].Published
	}

	return 0
}

// MarkSeen sets the channel as looked at: no video is new any more. A hidden
// Short is seen too, so it is not new if the Shorts come back.
func (s *Sub) MarkSeen() {
	if len(s.Entries) > 0 {
		s.SeenAt = max(s.SeenAt, s.Entries[0].Published)
	}
}

// Apply puts the answer of a feed in the channel. The seen time does not move,
// so what arrived is new, except for a channel that was never read: its videos
// are not new, because the user did not miss them, they only started following.
func (s *Sub) Apply(r Result, now int64) {
	neverRead := s.Checked == 0 && s.SeenAt == 0 && len(s.Entries) == 0
	s.Checked = now
	if r.NotModified {
		return
	}

	s.ETag, s.LastModified = r.ETag, r.LastModified
	s.Entries = r.Entries
	if r.Name != "" {
		s.Name = r.Name
	}
	if neverRead {
		s.MarkSeen()
	}
}

// Find is the index of the channel with id, or -1.
func Find(list []Sub, id string) int {
	return slices.IndexFunc(list, func(s Sub) bool { return s.ID == id })
}

// Add follows a channel, the newest first. It reports false when the list is
// full and the channel is not in it.
func Add(list []Sub, s Sub) ([]Sub, bool) {
	if Find(list, s.ID) >= 0 {
		return list, true
	}
	if len(list) >= Limit {
		return list, false
	}

	return append([]Sub{s}, list...), true
}

// Remove stops following the channel with id.
func Remove(list []Sub, id string) []Sub {
	return slices.DeleteFunc(slices.Clone(list), func(s Sub) bool { return s.ID == id })
}

// Path is the file of the list: $XDG_STATE_HOME/ytwatch/subscriptions.json, or
// ~/.local/state/ytwatch/subscriptions.json.
func Path() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}

	return filepath.Join(dir, "ytwatch", "subscriptions.json")
}

// Load reads the list. A file that is missing or broken gives an empty list.
// The file is data from disk: what is not safe is skipped or cut, because the
// IDs end up in addresses and the texts on the screen.
func Load(path string) []Sub {
	list, _ := read(path)

	return list
}

// read is Load that tells why there is no list.
func read(path string) ([]Sub, error) {
	var list []Sub
	if err := statefile.Read(path, maxFileSize, &list); err != nil {
		return nil, err
	}

	var subs []Sub
	for _, s := range list {
		if !channelID.MatchString(s.ID) || Find(subs, s.ID) >= 0 {
			continue
		}
		if len(subs) >= Limit {
			break
		}

		s.Name, s.Handle = clip(s.Name, maxTextLen), clip(s.Handle, maxTextLen)
		s.Subscribers = max(s.Subscribers, 0)
		s.Description = ClipDescription(s.Description)
		s.Avatar = CleanAvatar(s.Avatar)
		s.ETag, s.LastModified = clip(s.ETag, maxTagLen), clip(s.LastModified, maxTagLen)
		if strings.ContainsAny(s.ETag+s.LastModified, "\r\n") {
			s.ETag, s.LastModified = "", ""
		}
		s.SeenAt, s.Checked = max(s.SeenAt, 0), max(s.Checked, 0)

		var entries []Entry
		for _, e := range s.Entries {
			if !videoID.MatchString(e.ID) || len(entries) >= MaxEntries {
				continue
			}
			e.Title = clip(e.Title, maxTextLen)
			e.Published, e.Views = max(e.Published, 0), max(e.Views, 0)
			entries = append(entries, e)
		}
		s.Entries = entries

		subs = append(subs, s)
	}

	return subs, nil
}

// CleanAvatar returns the address of a logo when it is a plain https address of
// a sensible length, and "" otherwise. What is read from disk, and what a page
// says, both go through it.
func CleanAvatar(address string) string {
	if !strings.HasPrefix(address, "https://") || len(address) > maxAvatarLen {
		return ""
	}

	return address
}

// ClipDescription cuts the about text of a channel to MaxDescription characters.
func ClipDescription(text string) string { return clip(text, MaxDescription) }

// clip cuts text to max characters.
func clip(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}

	return string([]rune(text)[:max])
}

// ErrFull means that the channels of all windows together are too many.
var ErrFull = errors.New("another window filled the list")

var merger = statefile.List[Sub]{
	ID:      func(s Sub) string { return s.ID },
	Equal:   func(a, b Sub) bool { return reflect.DeepEqual(a, b) },
	Combine: combine,
}

// combine takes each part of a channel from the window that knows it best: the
// feed from the one that read it last, and the page and the Shorts from the one
// that changed them.
func combine(base, mine, disk Sub) Sub {
	out := disk
	if mine.Checked >= disk.Checked {
		out.Name, out.Checked = mine.Name, mine.Checked
		out.ETag, out.LastModified, out.Entries = mine.ETag, mine.LastModified, mine.Entries
	}
	if !samePage(base, mine) {
		out.Handle, out.Subscribers = mine.Handle, mine.Subscribers
		out.Verified, out.Artist = mine.Verified, mine.Artist
		out.Avatar, out.Description = mine.Avatar, mine.Description
	}
	if mine.HideShorts != base.HideShorts {
		out.HideShorts = mine.HideShorts
	}
	out.PageAt = max(mine.PageAt, disk.PageAt)
	out.SeenAt = max(mine.SeenAt, disk.SeenAt)

	return out
}

// samePage tells whether the page of a channel said the same in a and b.
func samePage(a, b Sub) bool {
	return a.Handle == b.Handle && a.Subscribers == b.Subscribers &&
		a.Verified == b.Verified && a.Artist == b.Artist &&
		a.Avatar == b.Avatar && a.Description == b.Description
}

// Sync saves the changes between base and list, and returns the list with what
// other windows changed in the file. base is the list as it was last loaded or
// synced.
//
// The list in memory repairs a file that is broken. A file that cannot be read
// is left alone, and gives an error.
func Sync(path string, base, list []Sub) ([]Sub, error) {
	defer statefile.Lock(path)()

	saved, err := read(path)
	if errors.Is(err, statefile.ErrBroken) {
		saved = base
	} else if err != nil {
		return nil, err
	}

	merged := merger.Merge(base, list, saved)
	if len(merged) > Limit {
		return nil, ErrFull // Load would drop the last ones without a word
	}

	return merged, Save(path, merged)
}

// Save writes the list to path, for the user only. It writes a new file and
// renames it, so a crash leaves the old one whole.
func Save(path string, list []Sub) error {
	if path == "" {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	data, err := json.Marshal(list)
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(path), "subscriptions-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}

	return os.Rename(temp.Name(), path)
}
