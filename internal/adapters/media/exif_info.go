package media

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"os"
	"strings"
)

// CameraInfo is derived locally from EXIF. Empty fields mean unavailable.
type CameraInfo struct {
	Aperture, Shutter, ISO, FocalLength, Lens string
	Histogram                                 [32]uint64
	HistogramPixels                           uint64
}

// ReadCameraInfo reads only bounded EXIF data; it never modifies the source.
func ReadCameraInfo(path string) (CameraInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return CameraInfo{}, err
	}
	defer f.Close()
	var signature [2]byte
	if _, err = io.ReadFull(f, signature[:]); err != nil {
		return CameraInfo{}, err
	}
	var reader io.ReaderAt = f
	if signature == [2]byte{0xff, 0xd8} {
		if _, err = f.Seek(2, io.SeekStart); err != nil {
			return CameraInfo{}, err
		}
		r := bufio.NewReader(f)
		for {
			b, e := r.ReadByte()
			if e != nil {
				return CameraInfo{}, nil
			}
			if b != 0xff {
				return CameraInfo{}, nil
			}
			marker, e := r.ReadByte()
			if e != nil {
				return CameraInfo{}, nil
			}
			for marker == 0xff {
				marker, e = r.ReadByte()
				if e != nil {
					return CameraInfo{}, nil
				}
			}
			if marker == 0xda || marker == 0xd9 {
				return CameraInfo{}, nil
			}
			if marker == 0x01 || marker >= 0xd0 && marker <= 0xd7 {
				continue
			}
			var n uint16
			if binary.Read(r, binary.BigEndian, &n) != nil || n < 2 {
				return CameraInfo{}, nil
			}
			data := make([]byte, int(n)-2)
			if _, e = io.ReadFull(r, data); e != nil {
				return CameraInfo{}, nil
			}
			if marker == 0xe1 && bytes.HasPrefix(data, []byte("Exif\x00\x00")) {
				reader = bytes.NewReader(data[6:])
				break
			}
		}
	}
	return parseCameraTIFF(reader), nil
}
func parseCameraTIFF(r io.ReaderAt) CameraInfo {
	var info CameraInfo
	var h [8]byte
	if _, e := r.ReadAt(h[:], 0); e != nil {
		return info
	}
	var order binary.ByteOrder
	switch string(h[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return info
	}
	if order.Uint16(h[2:]) != 42 {
		return info
	}
	seen := map[uint32]bool{}
	var visit func(uint32, int)
	visit = func(off uint32, depth int) {
		if off == 0 || depth > 5 || len(seen) >= 32 || seen[off] {
			return
		}
		seen[off] = true
		var count [2]byte
		if _, e := r.ReadAt(count[:], int64(off)); e != nil {
			return
		}
		n := int(order.Uint16(count[:]))
		if n > 1024 {
			return
		}
		entries := make([]byte, n*12+4)
		if _, e := r.ReadAt(entries, int64(off)+2); e != nil {
			return
		}
		for i := 0; i < n; i++ {
			e := entries[i*12 : i*12+12]
			tag, typ, c := order.Uint16(e), order.Uint16(e[2:]), order.Uint32(e[4:])
			val := e[8:12]
			if tag == 0x8769 && typ == 4 && c == 1 {
				visit(order.Uint32(val), depth+1)
				continue
			}
			if c == 0 || c > 1024 {
				continue
			}
			switch tag {
			case 0x829a, 0x829d, 0x920a:
				if typ != 5 || c != 1 {
					continue
				}
				var b [8]byte
				if _, e := r.ReadAt(b[:], int64(order.Uint32(val))); e != nil {
					continue
				}
				x, y := order.Uint32(b[:]), order.Uint32(b[4:])
				if y == 0 {
					continue
				}
				v := float64(x) / float64(y)
				switch tag {
				case 0x829a:
					if x == 1 {
						info.Shutter = fmt.Sprintf("1/%d 秒", y)
					} else {
						info.Shutter = fmt.Sprintf("%.3g 秒", v)
					}
				case 0x829d:
					info.Aperture = fmt.Sprintf("f/%.1f", v)
				case 0x920a:
					info.FocalLength = fmt.Sprintf("%.1f mm", v)
				}
			case 0x8827:
				if c == 1 {
					if typ == 3 {
						info.ISO = fmt.Sprint(order.Uint16(val))
					} else if typ == 4 {
						info.ISO = fmt.Sprint(order.Uint32(val))
					}
				}
			case 0xa434:
				if typ != 2 {
					continue
				}
				var data []byte
				if c <= 4 {
					data = val[:c]
				} else {
					data = make([]byte, c)
					if _, e := r.ReadAt(data, int64(order.Uint32(val))); e != nil {
						continue
					}
				}
				info.Lens = strings.TrimRight(string(data), "\x00 ")
			}
		}
		visit(order.Uint32(entries[n*12:]), depth+1)
	}
	visit(order.Uint32(h[4:]), 0)
	return info
}

// AddHistogram records a 32-bin luminance histogram of the displayed preview.
func (i *CameraInfo) AddHistogram(img image.Image) {
	if img == nil {
		return
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			lum := (299*r + 587*g + 114*bl) / 1000
			i.Histogram[min(int(lum>>11), 31)]++
			i.HistogramPixels++
		}
	}
}
