package screen

import (
	"context"
	"testing"
	"time"
)

func TestCachedAsksTheWindowSystemOnceAMinute(t *testing.T) {
	t.Setenv("SWAYSOCK", "/tmp/none")
	calls := 0
	old := run
	run = func(context.Context, string, ...string) []byte {
		calls++

		return []byte(`[{"active":true,"scale":1,"rect":{"width":2560,"height":1440}}]`)
	}
	t.Cleanup(func() { run = old; cachedAt = time.Time{} })
	cachedAt = time.Time{}

	if got := Cached(); got != 1440 {
		t.Fatalf("height = %d", got)
	}
	Cached()
	Cached()
	if calls != 1 {
		t.Errorf("the window system was asked %d times, want 1", calls)
	}

	cachedAt = time.Now().Add(-2 * cacheFor)
	Cached()
	if calls != 2 {
		t.Errorf("after a minute it asks again, calls = %d", calls)
	}
}
