package player

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneStreamsDeletesOldLookupsAndUnfinishedOnes(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	stale := time.Now().Add(-5 * time.Minute)
	for name, at := range map[string]time.Time{
		"old-a.json":       old,
		"fresh-b.json":     time.Now(),
		"dead-c.json.part": stale,
		"live-d.json.part": time.Now(),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(path, at, at)
	}

	pruneStreams(dir)

	for name, want := range map[string]bool{"old-a.json": false, "fresh-b.json": true, "dead-c.json.part": false, "live-d.json.part": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: exists = %v, want %v", name, err == nil, want)
		}
	}
}
