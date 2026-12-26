package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func jpegFixture(t testing.TB, dir string, orientation uint16) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			if y < 40 {
				img.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{B: 255, A: 255})
			}
		}
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, img, nil); err != nil {
		t.Fatal(err)
	}
	var tiff bytes.Buffer
	tiff.WriteString("II")
	for _, value := range []any{uint16(42), uint32(8), uint16(3),
		uint16(0x010f), uint16(2), uint32(4), []byte("Cam\x00"),
		uint16(0x0110), uint16(2), uint32(4), []byte("Z7\x00\x00"),
		uint16(0x0112), uint16(3), uint32(1), orientation, uint16(0), uint32(0),
	} {
		if err := binary.Write(&tiff, binary.LittleEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	exif := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	original := data.Bytes()
	modified := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	modified = append(modified, original[2:]...)
	path := filepath.Join(dir, "test.jpg")
	if err := os.WriteFile(path, modified, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestJPEGOrientationAndUpload(t *testing.T) {
	ctx := context.Background()
	path := jpegFixture(t, t.TempDir(), 6)
	meta, err := Inspect(ctx, path)
	if err != nil || meta.Orientation != 6 || meta.Width != 120 || meta.Height != 80 || meta.Camera != "Z7" || !meta.TakenAt.IsZero() {
		t.Fatalf("metadata %+v: %v", meta, err)
	}
	full, err := Load(ctx, path, Full, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if full.Image.Bounds().Size() != (image.Point{X: 80, Y: 120}) {
		t.Fatalf("full-size orientation: %v", full.Image.Bounds())
	}
	encoded, err := UploadJPEG(ctx, path, 50)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("Exif")) || bytes.Contains(encoded, []byte("Z7\x00")) {
		t.Fatal("metadata survived upload re-encoding")
	}
	result, err := jpeg.Decode(bytes.NewReader(encoded))
	if err != nil || result.Bounds().Size() != (image.Point{X: 33, Y: 50}) {
		t.Fatalf("upload size: %v / %v", result.Bounds(), err)
	}
	r, _, b, _ := result.At(29, 25).RGBA()
	if r < b {
		t.Fatal("red band in wrong position after orientation")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateUploadJPEG(raw, 1600); err == nil {
		t.Fatal("upload validator accepted EXIF")
	}
	if err = ValidateUploadJPEG(append(encoded, 1, 0xff, 0xd9), 1600); err == nil {
		t.Fatal("upload validator accepted bytes after the end marker")
	}
}

func TestCacheEviction(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := jpegFixture(t, dir, 1)
	cache, err := NewCache(dir, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cache.Load(ctx, path, "revision1", Thumbnail, 30, nil); err != nil {
		t.Fatal(err)
	}
	if bytes, err := cache.Usage(); err != nil || bytes == 0 {
		t.Fatalf("cache size=%d err=%v", bytes, err)
	}
	if err = cache.SetLimit(1); err != nil {
		t.Fatal(err)
	}
	if bytes, err := cache.Usage(); err != nil || bytes != 0 {
		t.Fatalf("cache eviction size=%d err=%v", bytes, err)
	}
	if err = cache.SetLimit(100_000); err != nil {
		t.Fatal(err)
	}
	if _, err = cache.Load(ctx, path, "revision1", Thumbnail, 30, nil); err != nil {
		t.Fatal(err)
	}
	if err = cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("cache affected source: %v", err)
	}
	if bytes, err := cache.Usage(); err != nil || bytes != 0 {
		t.Fatalf("cache clear size=%d err=%v", bytes, err)
	}
}

func TestRealARW(t *testing.T) {
	path := os.Getenv("AUTOPHOTO_TEST_ARW")
	if path == "" {
		t.Skip("set AUTOPHOTO_TEST_ARW to a locally authorized ARW sample")
	}
	ctx := context.Background()
	meta, err := Inspect(ctx, path)
	if err != nil || meta.Camera == "" || meta.Width == 0 || meta.Height == 0 {
		t.Fatalf("metadata %+v: %v", meta, err)
	}
	t.Logf("Metadata: %+v", meta)
	for _, kind := range []Kind{Thumbnail, Quick} {
		started := time.Now()
		result, err := Load(ctx, path, kind, 1280, func(context.Context, string) (image.Image, error) {
			t.Fatal("embedded preview incorrectly invoked RAW development")
			return nil, nil
		})
		if err != nil || result.Source != "ARW embedded JPEG" {
			t.Fatalf("preview source %q: %v", result.Source, err)
		}
		t.Logf("%s: %v in %v", kind, result.Image.Bounds(), time.Since(started))
	}
	if _, err = Load(ctx, path, Full, 0, nil); !errors.Is(err, ErrDeveloperRequired) {
		t.Fatalf("full RAW error: %v", err)
	}
	if _, err = UploadJPEG(ctx, path, 1280); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkARWPreview(b *testing.B) {
	path := os.Getenv("AUTOPHOTO_TEST_ARW")
	if path == "" {
		b.Skip("set AUTOPHOTO_TEST_ARW to use a locally authorized sample")
	}
	ctx := context.Background()
	cache, err := NewCache(b.TempDir(), 50_000_000)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = cache.Load(ctx, path, "benchmark-revision", Quick, 1280, nil); err != nil {
		b.Fatal(err)
	}
	for _, entry := range []struct {
		name string
		load func() (Result, error)
	}{
		{"embedded-thumbnail", func() (Result, error) { return Load(ctx, path, Thumbnail, 256, nil) }},
		{"embedded-quick", func() (Result, error) { return Load(ctx, path, Quick, 1280, nil) }},
		{"cached-memory-quick", func() (Result, error) { return cache.Load(ctx, path, "benchmark-revision", Quick, 1280, nil) }},
		{"cached-disk-quick", func() (Result, error) {
			// Drop the decoded copy while retaining the disk entry.
			cache.mu.Lock()
			cache.trimMemory(0)
			cache.mu.Unlock()
			return cache.Load(ctx, path, "benchmark-revision", Quick, 1280, nil)
		}},
	} {
		b.Run(entry.name, func(b *testing.B) {
			elapsed := make([]time.Duration, 0, b.N)
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if _, err := entry.load(); err != nil {
					b.Fatal(err)
				}
				elapsed = append(elapsed, time.Since(start))
			}
			slices.Sort(elapsed)
			b.ReportMetric(float64(elapsed[(len(elapsed)-1)*95/100].Nanoseconds())/1e6, "p95-ms")
		})
	}
}
