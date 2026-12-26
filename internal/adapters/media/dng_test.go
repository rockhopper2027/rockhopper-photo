package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDNGFrameRequiresIndependentGeometry(t *testing.T) {
	valid := rawFrame{
		storage: geometry{4000, 3000}, crop: geometry{3960, 2960}, origin: geometry{8, 10},
		activeArea: activeArea{top: 2, left: 3, bottom: 2990, right: 3991, valid: true, present: true},
		isCFA:      true, compression: 7, hasCrop: true, hasOrigin: true,
	}
	for _, test := range []struct {
		name        string
		orientation int
		change      func(*tiff)
	}{
		{name: "verified active area", orientation: 6},
		{name: "missing DNG version", orientation: 6, change: func(t *tiff) { t.dng = false }},
		{name: "mirrored source", orientation: 5, change: func(*tiff) {}},
		{name: "ambiguous orientation", orientation: 1, change: func(t *tiff) { t.badOrientation = true }},
		{name: "ambiguous CFA", orientation: 1, change: func(t *tiff) { t.rawFrames = append(t.rawFrames, valid) }},
		{name: "no CFA", orientation: 1, change: func(t *tiff) { t.rawFrames = nil }},
		{name: "outside active area", orientation: 1, change: func(t *tiff) { t.rawFrames[0].origin.width = 29 }},
		{name: "active area outside sensor", orientation: 1, change: func(t *tiff) { t.rawFrames[0].activeArea.bottom = 3001 }},
		{name: "broken active area", orientation: 1, change: func(t *tiff) { t.rawFrames[0].activeArea.valid = false }},
		{name: "missing default crop", orientation: 1, change: func(t *tiff) { t.rawFrames[0].hasCrop = false }},
		{name: "unsupported compression", orientation: 1, change: func(t *tiff) { t.rawFrames[0].compression = 34892 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := tiff{dng: true, rawFrames: []rawFrame{valid}, meta: Metadata{Orientation: test.orientation, Width: 512, Height: 384}}
			if test.change != nil {
				test.change(&file)
				if _, err := file.dngReference(); !errors.Is(err, ErrRAWDimensionsUnavailable) {
					t.Fatalf("invalid RAW frame accepted: %v", err)
				}
				return
			}
			frame, err := file.dngReference()
			if err != nil {
				t.Fatal(err)
			}
			if width, height := frame.oriented(file.meta.Orientation); width != 2960 || height != 3960 {
				t.Fatalf("wrong upright RAW dimensions %dx%d", width, height)
			}
		})
	}
}

func TestSourceDimensionsForJPEG(t *testing.T) {
	ctx := context.Background()
	path := jpegFixture(t, t.TempDir(), 6)
	if width, height, err := SourceDimensions(ctx, path); err != nil || width != 80 || height != 120 {
		t.Fatalf("expected rotated JPEG size, received %d×%d %v", width, height, err)
	}
	fake := filepath.Join(t.TempDir(), "disguised.DNG")
	if err := os.Rename(path, fake); err != nil {
		t.Fatal(err)
	}
	if !IsRAW(fake) {
		t.Fatal("DNG extension should select the RAW reader")
	}
	if _, _, err := SourceDimensions(ctx, fake); !errors.Is(err, ErrRAWDimensionsUnavailable) {
		t.Fatalf("renamed JPEG accepted as DNG: %v", err)
	}
}
