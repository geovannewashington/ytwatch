package statefile

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type entry struct {
	id    string
	value int
}

var list = List[entry]{
	ID:    func(e entry) string { return e.id },
	Equal: func(a, b entry) bool { return a == b },
}

func TestMergeKeepsTheChangesOfBothWindows(t *testing.T) {
	base := []entry{{"a", 1}, {"b", 1}, {"c", 1}, {"d", 1}}
	mine := []entry{{"new", 1}, {"a", 1}, {"b", 2}, {"d", 5}}   // c removed, b and d changed
	disk := []entry{{"other", 1}, {"a", 9}, {"b", 1}, {"c", 1}} // d removed, a changed

	got := list.Merge(base, mine, disk)
	want := []entry{{"new", 1}, {"other", 1}, {"a", 9}, {"b", 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLockWaitsForTheOtherWindowButNotForever(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")

	unlock := Lock(path)
	time.AfterFunc(50*time.Millisecond, unlock)
	start := time.Now()
	second := Lock(path)
	if waited := time.Since(start); waited < 30*time.Millisecond || waited > lockWait {
		t.Errorf("waited %v for a lock that was held for 50ms", waited)
	}

	start = time.Now()
	Lock(path)() // still held by second
	if waited := time.Since(start); waited < lockWait || waited > 4*lockWait {
		t.Errorf("waited %v for a lock that is never let go", waited)
	}
	second()
}

func TestReadTellsAMissingFileFromABrokenOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.json")
	var list []int

	if err := Read(path, 100, &list); err != nil || list != nil {
		t.Errorf("missing: %v, %v", list, err)
	}

	for text, broken := range map[string]bool{"[1,2]": false, "": true, "[1,": true} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Read(path, 100, &list); errors.Is(err, ErrBroken) != broken {
			t.Errorf("%q: %v", text, err)
		}
	}

	if err := Read(t.TempDir(), 100, &list); err == nil || errors.Is(err, ErrBroken) {
		t.Errorf("a file that cannot be read may be fine: %v", err)
	}
}
