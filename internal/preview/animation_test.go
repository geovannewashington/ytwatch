package preview

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tinyGIF is an animated WebP of 16 by 12 pixels: a red frame and a green one,
// 0.1 seconds each.
func tinyGIF(t *testing.T) []byte {
	t.Helper()

	data, err := base64.StdEncoding.DecodeString(
		"UklGRoQAAABXRUJQVlA4WAoAAAACAAAADwAACwAAQU5JTQYAAAD/////AABBTk1GKAAAAAAAAAAAAA8AAAsAAGQAAAJWUDhMDwAAAC8PwAIABxD9j/4HIqL/" +
			"AQBBTk1GKAAAAAAAAAAAAA8AAAsAAGQAAABWUDhMDwAAAC8PwAIAB9D/iP4HIqL/AQA=")
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func TestDecodeAnimationReadsTheFramesInOrder(t *testing.T) {
	got, err := decodeAnimation(tinyGIF(t), 8, 6, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("%d frames, %v", len(got), err)
	}

	for i, want := range []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}} {
		if c := got[i].image.RGBAAt(3, 3); c != want || got[i].delay != 100*time.Millisecond {
			t.Errorf("frame %d is %v for %v, want %v", i, c, got[i].delay, want)
		}
	}
	if size := got[0].image.Bounds().Size(); size != image.Pt(8, 6) {
		t.Errorf("size = %v", size)
	}
}

func TestFewerFramesTakeTheSameTime(t *testing.T) {
	data := tinyGIF(t)

	still, err := decodeAnimation(data, 8, 6, 1)
	if err != nil || len(still) != 1 || still[0].image.RGBAAt(0, 0) != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("the still picture is the first frame: %d, %v", len(still), err)
	}

	// Four frames in at most two pictures: each stays twice as long.
	frames := data[bytes.Index(data, []byte("ANMF")):]
	four, err := decodeAnimation(append(bytes.Clone(data), frames...), 8, 6, 2)
	if err != nil || len(four) != 2 || four[0].delay != 200*time.Millisecond {
		t.Errorf("%d pictures, %v", len(four), err)
	}
}

func TestShortFramesKeepTheSpeed(t *testing.T) {
	data := tinyGIF(t)
	first := bytes.Index(data, []byte("ANMF"))
	frames := bytes.Clone(data[first:])
	data = append(data, append(frames, frames...)...) // six frames
	for at := first; at >= 0 && at < len(data); at += len(frames) / 2 {
		data[at+8+12] = 30 // milliseconds
	}

	got, err := decodeAnimation(data, 8, 6, 10)
	total := time.Duration(0)
	for _, p := range got {
		total += p.delay
	}
	if err != nil || len(got) != 3 || total != 180*time.Millisecond {
		t.Errorf("%d pictures for %v, %v", len(got), total, err)
	}
}

func TestDecodeAnimationRefusesBrokenFiles(t *testing.T) {
	good := tinyGIF(t)

	huge := bytes.Clone(good)
	copy(huge[24:], []byte{255, 255, 255, 255, 255, 255}) // the size of the canvas
	outside := bytes.Clone(good)
	outside[bytes.Index(good, []byte("ANMF"))+8] = 200 // the place of the frame
	lying := bytes.Clone(good)
	lying[bytes.Index(good, []byte("ANMF"))+8+6] = 3 // the width of the frame

	for name, data := range map[string][]byte{
		"empty": nil, "text": []byte("not a picture at all"), "cut": good[:60], "huge": huge, "outside": outside, "lying": lying,
	} {
		if got, err := decodeAnimation(data, 8, 6, 10); err == nil {
			t.Errorf("%s: %d frames and no error", name, len(got))
		}
	}

	// No length of a real file may make it fail in another way.
	for n := range good {
		_, _ = decodeAnimation(good[:n], 8, 6, 10)
	}
}

func TestLossyColorsUseTheWholeRange(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 2, 1), image.YCbCrSubsampleRatio444)
	img.Y[0], img.Y[1] = 16, 235
	for i := range img.Cb {
		img.Cb[i], img.Cr[i] = 128, 128
	}

	out := webpColors(img)
	if c := out.At(0, 0); c != (color.NRGBA{0, 0, 0, 255}) {
		t.Errorf("black is %v", c)
	}
	if c := out.At(1, 0); c != (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("white is %v", c)
	}
}

func TestKittyGIFsHaveTheirOwnImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tiny.webp")
	if err := os.WriteFile(path, tinyGIF(t), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	k := testKitty(&out, false)

	still, err := k.StillGIF(path, 4, 2, 3)
	if err != nil || len(still) != 1 || len(still[0].Lines) != 2 {
		t.Fatalf("still = %v, %v", still, err)
	}
	moving, err := k.MovingGIF(path, 4, 2)
	if err != nil || len(moving) != 2 {
		t.Fatalf("moving = %v, %v", moving, err)
	}
	if out.Len() != 0 {
		t.Error("drawing a GIF must not write to the terminal yet")
	}
	if err := k.SendGIF(k.GIFTurn(), append(still, moving...)); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"i=46,", "i=67,", "i=68,"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no image %q was sent", want)
		}
	}
	if strings.Contains(out.String(), "i=42,") {
		t.Error("the thumbnail must stay")
	}
	if moving[0].Lines[0] == moving[1].Lines[0] {
		t.Error("the frames must show different images")
	}

	out.Reset()
	k.DeleteGIFs()
	if n := strings.Count(out.String(), "a=d,d=I"); n != 3 {
		t.Errorf("%d images were deleted, want 3", n)
	}
}

func TestALateGIFIsNotSent(t *testing.T) {
	var out bytes.Buffer
	k := testKitty(&out, false)

	turn := k.GIFTurn()
	k.DeleteGIFs()
	if err := k.SendGIF(turn, []GIFFrame{{id: 46, data: "pixels"}}); err == nil || out.Len() != 0 {
		t.Errorf("other comments use the image now: %v, %q", err, out.String())
	}
}
