package preview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"os"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	maxAnimationFrames = 400  // frames that are read, of a file made to be slow
	maxAnimationSide   = 1024 // the biggest side of a picture in a comment
	minFrameDelay      = 60 * time.Millisecond
	defaultFrameDelay  = 100 * time.Millisecond // browsers use it for "no delay" too
)

var errNotAnimation = errors.New("not a WebP picture")

// picture is a frame of an animation at the size it is drawn.
type picture struct {
	image *image.RGBA
	delay time.Duration
}

// decodeAnimation reads a WebP file, moving or not, scaled to w by h pixels. It
// gives at most limit frames, spread over the whole animation, so a long one
// moves less smoothly but plays to its end at the right speed.
//
// The WebP package of Go reads still pictures only. Each frame of an animation
// is one, inside a chunk with its place and time, so the frames are taken out
// and put together here.
func decodeAnimation(data []byte, w, h, limit int) (pictures []picture, err error) {
	// The bytes come from the network. A decoder that panics must not end
	// ytwatch and leave the terminal unusable.
	defer func() {
		if recover() != nil {
			pictures, err = nil, errNotAnimation
		}
	}()

	chunks, err := webpChunks(data)
	if err != nil {
		return nil, err
	}

	var canvas *image.RGBA
	var frames []chunk
	for _, c := range chunks {
		switch c.name {
		case "VP8X":
			if len(c.data) < 10 {
				return nil, errNotAnimation
			}
			width, height := uint24(c.data[4:])+1, uint24(c.data[7:])+1
			if width > maxAnimationSide || height > maxAnimationSide {
				return nil, errImageTooLarge
			}
			canvas = image.NewRGBA(image.Rect(0, 0, width, height))
		case "ANMF":
			frames = append(frames, c)
		}
	}

	if len(frames) == 0 { // a still picture
		config, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if config.Width > maxAnimationSide || config.Height > maxAnimationSide {
			return nil, errImageTooLarge
		}
		still, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}

		return []picture{{image: scaleTo(webpColors(still), w, h)}}, nil
	}
	if canvas == nil {
		return nil, errNotAnimation
	}

	frames = frames[:min(len(frames), maxAnimationFrames)]
	step := (len(frames) + limit - 1) / limit

	for i, c := range frames {
		f, err := readFrame(c.data, canvas.Bounds())
		if err != nil {
			if len(pictures) > 0 {
				break // a cut file still shows its start
			}

			return nil, err
		}

		op := draw.Over
		if !f.blend {
			op = draw.Src
		}
		draw.Draw(canvas, f.area, f.image, f.image.Bounds().Min, op)

		// A picture that is shown too shortly gets the time of the next frames
		// too, so the animation keeps its speed.
		last := len(pictures) - 1
		if i%step == 0 && (last < 0 || pictures[last].delay >= minFrameDelay) {
			pictures = append(pictures, picture{image: scaleTo(canvas, w, h)})
			if limit == 1 {
				break
			}
		}
		pictures[len(pictures)-1].delay += f.delay

		if f.dispose {
			draw.Draw(canvas, f.area, image.Transparent, image.Point{}, draw.Src)
		}
	}

	last := &pictures[len(pictures)-1]
	last.delay = max(last.delay, minFrameDelay)

	return pictures, nil
}

// imageSize is the size in pixels of the picture at path, or 0, 0. Only its
// start is read.
func imageSize(path string) (w, h int) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer file.Close()

	// The size of a moving WebP is in the first chunk, at a fixed place.
	head := make([]byte, 30)
	if n, _ := io.ReadFull(file, head); n == len(head) && string(head[8:16]) == "WEBPVP8X" {
		return uint24(head[24:]) + 1, uint24(head[27:]) + 1
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, 0
	}

	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0
	}

	return config.Width, config.Height
}

// chunk is a part of a WebP file.
type chunk struct {
	name string
	data []byte
}

// webpChunks lists the parts of a WebP file.
func webpChunks(data []byte) ([]chunk, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, errNotAnimation
	}

	return riffChunks(data[12:]), nil
}

// riffChunks splits data into its parts, and stops at one that is cut.
func riffChunks(data []byte) []chunk {
	var chunks []chunk
	for len(data) >= 8 {
		size := uint64(binary.LittleEndian.Uint32(data[4:]))
		if size > uint64(len(data)-8) {
			break
		}

		end := 8 + int(size)
		chunks = append(chunks, chunk{string(data[:4]), data[8:end]})
		data = data[min(len(data), end+int(size&1)):] // parts start at even places
	}

	return chunks
}

func uint24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// frame is one step of an animation: the part of the picture that changes.
type frame struct {
	image   image.Image
	area    image.Rectangle
	delay   time.Duration
	blend   bool // draw over what is there, or replace it
	dispose bool // clear the area before the next frame
}

// readFrame reads the data of an ANMF chunk: its place, size, time and flags,
// and then the parts of a still picture.
func readFrame(data []byte, canvas image.Rectangle) (frame, error) {
	if len(data) < 16 {
		return frame{}, errNotAnimation
	}

	x, y := 2*uint24(data), 2*uint24(data[3:])
	width, height := uint24(data[6:])+1, uint24(data[9:])+1
	f := frame{
		area:    image.Rect(x, y, x+width, y+height),
		delay:   time.Duration(uint24(data[12:])) * time.Millisecond,
		blend:   data[15]&2 == 0,
		dispose: data[15]&1 != 0,
	}
	if f.delay == 0 {
		f.delay = defaultFrameDelay
	}
	if !f.area.In(canvas) {
		return frame{}, errNotAnimation
	}

	still := stillWebP(riffChunks(data[16:]), data[6:12])

	// The header is read first: a frame that says it is small and is not must
	// not use all the memory.
	config, err := webp.DecodeConfig(bytes.NewReader(still))
	if err != nil {
		return frame{}, err
	}
	if config.Width != width || config.Height != height {
		return frame{}, errNotAnimation
	}

	decoded, err := webp.Decode(bytes.NewReader(still))
	if err != nil {
		return frame{}, err
	}
	f.image = webpColors(decoded)

	return f, nil
}

// webpColors gives the right colours to a decoded picture. A lossy WebP keeps
// them in the range of television, where black is 16 and white is 235. Go reads
// them in the range of JPEG, which makes the picture look washed out.
func webpColors(img image.Image) image.Image {
	var ycc *image.YCbCr
	var alpha *image.NYCbCrA

	switch t := img.(type) {
	case *image.YCbCr:
		ycc = t
	case *image.NYCbCrA:
		ycc, alpha = &t.YCbCr, t
	default:
		return img // a lossless picture has plain colours
	}

	clamp := func(v int) uint8 { return uint8(min(max((v+128)>>8, 0), 255)) }

	area := ycc.Rect
	out := image.NewNRGBA(area)
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			c := ycc.COffset(x, y)
			luma := 298 * (int(ycc.Y[ycc.YOffset(x, y)]) - 16)
			cb, cr := int(ycc.Cb[c])-128, int(ycc.Cr[c])-128

			at := out.PixOffset(x, y)
			out.Pix[at] = clamp(luma + 409*cr)
			out.Pix[at+1] = clamp(luma - 100*cb - 208*cr)
			out.Pix[at+2] = clamp(luma + 516*cb)
			out.Pix[at+3] = 255
			if alpha != nil {
				out.Pix[at+3] = alpha.A[alpha.AOffset(x, y)]
			}
		}
	}

	return out
}

// stillWebP makes a WebP file of the parts of one frame. size is the width and
// height as the file has them, for the header that a picture with a separate
// alpha channel needs.
func stillWebP(chunks []chunk, size []byte) []byte {
	var body []byte
	add := func(name string, data []byte) {
		body = append(body, name...)
		body = binary.LittleEndian.AppendUint32(body, uint32(len(data)))
		body = append(body, data...)
		if len(data)%2 == 1 {
			body = append(body, 0)
		}
	}

	for _, c := range chunks {
		if c.name == "ALPH" {
			const hasAlpha = 0x10
			add("VP8X", append([]byte{hasAlpha, 0, 0, 0}, size...))
			break
		}
	}
	for _, c := range chunks {
		if c.name == "ALPH" || c.name == "VP8 " || c.name == "VP8L" {
			add(c.name, c.data)
		}
	}

	file := append([]byte("RIFF"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(file[4:], uint32(len(body)+4))

	return append(append(file, "WEBP"...), body...)
}
