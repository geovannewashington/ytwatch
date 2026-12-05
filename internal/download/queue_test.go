package download

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestQueueRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "downloads")
	a := Entry{ID: "aaaaaa", Title: "A", URL: "https://youtu.be/aaaaaa"}
	b := Entry{ID: "bbbbbb", Title: "B", AudioOnly: true, Quality: "720p"}

	for _, e := range []Entry{a, b, a} { // the repeated one must not duplicate
		if err := Enqueue(path, e); err != nil {
			t.Fatal(err)
		}
	}
	if got := LoadQueue(path); !reflect.DeepEqual(got, []Entry{b, a}) {
		t.Fatalf("got %+v", got)
	}

	if err := Dequeue(path, "aaaaaa"); err != nil {
		t.Fatal(err)
	}
	if err := Dequeue(path, "missing"); err != nil {
		t.Fatal(err)
	}
	if got := LoadQueue(path); !reflect.DeepEqual(got, []Entry{b}) {
		t.Fatalf("got %+v", got)
	}

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("queue file should be private: %v %v", info, err)
	}
}

func TestQueueIgnoresBrokenAndEmptyPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "downloads")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadQueue(path); got != nil {
		t.Fatalf("got %+v", got)
	}
	if err := Enqueue("", Entry{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	if got := LoadQueue(""); got != nil {
		t.Fatalf("got %+v", got)
	}
}
