package youtube

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestASignInPageIsToldApart(t *testing.T) {
	page := `var ytInitialPlayerResponse = {"playabilityStatus":{"status":"LOGIN_REQUIRED"}};`
	if _, err := parseWatchPage([]byte(page), "h5LzbfKUomI"); !errors.Is(err, errSignInWanted) {
		t.Errorf("err = %v", err)
	}
}

func TestTheWatchPagesArePausedOnlyWhenAPublicVideoIsRefusedToo(t *testing.T) {
	oldFetch := fetchResultsPage
	t.Cleanup(func() { fetchResultsPage, watchGate = oldFetch, botGate{} })

	const refused = `var ytInitialPlayerResponse = {"playabilityStatus":{"status":"LOGIN_REQUIRED"}};`
	const public = `var ytInitialPlayerResponse = {"videoDetails":{"videoId":"` + publicVideo + `","title":"T"}};`

	for name, blocked := range map[string]bool{"private videos": false, "a blocked address": true} {
		watchGate = botGate{}
		fetchResultsPage = func(_ context.Context, address string, _ locale.Locale) ([]byte, error) {
			if !blocked && strings.Contains(address, publicVideo) {
				return []byte(public), nil
			}
			return []byte(refused), nil
		}

		for i := range botLimit {
			if watchGate.closed(time.Now()) {
				t.Errorf("%s: paused after %d refusals", name, i)
			}
			_, _ = fetchWatchDetail(context.Background(), media.Video{ID: "private0001"}, locale.Locale{})
		}
		if watchGate.closed(time.Now()) != blocked {
			t.Errorf("%s: paused = %v", name, !blocked)
		}
		if watchGate.closed(time.Now().Add(botPause)) {
			t.Errorf("%s: still paused after botPause", name)
		}
	}
}

func TestOnlyRefusalsInARowCount(t *testing.T) {
	var gate botGate
	for range botLimit - 1 {
		gate.record(errSignInWanted)
	}
	gate.record(nil) // a page that works starts the count again
	gate.record(errors.New("timeout"))

	for i := range botLimit {
		if got := gate.record(errSignInWanted); got != (i == botLimit-1) {
			t.Errorf("refusal %d: suspect = %v", i+1, got)
		}
	}
}
