package download

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/geovannewashington/ytwatch/internal/statefile"
)

// Entry is a download that has not finished. The queue file keeps it, so the
// download can go on after ytwatch or the computer was turned off: yt-dlp
// continues from the partial file that it left in the download folder.
type Entry struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	AudioOnly bool   `json:"audio_only,omitempty"`
	Quality   string `json:"quality,omitempty"`
	Format    string `json:"format,omitempty"`
}

// QueuePath returns $XDG_STATE_HOME/ytwatch/downloads, or
// ~/.local/state/ytwatch/downloads.
func QueuePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}

	return filepath.Join(dir, "ytwatch", "downloads")
}

// LoadQueue reads the unfinished downloads. A missing or broken file gives none.
func LoadQueue(path string) []Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var entries []Entry
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}

	return entries
}

// Enqueue adds e, replacing an entry for the same video. It does nothing when
// path is empty.
func Enqueue(path string, e Entry) error {
	defer statefile.Lock(path)()

	entries := slices.DeleteFunc(LoadQueue(path), func(o Entry) bool { return o.ID == e.ID })
	return saveQueue(path, append(entries, e))
}

// Dequeue removes the entry of the video with id.
func Dequeue(path, id string) error {
	defer statefile.Lock(path)()

	entries := LoadQueue(path)
	kept := slices.DeleteFunc(slices.Clone(entries), func(o Entry) bool { return o.ID == id })
	if len(kept) == len(entries) {
		return nil
	}

	return saveQueue(path, kept)
}

// saveQueue writes to a temporary file and renames it, so a power cut cannot
// leave half a file.
func saveQueue(path string, entries []Entry) error {
	if path == "" {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}
