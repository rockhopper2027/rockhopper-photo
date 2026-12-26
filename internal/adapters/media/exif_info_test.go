package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

func TestCameraInfoAndHistogram(t *testing.T) {
	var b bytes.Buffer
	for _, v := range []any{[]byte("II"), uint16(42), uint32(8), uint16(4), uint16(0x829a), uint16(5), uint32(1), uint32(62), uint16(0x829d), uint16(5), uint32(1), uint32(70), uint16(0x8827), uint16(3), uint32(1), uint16(400), uint16(0), uint16(0x920a), uint16(5), uint32(1), uint32(78), uint32(0), uint32(1), uint32(125), uint32(28), uint32(10), uint32(50), uint32(1)} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	info := parseCameraTIFF(bytes.NewReader(b.Bytes()))
	if info.Shutter != "1/125 秒" || info.Aperture != "f/2.8" || info.ISO != "400" || info.FocalLength != "50.0 mm" {
		t.Fatalf("%+v", info)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.Black)
	img.Set(1, 0, color.White)
	info.AddHistogram(img)
	if info.HistogramPixels != 2 || info.Histogram[0] != 1 || info.Histogram[31] != 1 {
		t.Fatalf("histogram %+v", info.Histogram)
	}
}
