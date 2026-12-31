// Package later keeps the videos that the user saved to watch later: a short
// list in a small file. The list is short on purpose: a list that has no end
// fills with videos that nobody watches.
package later

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/geovannewashington/ytwatch/internal/statefile"
)

const (
	// DefaultLimit is how many videos the list holds, unless [later]
	// max_videos says another number.
	DefaultLimit = 30

	// MaxLimit is the biggest number max_videos takes.
	MaxLimit = 500

	// maxFileSize bounds what is read from the file.
	maxFileSize = 1 << 20

	// maxTextLen bounds a title and a channel name, in characters.
	maxTextLen = 200
)

// videoID is what a YouTube video id looks like. The file is data from disk,
// and the id ends up in an address, so anything else is skipped.
var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

// Entry is a saved video, with what was known of it when it was saved.
type Entry struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Channel  string  `json:"channel"`
	Duration float64 `json:"duration"`
	Short    bool    `json:"short,omitempty"`
	// Added is when the video was saved, in seconds since 1970.
	Added int64 `json:"added"`
}

// Path is the file of the list: $XDG_STATE_HOME/ytwatch/later.json, or
// ~/.local/state/ytwatch/later.json.
func Path() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}

	return filepath.Join(dir, "ytwatch", "later.json")
}

// Load reads the list, the newest video first. A file that is missing or broken
// gives an empty list, and an entry that is not safe is skipped. A file with
// more than MaxLimit videos keeps the newest. The limit of the user is not
// applied here: a smaller max_videos must not delete what is saved.
func Load(path string) []Entry {
	list, _ := read(path)

	return list
}

// read is Load that tells why there is no list.
func read(path string) ([]Entry, error) {
	var list []Entry
	if err := statefile.Read(path, maxFileSize, &list); err != nil {
		return nil, err
	}

	var entries []Entry
	seen := map[string]bool{}
	for _, entry := range list {
		if !videoID.MatchString(entry.ID) || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true

		entry.Title, entry.Channel = clip(entry.Title), clip(entry.Channel)
		if entry.Duration < 0 || entry.Duration > 1e7 {
			entry.Duration = 0
		}
		entries = append(entries, entry)
	}

	if len(entries) > MaxLimit {
		entries = entries[:MaxLimit]
	}

	return entries, nil
}

// clip cuts text to maxTextLen characters.
func clip(text string) string {
	if utf8.RuneCountInString(text) <= maxTextLen {
		return text
	}

	return string([]rune(text)[:maxTextLen])
}

// Has reports whether the video with id is in the list.
func Has(entries []Entry, id string) bool {
	for _, entry := range entries {
		if entry.ID == id {
			return true
		}
	}

	return false
}

// Add puts entry first. It reports false, and changes nothing, when the video
// is not there yet and the list has limit videos or more. A video that is there is left as it is.
func Add(entries []Entry, entry Entry, limit int) ([]Entry, bool) {
	if Has(entries, entry.ID) {
		return entries, true
	}
	if len(entries) >= limit {
		return entries, false
	}

	return append([]Entry{entry}, entries...), true
}

// Remove drops the video with id.
func Remove(entries []Entry, id string) []Entry {
	out := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if entry.ID != id {
			out = append(out, entry)
		}
	}

	return out
}

var merger = statefile.List[Entry]{
	ID:    func(e Entry) string { return e.ID },
	Equal: func(a, b Entry) bool { return a == b },
}

// Sync saves the changes between base and entries, and returns the list with
// what other windows changed in the file. base is the list as it was last
// loaded or synced.
//
// The list in memory repairs a file that is broken. A file that cannot be read
// is left alone, and gives an error.
func Sync(path string, base, entries []Entry) ([]Entry, error) {
	defer statefile.Lock(path)()

	saved, err := read(path)
	if errors.Is(err, statefile.ErrBroken) {
		saved = base
	} else if err != nil {
		return nil, err
	}

	merged := merger.Merge(base, entries, saved)

	return merged, Save(path, merged)
}

// Save writes the list to path, for the user only. It writes a new file and
// renames it, so a crash leaves the old one whole.
func Save(path string, entries []Entry) error {
	if path == "" {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(path), "later-*.tmp")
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
