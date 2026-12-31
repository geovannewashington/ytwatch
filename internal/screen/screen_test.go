package screen

import (
	"context"
	"reflect"
	"testing"
)

func TestFromSwayUsesTheRealPixelsOfActiveOutputs(t *testing.T) {
	got := fromSway([]byte(`[
		{"active":true,"rect":{"width":1080,"height":1920},"scale":1.0},
		{"active":true,"rect":{"width":1280,"height":720},"scale":2.0},
		{"active":false,"rect":{"width":3840,"height":2160},"scale":1.0}]`))
	want := []size{{1080, 1920}, {2560, 1440}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("screens = %v, want %v", got, want)
	}
	if fromSway([]byte("not json")) != nil {
		t.Error("a reply that is not JSON has no screens")
	}
}

func TestFromHyprlandTurnsAMonitorOnItsSide(t *testing.T) {
	got := fromHyprland([]byte(`[{"width":1920,"height":1080,"transform":1},{"width":2560,"height":1440,"transform":0}]`))
	want := []size{{1080, 1920}, {2560, 1440}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("screens = %v, want %v", got, want)
	}
}

func TestFromXrandrReadsConnectedOutputsThatAreOn(t *testing.T) {
	got := fromXrandr([]byte(`Screen 0: minimum 16 x 16, current 3640 x 1920, maximum 32767 x 32767
DP-1 connected 1080x1920+0+0 left (normal left inverted right x axis y axis) 600mm x 340mm
   1920x1080     60.00 +
HDMI-A-1 connected primary 2560x1440+1080+0 (normal left inverted right x axis y axis) 600mm x 340mm
DP-2 connected (normal left inverted right x axis y axis)
DP-3 disconnected (normal left inverted right x axis y axis)
`))
	want := []size{{1080, 1920}, {2560, 1440}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("screens = %v, want %v", got, want)
	}
}

func TestHeightIsWhatTheBiggestScreenCanShowOfAWideVideo(t *testing.T) {
	old := run
	t.Cleanup(func() { run = old })
	t.Setenv("SWAYSOCK", "x")
	run = func(context.Context, string, ...string) []byte {
		return []byte(`[{"active":true,"rect":{"width":1080,"height":1920},"scale":1},
			{"active":true,"rect":{"width":2560,"height":1440},"scale":1}]`)
	}
	if got := Height(); got != 1440 {
		t.Errorf("Height = %d, want 1440", got)
	}

	// Only the screen on its side: a wide video fills its width with 607 lines, so 720.
	run = func(context.Context, string, ...string) []byte {
		return []byte(`[{"active":true,"rect":{"width":1080,"height":1920},"scale":1}]`)
	}
	if got := Height(); got != 720 {
		t.Errorf("Height = %d, want 720", got)
	}

	run = func(context.Context, string, ...string) []byte { return nil }
	if got := Height(); got != 0 {
		t.Errorf("an unknown size is 0, got %d", got)
	}
}

func TestFromMacOSReadsTheResolutions(t *testing.T) {
	got := fromMacOS([]byte(`Graphics/Displays:

    Apple M1 Pro:

      Displays:
        Color LCD:
          Display Type: Built-in Liquid Retina XDR Display
          Resolution: 3456 x 2234 Retina
          Main Display: Yes
        DELL U2720Q:
          Resolution: 3840 x 2160 (2160p/4K UHD 1 - Ultra High Definition)
          UI Looks like: 1920 x 1080 @ 60.00Hz
`))
	want := []size{{3456, 2234}, {3840, 2160}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("screens = %v, want %v", got, want)
	}
}
