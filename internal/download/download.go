// Package download saves videos or their audio with yt-dlp.
package download

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/screen"
)

// fileTemplate keeps names short: the title is cut to 150 bytes.
const fileTemplate = "%(title).150B.%(ext)s"

// partialDir holds the unfinished files, in one folder for each video. Final
// names have no video id, so videos with the same title would otherwise share
// a partial file, and one could resume the other's. The finished file is made
// in its "out" folder first, and moved to the download folder by moveInto.
func partialDir(dir, url string) string {
	sum := sha256.Sum256([]byte(url))

	return filepath.Join(dir, ".partial", hex.EncodeToString(sum[:6]))
}

// Discard deletes what a download of url left in the download folder: the
// partial files of a download that was stopped or that failed.
func Discard(cfg config.Config, url string) error {
	dir, err := ExpandDir(cfg.Download.Dir)
	if err != nil {
		return err
	}

	err = os.RemoveAll(partialDir(dir, url))
	_ = os.Remove(filepath.Join(dir, ".partial")) // only when it is empty

	return err
}

// moveInto moves the finished file src into dir and returns its new path. It
// never replaces a file: a video with the same title gets " (2)", " (3)" and
// so on, so it is not lost.
func moveInto(src, dir string) (string, error) {
	base := filepath.Base(src)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		dst := filepath.Join(dir, name)

		// A hard link fails when dst exists, which makes this safe against a
		// file that appears at the same time.
		err := os.Link(src, dst)
		switch {
		case err == nil:
			_ = os.Remove(src)
			return dst, nil
		case errors.Is(err, fs.ErrExist):
			continue
		}

		// Some file systems have no hard links.
		if _, statErr := os.Lstat(dst); statErr == nil {
			continue
		}
		if renameErr := os.Rename(src, dst); renameErr != nil {
			return "", renameErr
		}

		return dst, nil
	}

	return "", errors.New("too many files with the same name")
}

// audioFormat prefers m4a, which most players handle, and needs no ffmpeg.
const audioFormat = "bestaudio[format_note*=original][ext=m4a]/bestaudio[format_note*=original]/bestaudio[ext=m4a]/bestaudio"

// progressPrefix marks the progress lines that yt-dlp prints on stdout.
const progressPrefix = "ytwatch-progress "

// ExpandDir turns a leading ~ into the home directory.
func ExpandDir(dir string) (string, error) {
	if dir != "~" && !strings.HasPrefix(dir, "~/") {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, strings.TrimPrefix(dir, "~")), nil
}

// buildArgs returns the yt-dlp arguments. User arguments come last so they
// can override the defaults, for example -f.
func buildArgs(url, dir string, cfg config.Config, opts Options, screenHeight int) []string {
	args := []string{
		"--no-playlist", "--no-warnings", "--quiet",
		// --print makes yt-dlp skip the download unless told otherwise.
		"--no-simulate", "--print", "after_move:filepath",
		"--progress", "--newline", "--color", "never",
		"--progress-template", "download:" + progressPrefix + "%(progress._percent_str)s",
		"-P", filepath.Join(partialDir(dir, url), "out"), "-P", "temp:" + partialDir(dir, url),
		"-o", fileTemplate,
	}

	if opts.AudioOnly {
		format := pick(opts.Format, cfg.Download.AudioFormat, config.AudioFormats)
		args = append(args, "-f", audioFormat)
		if format != "m4a" {
			args = append(args, "-x", "--audio-format", format)
		}
	} else {
		format := pick(opts.Format, cfg.Download.VideoFormat, config.VideoFormats)
		args = append(args, "-f", quality.Format(opts.Quality, screenHeight),
			"--merge-output-format", format)
		if format == "mp4" {
			// Keep the best height, then prefer H.264 and AAC: YouTube's
			// default pick (AV1 or VP9) does not play everywhere.
			args = append(args, "-S", "res,vcodec:h264,acodec:aac")
		}
	}

	if cfg.MPV.CookiesFromBrowser != "" {
		args = append(args, "--cookies-from-browser", cfg.MPV.CookiesFromBrowser)
	} else {
		// The default clients are refused on the address of many VPNs.
		args = append(args, "--extractor-args", "youtube:player_client=default,web_embedded")
	}

	args = append(args, cfg.Download.Args...)

	return append(args, "--", url)
}

// pick returns chosen when it is one of allowed, else fallback. The queue file
// can hold any text, and it must never reach yt-dlp as an option.
func pick(chosen, fallback string, allowed []string) string {
	if slices.Contains(allowed, chosen) {
		return chosen
	}

	return fallback
}

// Options are the choices made in the interface for one download.
type Options struct {
	AudioOnly bool
	// Quality is a level of package quality; empty or "best" has no limit.
	Quality string
	// Format is the file type chosen for this download. It is used only when
	// the config lists it; empty is the config's video_format or audio_format.
	Format string
	// Progress, when set, receives the percent (0-100) of the file that yt-dlp
	// is downloading. A video and its audio are two files, so it can go back.
	Progress *atomic.Int32
}

// Run downloads v and returns the path of the saved file. It blocks until
// yt-dlp ends, and stops it when ctx is cancelled.
func Run(ctx context.Context, v media.Video, cfg config.Config, opts Options) (string, error) {
	if v.IsPlaylist() {
		return "", errors.New("playlists cannot be downloaded: open it and download its videos")
	}

	if v.IsCurrentlyLive() || v.IsUpcoming() {
		return "", errors.New("live and upcoming streams cannot be downloaded")
	}

	url := v.CanonicalURL()
	if url == "" {
		return "", errors.New("this result has no downloadable URL")
	}

	dir, err := ExpandDir(cfg.Download.Dir)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create download folder: %w", err)
	}

	cmd := exec.CommandContext(ctx, "yt-dlp", buildArgs(url, dir, cfg, opts, screen.Cached())...)
	// SIGINT lets yt-dlp save its state and keep the partial file, so the
	// download can be resumed. It is killed if it does not stop in time.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 5 * time.Second

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}

	if err := cmd.Start(); err != nil {
		return "", err
	}

	path := readOutput(out, opts.Progress)
	defer func() {
		// Empty once the video is saved; a paused one keeps its files.
		_ = os.Remove(filepath.Join(partialDir(dir, url), "out"))
		_ = os.Remove(partialDir(dir, url))
		_ = os.Remove(filepath.Join(dir, ".partial"))
	}()

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}

		return "", errors.New(failureReason(stderr.String(), err))
	}

	if path == "" {
		return "", nil
	}

	return moveInto(path, dir)
}

// readOutput reads yt-dlp's stdout until it ends. It reports the progress
// lines and returns the last other line, the path of the saved file.
func readOutput(r io.Reader, progress *atomic.Int32) string {
	var path string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		rest, ok := strings.CutPrefix(line, progressPrefix)
		if !ok {
			if line != "" {
				path = line
			}
			continue
		}

		if percent, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(rest), "%"), 64); err == nil && progress != nil {
			progress.Store(int32(min(max(percent, 0), 100)))
		}
	}

	return path
}

// failureReason picks the last "ERROR:" line of yt-dlp's output.
func failureReason(stderr string, err error) string {
	lines := strings.Split(stderr, "\n")

	for i := len(lines) - 1; i >= 0; i-- {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "ERROR:"); ok {
			reason := strings.TrimSpace(rest)
			if strings.Contains(reason, "Sign in to confirm") {
				return "YouTube blocked yt-dlp; set cookies_from_browser under [mpv] in config.toml"
			}

			return reason
		}
	}

	return err.Error()
}
