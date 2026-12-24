package later

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddPutsTheNewestFirstAndStopsAtTheDefaultLimit(t *testing.T) {
	var list []Entry
	for i := 0; i < DefaultLimit; i++ {
		var ok bool
		list, ok = Add(list, Entry{ID: "video" + strings.Repeat("a", i+1)}, DefaultLimit)
		if !ok {
			t.Fatalf("video %d was refused", i)
		}
	}
	if list[0].ID != "video"+strings.Repeat("a", DefaultLimit) {
		t.Errorf("the newest is not first: %q", list[0].ID)
	}

	same, ok := Add(list, Entry{ID: list[3].ID}, DefaultLimit)
	if !ok || len(same) != DefaultLimit {
		t.Error("a video that is there is not added twice, and is not refused")
	}

	full, ok := Add(list, Entry{ID: "one_more_id"}, DefaultLimit)
	if ok || len(full) != DefaultLimit || Has(full, "one_more_id") {
		t.Error("an 11th video must be refused")
	}

	if got := Remove(list, list[0].ID); len(got) != DefaultLimit-1 || Has(got, list[0].ID) {
		t.Error("Remove did not remove it")
	}
}

func TestSaveAndLoadRoundTripPrivatelyAndLoadSkipsWhatIsNotSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "later.json")
	want := []Entry{{ID: "abcdefghijk", Title: "A", Channel: "C", Duration: 90, Short: true, Added: 5}}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file must be private: %v %v", info, err)
	}
	if got := Load(path); len(got) != 1 || got[0] != want[0] {
		t.Errorf("Load = %+v", got)
	}

	bad := `[{"id":"../../etc"},{"id":"abcdefghijk","title":"ok"},{"id":"abcdefghijk","title":"again"},{"id":"zzzzzzzzzzz","duration":-4}]`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Load(path)
	if len(got) != 2 || got[0].Title != "ok" || got[1].Duration != 0 {
		t.Errorf("Load of a bad file = %+v", got)
	}

	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Load(path); len(got) != 0 {
		t.Errorf("a broken file has no videos, got %+v", got)
	}
	if got := Load(""); got != nil {
		t.Error("no path, no list")
	}
}
