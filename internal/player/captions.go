package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/geovannewashington/ytwatch/internal/captions"
)

const (
	// maxLookupSize bounds the saved answer of yt-dlp that is read again.
	maxLookupSize = 32 << 20
	// maxCaptionSize bounds one caption file.
	maxCaptionSize = 4 << 20
	// captionTimeout bounds the download of the captions of a video.
	captionTimeout = 15 * time.Second
)

// autoSuffix follows the name of a track of automatic captions.
const autoSuffix = " (auto-generated)"

// cleanLookup rewrites the answer of yt-dlp in the file: the automatic captions
// are rolling, so each is downloaded, cleaned (see package captions) and given
// to mpv inside the answer, where mpv's ytdl_hook reads it as the text of the
// subtitle ("data") instead of an address. Any failure leaves the file as it
// was, and mpv then downloads the captions itself.
func cleanLookup(ctx context.Context, path string) {
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxLookupSize {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}

	fixed, changed := fixLookup(ctx, data, downloadCaption)
	if !changed {
		return
	}
	_ = os.WriteFile(path, fixed, 0o600)
}

// fixLookup is cleanLookup on the bytes, with fetch to read a caption address.
func fixLookup(ctx context.Context, data []byte, fetch func(context.Context, string) (string, error)) ([]byte, bool) {
	var answer map[string]json.RawMessage
	if json.Unmarshal(data, &answer) != nil || answer["requested_subtitles"] == nil {
		return data, false
	}

	var tracks map[string]map[string]json.RawMessage
	if json.Unmarshal(answer["requested_subtitles"], &tracks) != nil {
		return data, false
	}

	changed := false
	toFetch := map[string]string{} // language -> address of the captions to clean
	for lang, track := range tracks {
		var address, ext string
		_ = json.Unmarshal(track["url"], &address)
		_ = json.Unmarshal(track["ext"], &ext)

		// A translation made by YouTube ("tlang") is refused with HTTP 429 almost
		// always, so it would be a track that shows nothing. The track of the
		// language of the speech is the one that works.
		if strings.Contains(address, "tlang=") {
			delete(tracks, lang)
			changed = true
			continue
		}

		// Only the automatic captions roll: the ones a person wrote are not touched.
		if !strings.Contains(address, "kind=asr") {
			continue
		}

		// The track in the language of the speech is "(Original)" in YouTube's own
		// words, and any other automatic track is "(auto-generated)". The data of
		// the track no longer has the address that tells it is automatic, so the
		// name says it.
		var name string
		if json.Unmarshal(track["name"], &name) == nil && name != "" &&
			!strings.HasSuffix(name, " (Original)") && !strings.Contains(name, "auto-generated") {
			if label, err := json.Marshal(name + autoSuffix); err == nil {
				track["name"] = label
				tracks[lang] = track
				changed = true
			}
		}
		if ext != "vtt" && ext != "srt" {
			continue
		}

		toFetch[lang] = address
	}

	// The captions are downloaded together, so that a slow or refusing YouTube
	// costs one wait for the video and not one for each track.
	texts := make(map[string]string, len(toFetch))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for lang, address := range toFetch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if text, err := fetch(ctx, address); err == nil {
				mu.Lock()
				texts[lang] = text
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	for lang, text := range texts {
		clean, ok := captions.Unroll(text)
		if !ok {
			continue
		}

		// mpv puts the text in a data: address and decodes it, so a % must be
		// written as %25 or it would be read as an escape.
		encoded, err := json.Marshal(strings.ReplaceAll(clean, "%", "%25"))
		if err != nil {
			continue
		}
		track := tracks[lang]
		track["data"] = encoded
		delete(track, "url")
		changed = true
	}

	// "pt" and "pt-orig" are often the same file: one entry in the menu is
	// enough, and it is the one that says it is the original.
	for lang, track := range tracks {
		other, isOrig := strings.CutSuffix(lang, "-orig")
		if isOrig && string(tracks[other]["data"]) != "" && string(track["data"]) == string(tracks[other]["data"]) {
			delete(tracks, other)
		}
	}
	if !changed {
		return data, false
	}

	var err error
	if answer["requested_subtitles"], err = json.Marshal(tracks); err != nil {
		return data, false
	}
	out, err := json.Marshal(answer)
	if err != nil {
		return data, false
	}

	return out, true
}

// downloadCaption reads a caption file from YouTube. The address comes from the
// answer of yt-dlp, and only an https address of YouTube is followed.
func downloadCaption(ctx context.Context, address string) (string, error) {
	if !youTubeAddress(address) {
		return "", errors.New("not a YouTube address")
	}

	ctx, cancel := context.WithTimeout(ctx, captionTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}

	client := &http.Client{CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if !youTubeAddress(req.URL.String()) {
			return errors.New("redirect away from YouTube")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("captions: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCaptionSize+1))
	if err != nil || len(body) > maxCaptionSize {
		return "", errors.New("captions: unreadable or too big")
	}

	return string(body), nil
}

// youTubeAddress reports whether address is an https address on youtube.com.
func youTubeAddress(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" {
		return false
	}

	host := strings.ToLower(u.Hostname())

	return host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")
}
