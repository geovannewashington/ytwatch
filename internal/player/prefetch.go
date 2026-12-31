package player

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/geovannewashington/ytwatch/internal/captions"
	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// Before mpv plays a video, yt-dlp looks up its streams, which takes seconds
// with a black window. Prefetch makes that lookup while the video is only
// selected, and keeps the answer in a file. When mpv runs the lookup program
// (script-opts ytdl_hook-ytdl_path), a small script gives it the saved answer
// instead, if there is a fresh one, and runs yt-dlp as usual if not. While the
// answer is still being made (a .part file is there) the script waits for it,
// up to 10 s, because that is shorter than a new lookup. A lookup that takes
// longer, or one that was cut off by a crash, is made again by mpv.

// streamMaxAge is how long a saved lookup is used. The stream addresses stay
// valid for hours, so this is far inside that.
const streamMaxAge = 20 * time.Minute

// maxSavedStreams is how many lookups are kept; each is a few hundred KB.
const maxSavedStreams = 8

// lookupScript is the lookup program of mpv. It reads the video ID from the
// last argument, the address, and only trusts it when it has nothing but the
// characters of an ID, so it cannot name a file outside the folder.
const lookupScript = `#!/bin/sh
for last; do :; done
id=${last##*v=}
case $id in
''|*[!A-Za-z0-9_-]*) ;;
*)
	f=$YTWATCH_STREAMS/$id-$YTWATCH_STREAMS_KEY.json
	n=0
	while [ $n -lt 300 ] && [ -n "$(find "$f.part" -mmin -1 2>/dev/null)" ]; do sleep 0.1; n=$((n+1)); done
	if [ -n "$(find "$f" -mmin -20 2>/dev/null)" ]; then exec cat "$f"; fi
	;;
esac
exec yt-dlp "$@"
`

// streamDir is a folder in the cache of the user, closed to others: a file in
// it decides which streams mpv plays.
func streamDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(base, "ytwatch", "streams")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	return dir, os.Chmod(dir, 0o700)
}

// lookupSettings are the format and the YouTube client options that mpv gives
// yt-dlp for a playback.
func lookupSettings(cfg config.Config, opts Options) (format, extractorArgs string) {
	// "configs" is never skipped: with it yt-dlp 2026.12.06 fails with "cannot
	// access local variable 'new_player_ytcfg'" for every client but the one
	// of the watch page.
	//
	// Without cookies the embedded client is asked too, as the default ones are
	// refused on the address of many VPNs. It needs the player script.
	client := "default,web_embedded"
	switch {
	case cfg.MPV.CookiesFromBrowser != "":
		client = "default,web_safari"
	case opts.WebSafari:
		client = "default,web_safari,web_embedded"
	}

	return formatFor(opts), "youtube:player_client=" + client + ";skip=translated_subs"
}

// lookupArgs are the arguments for yt-dlp that give the same answer as the
// lookup of mpv's ytdl_hook for the same settings.
func lookupArgs(cfg config.Config, opts Options) []string {
	format, extractor := lookupSettings(cfg, opts)
	args := []string{
		"--no-warnings", "-J", "--flat-playlist", "--no-playlist",
		"--sub-format", "ass/srt/best", "--write-srt",
		"--format", format, "--extractor-args", extractor,
	}
	if cfg.MPV.CookiesFromBrowser != "" {
		args = append(args, "--cookies-from-browser", cfg.MPV.CookiesFromBrowser)
	}
	// --sub-langs adds up, so "all" is only given when no language is.
	if cfg.MPV.Subtitles != "" && cfg.MPV.AutoSubtitles {
		args = append(args, "--write-auto-subs", "--sub-langs", strings.Join(captions.TrackPatterns(captionLanguages(cfg.MPV.Subtitles)), "|"))
	} else {
		args = append(args, "--sub-langs", "all")
	}

	return args
}

const lookupVersion = "captions-3\x00"

// lookupKey names the settings of a lookup, so an answer is only used for a
// playback that asks for the same.
func lookupKey(cfg config.Config, opts Options) string {
	// lookupVersion changes when what is saved in a lookup changes (the cleaned
	// captions and their names), so an older file is not used.
	sum := sha256.Sum256([]byte(lookupVersion + strings.Join(lookupArgs(cfg, opts), "\x00")))

	return hex.EncodeToString(sum[:6])
}

// ownLookup reports whether the mpv arguments of the config change how mpv asks
// yt-dlp (--ytdl-format, --ytdl-raw-options, ...). A saved lookup was made
// without them, so it is neither made nor used then.
func ownLookup(cfg config.Config) bool {
	return slices.ContainsFunc(cfg.MPV.Args, func(arg string) bool { return strings.Contains(arg, "ytdl") })
}

// Prefetch looks up the streams of a video and saves the answer for the next
// Start with the same settings. It does nothing when a fresh answer is there.
func Prefetch(ctx context.Context, v media.Video, cfg config.Config, opts Options) error {
	if !validID(v.ID) {
		return fmt.Errorf("not a video ID")
	}
	if ownLookup(cfg) {
		return nil
	}
	dir, err := streamDir()
	if err != nil {
		return err
	}

	file := filepath.Join(dir, v.ID+"-"+lookupKey(cfg, opts)+".json")
	done, err := waitTurn(ctx, file)
	if err != nil {
		return err
	}
	defer done()

	if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) < streamMaxAge {
		return nil
	}

	part := file + ".part"
	tmp, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part) // gone after the rename; on a failure it stops the waiting
	defer tmp.Close()

	cmd := exec.CommandContext(ctx, "yt-dlp", append(lookupArgs(cfg, opts), "--", v.CanonicalURL())...)
	cmd.Stdout = tmp
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, 10)
	if err := cmd.Wait(); err != nil {
		return err
	}
	tmp.Close()
	cleanLookup(ctx, part) // the automatic captions roll: mpv gets them clean

	if err := os.Rename(part, file); err != nil {
		return err
	}
	pruneStreams(dir)

	return nil
}

// turns has a channel for each file that a Prefetch writes now. It is closed at
// the end.
var turns = struct {
	sync.Mutex
	running map[string]chan struct{}
}{running: map[string]chan struct{}{}}

// waitTurn waits until no other Prefetch writes file: two of them would write
// into the same unfinished file. done lets the next one go on.
func waitTurn(ctx context.Context, file string) (done func(), err error) {
	for {
		turns.Lock()
		other, busy := turns.running[file]
		if !busy {
			mine := make(chan struct{})
			turns.running[file] = mine
			turns.Unlock()

			return func() {
				turns.Lock()
				delete(turns.running, file)
				turns.Unlock()
				close(mine)
			}, nil
		}
		turns.Unlock()

		select {
		case <-other:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// pruneStreams deletes the saved lookups that are old and the oldest of those
// beyond maxSavedStreams, and the unfinished ones that a crash left.
func pruneStreams(dir string) {
	parts, _ := filepath.Glob(filepath.Join(dir, "*.part"))
	for _, f := range parts {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) > time.Minute {
			_ = os.Remove(f)
		}
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	type saved struct {
		path string
		at   time.Time
	}

	var keep []saved
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if time.Since(info.ModTime()) > streamMaxAge {
			_ = os.Remove(f)
			continue
		}
		keep = append(keep, saved{f, info.ModTime()})
	}

	slices.SortFunc(keep, func(a, b saved) int { return b.at.Compare(a.at) })
	for _, s := range keep[min(len(keep), maxSavedStreams):] {
		_ = os.Remove(s.path)
	}
}

// useSavedStreams makes mpv ask the lookup script, which answers from what
// Prefetch saved. It returns the arguments for mpv and the environment the
// script reads, or nothing when the folder or the script cannot be made, and
// mpv then looks up the streams by itself.
func useSavedStreams(cfg config.Config, opts Options) (args, env []string) {
	if ownLookup(cfg) {
		return nil, nil
	}
	dir, err := streamDir()
	if err != nil {
		return nil, nil
	}

	script := filepath.Join(dir, "lookup.sh")
	if data, _ := os.ReadFile(script); string(data) != lookupScript {
		tmp := script + ".new"
		if os.WriteFile(tmp, []byte(lookupScript), 0o700) != nil || os.Rename(tmp, script) != nil {
			return nil, nil
		}
	}

	return []string{"--script-opts-append=ytdl_hook-ytdl_path=" + script},
		[]string{"YTWATCH_STREAMS=" + dir, "YTWATCH_STREAMS_KEY=" + lookupKey(cfg, opts)}
}
