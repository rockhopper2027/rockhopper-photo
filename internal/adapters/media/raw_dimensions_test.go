package media

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRAWDimensionsUseIndependentGeometry(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, maker, camera string
		frame               geometry
		defaultCrop         geometry
		origin              geometry
		exif                geometry
		orientation         int
		compression         int
		nonCFA              bool
		want                geometry
	}{
		{"full crop from CFA", "SONY", "ILCE-7CM2", geometry{7168, 5120}, geometry{7008, 4672}, geometry{12, 8}, geometry{7008, 3944}, 1, 7, false, geometry{7008, 4672}},
		{"full crop rotated", "SONY", "ILCE-7CM2", geometry{7168, 5120}, geometry{7008, 4672}, geometry{12, 8}, geometry{7008, 3944}, 6, 7, false, geometry{4672, 7008}},
		{"camera spec matches full sensor", "SONY", "ILCE-7M2", geometry{6048, 4024}, geometry{}, geometry{}, geometry{6000, 3376}, 8, 32767, false, geometry{4000, 6000}},
		{"known first generation a7R", "SONY", "ILCE-7R", geometry{7392, 4920}, geometry{}, geometry{}, geometry{7360, 4912}, 1, 32767, false, geometry{7354, 4912}},
		{"known a7R V lossless full frame", "SONY", "ILCE-7RM5", geometry{9728, 6656}, geometry{9504, 6336}, geometry{32, 20}, geometry{9504, 6336}, 1, 7, false, geometry{9556, 6366}},
		{"different a7R V encoding keeps default", "SONY", "ILCE-7RM5", geometry{9728, 6656}, geometry{9504, 6336}, geometry{32, 20}, geometry{9504, 6336}, 1, 1, false, geometry{9504, 6336}},
		{"corroborated legacy 4:3", "SONY", "DSC-LEGACY", geometry{4032, 3024}, geometry{}, geometry{}, geometry{4000, 3000}, 1, 32767, false, geometry{4000, 3000}},
		{"unconfirmed aspect crop", "SONY", "ILCE-UNKNOWN", geometry{6048, 4024}, geometry{}, geometry{}, geometry{6000, 3376}, 1, 32767, false, geometry{}},
		{"invalid crop does not fall back", "SONY", "ILCE-7M2", geometry{6048, 4024}, geometry{6000, 4000}, geometry{49, 0}, geometry{6000, 4000}, 1, 32767, false, geometry{}},
		{"missing sensor", "SONY", "ILCE-7M2", geometry{6048, 4024}, geometry{6000, 4000}, geometry{}, geometry{6000, 4000}, 1, 32767, true, geometry{}},
		{"unexpected maker", "OTHER", "ILCE-7M2", geometry{6048, 4024}, geometry{6000, 4000}, geometry{}, geometry{6000, 4000}, 1, 32767, false, geometry{}},
		{"invalid orientation", "SONY", "ILCE-7M2", geometry{6048, 4024}, geometry{6000, 4000}, geometry{}, geometry{6000, 4000}, 9, 32767, false, geometry{}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			filename := makeGeometryARW(t, test.maker, test.camera, test.frame, test.defaultCrop, test.origin, test.exif, test.orientation, test.compression, test.nonCFA)
			width, height, err := RAWDimensions(ctx, filename)
			if test.want == (geometry{}) {
				if !errors.Is(err, ErrRAWDimensionsUnavailable) || width != 0 || height != 0 {
					t.Fatalf("expected unavailable, got %d×%d %v", width, height, err)
				}
				return
			}
			if err != nil || (geometry{width, height}) != test.want {
				t.Fatalf("got %d×%d %v, want %+v", width, height, err, test.want)
			}
			metadata, err := Inspect(ctx, filename)
			if !errors.Is(err, ErrNoPreview) || metadata.Width != test.exif.width || metadata.Height != test.exif.height {
				t.Fatalf("preview EXIF dimensions changed: %+v %v", metadata, err)
			}
		})
	}
}

func makeGeometryARW(t *testing.T, maker, camera string, frame, crop, origin, exif geometry, orientation, compression int, nonCFA bool) string {
	t.Helper()
	type entry struct {
		tag, typ     uint16
		count, value uint32
	}
	const (
		rootDir  = 8
		rawDir   = 96
		exifDir  = 192
		makerAt  = 256
		cameraAt = 272
		cropAt   = 312
		originAt = 320
	)
	data := make([]byte, 328)
	order := binary.LittleEndian
	copy(data[:2], "II")
	order.PutUint16(data[2:], 42)
	order.PutUint32(data[4:], rootDir)
	writeIFD := func(offset int, entries []entry) {
		order.PutUint16(data[offset:], uint16(len(entries)))
		offset += 2
		for _, field := range entries {
			order.PutUint16(data[offset:], field.tag)
			order.PutUint16(data[offset+2:], field.typ)
			order.PutUint32(data[offset+4:], field.count)
			order.PutUint32(data[offset+8:], field.value)
			offset += 12
		}
	}
	writeIFD(rootDir, []entry{
		{0x010f, 2, uint32(len(maker) + 1), makerAt},
		{0x0110, 2, uint32(len(camera) + 1), cameraAt},
		{0x0112, 3, 1, uint32(orientation)},
		{0x014a, 4, 1, rawDir}, {0x8769, 4, 1, exifDir},
	})
	photometric := uint32(32803)
	if nonCFA {
		photometric = 2
	}
	raw := []entry{
		{0x0100, 4, 1, uint32(frame.width)},
		{0x0101, 4, 1, uint32(frame.height)},
		{0x0103, 3, 1, uint32(compression)},
		{0x0106, 3, 1, photometric},
	}
	if crop != (geometry{}) {
		raw = append(raw, entry{0xc61f, 4, 2, originAt}, entry{0xc620, 4, 2, cropAt})
		order.PutUint32(data[cropAt:], uint32(crop.width))
		order.PutUint32(data[cropAt+4:], uint32(crop.height))
		order.PutUint32(data[originAt:], uint32(origin.width))
		order.PutUint32(data[originAt+4:], uint32(origin.height))
	}
	writeIFD(rawDir, raw)
	writeIFD(exifDir, []entry{{0xa002, 4, 1, uint32(exif.width)}, {0xa003, 4, 1, uint32(exif.height)}})
	copy(data[makerAt:], maker)
	copy(data[cameraAt:], camera)
	filename := filepath.Join(t.TempDir(), "test.ARW")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}
