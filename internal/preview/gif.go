package preview

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

const (
	maxGIFBytes = 10 << 20

	// The images of the comments have their own ids in the terminal, after the
	// one of the thumbnail: a still picture for each comment near the screen,
	// and the frames of the one that moves.
	gifStillID = kittyID + 1
	gifFrameID = gifStillID + MaxGIFStills

	// MaxGIFStills is how many still pictures the terminal keeps.
	MaxGIFStills = 24
	// MaxGIFFrames is the most frames that a moving picture is drawn with.
	MaxGIFFrames = 64
)

// GIFFrame is one picture of a GIF, ready to be drawn.
type GIFFrame struct {
	// Lines are the text that shows the picture.
	Lines []string
	// Delay is how long it stays.
	Delay time.Duration

	id   int
	data string // the pixels for a terminal with the kitty protocol
}

// GIFCells is how many cells a GIF of w by h pixels takes, at most maxCols by
// maxRows, in cells of cellW by cellH pixels.
func GIFCells(w, h, cellW, cellH, maxCols, maxRows int) (cols, rows int) {
	return fitCells(w, h, cellW, cellH, maxCols, min(maxRows, len(rowDiacritics)))
}

// HalfBlockGIF draws the GIF at path with half-block characters in cols by rows
// cells, with at most limit frames.
func HalfBlockGIF(path string, cols, rows, limit int) ([]GIFFrame, error) {
	pictures, err := readGIF(path, cols, rows*2, limit)
	if err != nil {
		return nil, err
	}

	frames := make([]GIFFrame, len(pictures))
	for i, p := range pictures {
		frames[i] = GIFFrame{Lines: halfBlockLines(p.image, cols, rows, ""), Delay: p.delay}
	}

	return frames, nil
}

// StillGIF draws the first frame of the GIF at path in cols by rows cells. slot
// is its place among the still pictures, from 0 to MaxGIFStills-1: a new one in
// the same slot replaces the old one.
func (k *Kitty) StillGIF(path string, cols, rows, slot int) ([]GIFFrame, error) {
	return k.gifFrames(path, cols, rows, 1, gifStillID+slot)
}

// MovingGIF draws the frames of the GIF at path in cols by rows cells. The
// terminal has the frames of one GIF at a time.
func (k *Kitty) MovingGIF(path string, cols, rows int) ([]GIFFrame, error) {
	return k.gifFrames(path, cols, rows, MaxGIFFrames, gifFrameID)
}

// gifFrames makes each frame an image of its own, with the ids from firstID.
// Moving to the next frame is then only another colour of the placeholders, so
// it works in terminals without the animations of the protocol too.
func (k *Kitty) gifFrames(path string, cols, rows, limit, firstID int) ([]GIFFrame, error) {
	cellW, cellH := k.cell()

	pictures, err := readGIF(path, cols*cellW, rows*cellH, limit)
	if err != nil {
		return nil, err
	}

	frames := make([]GIFFrame, len(pictures))
	for i, p := range pictures {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, p.image); err != nil {
			return nil, err
		}

		id := firstID + i
		frames[i] = GIFFrame{
			Lines: placeholderLines(id, cols, rows, 0),
			Delay: p.delay,
			id:    id,
			data:  k.transmission(id, encoded.Bytes(), cols, rows),
		}
	}

	return frames, nil
}

var errOldGIF = errors.New("the comments of this GIF are closed")

// GIFTurn is the number to give to SendGIF. DeleteGIFs makes it useless.
func (k *Kitty) GIFTurn() int {
	k.gifMu.Lock()
	defer k.gifMu.Unlock()

	return k.gifTurn
}

// SendGIF sends the pixels of frames to the terminal and forgets them. It may
// run in another goroutine: each frame is one write, and the screen can be
// drawn between two of them. It stops when the turn is over, as other comments
// then use the same images.
func (k *Kitty) SendGIF(turn int, frames []GIFFrame) error {
	for i := range frames {
		if err := k.sendFrame(turn, &frames[i]); err != nil {
			return err
		}
	}

	return nil
}

func (k *Kitty) sendFrame(turn int, f *GIFFrame) error {
	k.gifMu.Lock()
	defer k.gifMu.Unlock()

	if turn != k.gifTurn {
		return errOldGIF
	}
	if _, err := k.w.Write([]byte(f.data)); err != nil {
		return err
	}
	f.data = ""

	if k.gifIDs == nil {
		k.gifIDs = map[int]bool{}
	}
	k.gifIDs[f.id] = true

	return nil
}

// DeleteGIFs removes the pictures of the comments from the terminal.
func (k *Kitty) DeleteGIFs() {
	k.gifMu.Lock()
	defer k.gifMu.Unlock()

	for id := range k.gifIDs {
		_, _ = k.w.Write([]byte(k.escape(fmt.Sprintf("a=d,d=I,i=%d,q=2", id))))
	}
	k.gifIDs = nil
	k.gifTurn++
}

func readGIF(path string, w, h, limit int) ([]picture, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return decodeAnimation(data, w, h, limit)
}

// DownloadGIF saves the picture of a comment in the folder of the thumbnails,
// where old files are deleted, and returns its path. The address was checked
// when the comment was read. Its query is a signature that changes, so it is
// not part of the name of the file.
func DownloadGIF(ctx context.Context, address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256([]byte(u.Path))
	destination := filepath.Join(cacheDir, "gif-"+hex.EncodeToString(sum[:12])+".webp")
	if info, err := os.Stat(destination); err == nil && info.Size() > 0 {
		return destination, nil
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) ytwatch/1.0")

	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("image server returned %s", response.Status)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxGIFBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > maxGIFBytes {
		return "", errors.New("the GIF is too big")
	}

	return destination, writeImage(destination, data)
}

// writeImage writes a file of the cache in one step: two downloads of the same
// picture can run at the same time, and neither may see half a file.
func writeImage(destination string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}

	file, err := os.CreateTemp(filepath.Dir(destination), "gif-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name()) // after the rename this does nothing

	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	return os.Rename(file.Name(), destination)
}
