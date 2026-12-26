package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestJPEGICCConversionAndUpload(t *testing.T) {
	if getCMS() == nil {
		t.Skip("Little CMS 2 is unavailable")
	}
	for _, test := range []struct {
		profile string
		want    color.RGBA
	}{
		{"RTv4_sRGB", color.RGBA{180, 110, 50, 255}},
		{"RTv4_Rec2020", color.RGBA{213, 97, 28, 255}},
	} {
		t.Run(test.profile, func(t *testing.T) {
			profile, err := os.ReadFile(filepath.Join("testdata", test.profile+".icc"))
			if err != nil {
				t.Fatal(err)
			}
			// Out-of-order APP2 chunks must be reassembled by sequence number.
			cut := len(profile) / 2
			path := syntheticICCJPEG(t, iccSegment(2, 2, profile[cut:]), iccSegment(1, 2, profile[:cut]))
			ctx := context.Background()
			for _, kind := range []Kind{Quick, Full} {
				result, err := Load(ctx, path, kind, 9, nil)
				if err != nil {
					t.Fatal(err)
				}
				if !result.Metadata.HasICC || result.Metadata.ColorStatus != ColorConvertedSRGB || result.Metadata.ColorWarning != "" {
					t.Fatalf("unexpected color result: %+v", result.Metadata)
				}
				checkPixel(t, result.Image, test.want, 4)
			}
			bytesOut, err := UploadJPEG(ctx, path, 9)
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidateUploadJPEG(bytesOut, 9); err != nil {
				t.Fatal(err)
			}
			uploaded, err := jpeg.Decode(bytes.NewReader(bytesOut))
			if err != nil {
				t.Fatal(err)
			}
			checkPixel(t, uploaded, test.want, 5)
		})
	}
}

func TestBadICCStaysBrowsableAndUploadIsBlocked(t *testing.T) {
	profile, err := os.ReadFile(filepath.Join("testdata", "RTv4_sRGB.icc"))
	if err != nil {
		t.Fatal(err)
	}
	invalidSpace := append([]byte(nil), profile...)
	copy(invalidSpace[16:20], "GRAY")
	for _, test := range []struct {
		name   string
		chunks [][]byte
	}{
		{"missing-chunk", [][]byte{iccSegment(1, 2, profile)}},
		{"duplicate-chunk", [][]byte{iccSegment(1, 2, profile), iccSegment(1, 2, profile)}},
		{"invalid-icc", [][]byte{iccSegment(1, 1, make([]byte, 132))}},
		{"incompatible-color-space", [][]byte{iccSegment(1, 1, invalidSpace)}},
		{"invalid-index", [][]byte{iccSegment(2, 1, profile)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := syntheticICCJPEG(t, test.chunks...)
			ctx := context.Background()
			result, err := Load(ctx, path, Quick, 50, nil)
			if err != nil || result.Image == nil || result.Metadata.ColorStatus != ColorUnreliable || result.Metadata.ColorWarning == "" {
				t.Fatalf("unreliable local preview: %+v %v", result.Metadata, err)
			}
			if out, err := UploadJPEG(ctx, path, 50); len(out) != 0 || !errors.Is(err, ErrColorUnreliable) {
				t.Fatalf("unreliable image used for upload: %d bytes, %v", len(out), err)
			}
		})
	}
}

func TestUntaggedRGBIsAssumedSRGB(t *testing.T) {
	path := syntheticICCJPEG(t)
	result, err := Load(context.Background(), path, Quick, 50, nil)
	if err != nil || result.Metadata.HasICC || result.Metadata.ColorStatus != ColorAssumedSRGB {
		t.Fatalf("expected conventional untagged RGB: %+v %v", result.Metadata, err)
	}
}

func TestMissingColorEngineMarksTaggedPreview(t *testing.T) {
	profile, err := os.ReadFile(filepath.Join("testdata", "RTv4_sRGB.icc"))
	if err != nil {
		t.Fatal(err)
	}
	var cms *cmsAPI
	input := image.NewRGBA(image.Rect(0, 0, 16, 16))
	preview, meta, err := cms.prepareColor(context.Background(), input, Metadata{HasICC: true}, profile, 8)
	if err != nil || preview.Bounds().Dx() != 8 ||
		meta.ColorStatus != ColorUnreliable || meta.ColorWarning == "" {
		t.Fatalf("missing native color engine was not reported: %+v %v", meta, err)
	}
}

func TestICCStreamingMatchesResizeOfFullConversion(t *testing.T) {
	cms := getCMS()
	if cms == nil {
		t.Skip("Little CMS 2 is unavailable")
	}
	profile, err := os.ReadFile(filepath.Join("testdata", "RTv4_Rec2020.icc"))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(4, 6, 37, 79))
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 23), uint8(y * 33), uint8(x * y * 11), 255})
		}
	}
	full, err := cms.convert(context.Background(), img, profile, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{14, 45} {
		want := resize(full, size)
		got, err := cms.convert(context.Background(), img, profile, size)
		if err != nil || got.Bounds() != want.Bounds() {
			t.Fatalf("invalid preview size: %v", err)
		}
		for y := range got.Bounds().Dy() {
			for x := range got.Bounds().Dx() {
				actual := color.RGBAModel.Convert(got.At(x, y)).(color.RGBA)
				expected := color.RGBAModel.Convert(want.At(x, y)).(color.RGBA)
				if !closeChannel(actual.R, expected.R, 1) || !closeChannel(actual.G, expected.G, 1) || !closeChannel(actual.B, expected.B, 1) {
					t.Fatalf("%d×%d pixel %d,%d: %+v != %+v", got.Bounds().Dx(), got.Bounds().Dy(), x, y, actual, expected)
				}
			}
		}
	}
}

func iccSegment(index, count byte, profile []byte) []byte {
	segment := []byte{0xff, 0xe2, 0, 0}
	segment = append(segment, []byte("ICC_PROFILE\x00")...)
	segment = append(segment, index, count)
	segment = append(segment, profile...)
	binary.BigEndian.PutUint16(segment[2:], uint16(len(segment)-2))
	return segment
}

func syntheticICCJPEG(t *testing.T, appSegments ...[]byte) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 31, 17))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{180, 110, 50, 255}), image.Point{}, draw.Src)
	var base bytes.Buffer
	if err := jpeg.Encode(&base, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	encoded := []byte{0xff, 0xd8}
	for _, segment := range appSegments {
		encoded = append(encoded, segment...)
	}
	encoded = append(encoded, base.Bytes()[2:]...)
	path := filepath.Join(t.TempDir(), "test.jpg")
	if err := os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkPixel(t *testing.T, img image.Image, want color.RGBA, tolerance int) {
	t.Helper()
	pixel := color.RGBAModel.Convert(img.At(img.Bounds().Min.X, img.Bounds().Min.Y)).(color.RGBA)
	if !closeChannel(pixel.R, want.R, tolerance) || !closeChannel(pixel.G, want.G, tolerance) || !closeChannel(pixel.B, want.B, tolerance) || pixel.A != want.A {
		t.Fatalf("pixel %+v, expected %+v", pixel, want)
	}
}

func closeChannel(got, want uint8, tolerance int) bool {
	delta := int(got) - int(want)
	return delta >= -tolerance && delta <= tolerance
}
