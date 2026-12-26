package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var ErrNoPreview = errors.New("no usable embedded JPEG preview")
var ErrDeveloperRequired = errors.New("full-size RAW requires a RAW developer")

type span struct {
	offset, length int64
	pixels         int64
}
type tiff struct {
	reader          io.ReaderAt
	order           binary.ByteOrder
	meta            Metadata
	capture, zone   string
	maker           string
	rawFrames       []rawFrame
	badOrientation  bool
	seenOrientation bool
	dng             bool
	seenDNGVersion  bool
	dimensions      bool
	previews        []span
	seen            map[int64]bool
}

func readTIFF(reader io.ReaderAt) (*tiff, error) {
	var header [8]byte
	if _, err := reader.ReadAt(header[:], 0); err != nil {
		return nil, err
	}
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return nil, errors.New("invalid TIFF header")
	}
	if order.Uint16(header[2:]) != 42 {
		return nil, errors.New("invalid TIFF marker")
	}
	t := &tiff{reader: reader, order: order, meta: Metadata{Orientation: 1}, seen: map[int64]bool{}}
	if err := t.directory(int64(order.Uint32(header[4:])), 0); err != nil {
		return nil, err
	}
	if t.capture != "" {
		const layout = "2006:01:02 15:04:05"
		stamp, err := time.Parse(layout+" -07:00", t.capture+" "+t.zone)
		if err != nil {
			stamp, err = time.Parse(layout, t.capture)
		}
		if err == nil {
			t.meta.TakenAt = stamp
		}
	}
	return t, nil
}

func (t *tiff) directory(offset int64, depth int) error {
	if offset == 0 || depth > 5 || len(t.seen) >= 32 || t.seen[offset] {
		return nil
	}
	t.seen[offset] = true
	var size [2]byte
	if _, err := t.reader.ReadAt(size[:], offset); err != nil {
		return err
	}
	count := int(t.order.Uint16(size[:]))
	if count > 1024 {
		return errors.New("too many TIFF entries")
	}
	entries := make([]byte, count*12+4)
	if _, err := t.reader.ReadAt(entries, offset+2); err != nil {
		return err
	}
	var first, last, strip, stripLength int64
	var compression, photometric, width, height, exifWidth, exifHeight int
	var frame rawFrame
	var children []int64
	for i := 0; i < count; i++ {
		entry := entries[i*12 : (i+1)*12]
		tag := t.order.Uint16(entry)
		typ, n := t.order.Uint16(entry[2:]), t.order.Uint32(entry[4:])
		value := entry[8:12]
		integer := int64(t.order.Uint32(value))
		if typ == 3 {
			integer = int64(t.order.Uint16(value))
		}
		switch tag {
		case 0x0100:
			width = int(integer)
			if n == 1 && (typ == 3 || typ == 4) {
				frame.storage.width = width
			}
		case 0x0101:
			height = int(integer)
			if n == 1 && (typ == 3 || typ == 4) {
				frame.storage.height = height
			}
		case 0xa002:
			exifWidth = int(integer)
		case 0xa003:
			exifHeight = int(integer)
		case 0x0103:
			compression = int(integer)
			if n == 1 && typ == 3 {
				frame.compression = compression
			}
		case 0x0106:
			if n == 1 && typ == 3 {
				photometric = int(integer)
				frame.isCFA = photometric == 32803
			}
		case 0xc612:
			if depth == 0 {
				t.dng = !t.seenDNGVersion && typ == 1 && n == 4 && value[0] == 1
				t.seenDNGVersion = true
			}
		case 0xc61f:
			frame.origin, frame.badOrigin = t.rawPair(typ, n, value, frame.hasOrigin)
			frame.hasOrigin = true
		case 0xc620:
			frame.crop, frame.badCrop = t.rawPair(typ, n, value, frame.hasCrop)
			frame.hasCrop = true
		case 0xc68d:
			frame.activeArea = t.dngActiveArea(typ, n, value, frame.activeArea)
		case 0x0111:
			if n == 1 {
				strip = integer
			}
		case 0x0117:
			if n == 1 {
				stripLength = integer
			}
		case 0x0112:
			if depth == 0 {
				if integer >= 1 && integer <= 8 {
					t.meta.Orientation = int(integer)
				}
				if t.seenOrientation || n != 1 || typ != 3 || integer < 1 || integer > 8 {
					t.badOrientation = true
				}
				t.seenOrientation = true
			}
		case 0x0201:
			first = integer
		case 0x0202:
			last = integer
		case 0x8769, 0x014a:
			if n == 1 {
				children = append(children, integer)
			} else if n > 1 && n <= 16 && typ == 4 {
				values := make([]byte, n*4)
				if _, err := t.reader.ReadAt(values, integer); err == nil {
					for j := uint32(0); j < n; j++ {
						children = append(children, int64(t.order.Uint32(values[j*4:])))
					}
				}
			}
		case 0x8773:
			t.meta.HasICC = true
		case 0x010f, 0x0110, 0x9003, 0x9011:
			if typ != 2 || n == 0 || n > 1024 {
				continue
			}
			var data []byte
			if n <= 4 {
				data = value[:n]
			} else {
				data = make([]byte, n)
				if _, err := t.reader.ReadAt(data, int64(t.order.Uint32(value))); err != nil {
					continue
				}
			}
			data = bytes.TrimRight(data, "\x00 ")
			switch tag {
			case 0x010f:
				if depth == 0 {
					t.maker = string(data)
				}
			case 0x0110:
				if t.meta.Camera == "" {
					t.meta.Camera = string(data)
				}
			case 0x9003:
				if t.capture == "" {
					t.capture = string(data)
				}
			case 0x9011:
				if t.zone == "" {
					t.zone = string(data)
				}
			}
		}
	}
	if frame.isCFA {
		t.rawFrames = append(t.rawFrames, frame)
	}
	if exifWidth > 0 && exifHeight > 0 {
		t.meta.Width, t.meta.Height = exifWidth, exifHeight
		t.dimensions = true
	} else if width > 0 && height > 0 && !t.dimensions && int64(width)*int64(height) > int64(t.meta.Width)*int64(t.meta.Height) {
		t.meta.Width, t.meta.Height = width, height
	}
	if first > 0 && last > 0 {
		t.previews = append(t.previews, span{offset: first, length: last})
	}
	if (compression == 6 || (t.dng && compression == 7 && (photometric == 2 || photometric == 6))) && strip > 0 && stripLength > 0 {
		t.previews = append(t.previews, span{offset: strip, length: stripLength})
	}
	for _, child := range children {
		_ = t.directory(child, depth+1)
	}
	_ = t.directory(int64(t.order.Uint32(entries[count*12:])), depth+1)
	return nil
}

func jpegMetadata(reader io.Reader) (Metadata, error) {
	meta, _, err := jpegHeader(reader, false)
	return meta, err
}

func jpegHeader(reader io.Reader, collectProfile bool) (Metadata, []byte, error) {
	meta := Metadata{Orientation: 1}
	r := bufio.NewReader(reader)
	soi, err := r.Peek(2)
	if err != nil || soi[0] != 0xff || soi[1] != 0xd8 {
		return meta, nil, errors.New("invalid JPEG header")
	}
	r.Discard(2)
	var profile iccChunks
	for {
		prefix, err := r.ReadByte()
		if err != nil || prefix != 0xff {
			return meta, nil, errors.New("invalid JPEG marker")
		}
		marker, err := r.ReadByte()
		for err == nil && marker == 0xff {
			marker, err = r.ReadByte()
		}
		if err != nil {
			return meta, nil, err
		}
		if marker == 0xda || marker == 0xd9 {
			break
		}
		var count uint16
		if err = binary.Read(r, binary.BigEndian, &count); err != nil {
			return meta, nil, err
		}
		if count < 2 {
			return meta, nil, errors.New("invalid JPEG segment")
		}
		if marker != 0xe1 && marker != 0xe2 {
			if _, err := io.CopyN(io.Discard, r, int64(count)-2); err != nil {
				return meta, nil, err
			}
			continue
		}
		segment := make([]byte, int(count)-2)
		if _, err = io.ReadFull(r, segment); err != nil {
			return meta, nil, err
		}
		switch marker {
		case 0xe1:
			if bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
				if metaTIFF, err := readTIFF(bytes.NewReader(segment[6:])); err == nil {
					meta.Camera, meta.Orientation, meta.TakenAt = metaTIFF.meta.Camera, metaTIFF.meta.Orientation, metaTIFF.meta.TakenAt
				}
			}
		case 0xe2:
			if bytes.HasPrefix(segment, []byte("ICC_PROFILE\x00")) {
				meta.HasICC = true
				if collectProfile {
					profile.add(segment[12:])
				}
			}
		}
	}
	if collectProfile && meta.HasICC {
		data := profile.profile()
		if data == nil {
			meta.ColorStatus = ColorUnreliable
			meta.ColorWarning = "ICC 配置数据不完整或超出大小限制，当前预览色彩不可靠"
		}
		return meta, data, nil
	}
	return meta, nil, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func inspect(ctx context.Context, file *os.File, path string) (Metadata, []span, error) {
	if err := ctx.Err(); err != nil {
		return Metadata{}, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return Metadata{}, nil, err
	}
	if IsRAW(path) {
		t, err := readTIFF(file)
		if err != nil {
			return Metadata{}, nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".dng") {
			if !t.dng {
				return Metadata{}, nil, errors.New("missing supported DNG version")
			}
			if reference, err := t.dngReference(); err == nil {
				t.meta.Width, t.meta.Height = reference.width, reference.height
			}
		}
		var previews []span
		for _, candidate := range t.previews {
			if candidate.length < 4 || candidate.length > 32<<20 || candidate.offset > info.Size()-candidate.length ||
				!jpegHasEndMarker(file, candidate.offset, candidate.length) {
				continue
			}
			r := io.NewSectionReader(file, candidate.offset, candidate.length)
			config, err := jpeg.DecodeConfig(contextReader{ctx, r})
			if err == nil && config.Width > 0 && config.Height > 0 {
				candidate.pixels = int64(config.Width) * int64(config.Height)
				previews = append(previews, candidate)
			}
		}
		if len(previews) == 0 {
			return t.meta, nil, ErrNoPreview
		}
		sort.SliceStable(previews, func(i, j int) bool { return previews[i].pixels < previews[j].pixels })
		r := io.NewSectionReader(file, previews[len(previews)-1].offset, previews[len(previews)-1].length)
		if embedded, err := jpegMetadata(contextReader{ctx, r}); err == nil {
			t.meta.HasICC = t.meta.HasICC || embedded.HasICC
		}
		return t.meta, previews, nil
	}
	config, err := jpeg.DecodeConfig(contextReader{ctx, io.NewSectionReader(file, 0, info.Size())})
	if err != nil {
		return Metadata{}, nil, fmt.Errorf("read JPEG dimensions: %w", err)
	}
	meta, err := jpegMetadata(contextReader{ctx, io.NewSectionReader(file, 0, info.Size())})
	meta.Width, meta.Height = config.Width, config.Height
	if err == nil && !jpegHasEndMarker(file, 0, info.Size()) {
		err = errors.New("JPEG image data appears truncated")
	}
	return meta, []span{{offset: 0, length: info.Size()}}, err
}

func jpegHasEndMarker(reader io.ReaderAt, offset, length int64) bool {
	if length < 4 {
		return false
	}
	var last [2]byte
	if _, err := reader.ReadAt(last[:], offset+length-2); err != nil {
		return false
	}
	if last == [2]byte{0xff, 0xd9} {
		return true
	}
	// Allow padding and small vendor trailers following the JPEG EOI.
	tailSize := min(length, 65536)
	tail := make([]byte, tailSize)
	_, err := reader.ReadAt(tail, offset+length-tailSize)
	return err == nil && bytes.Contains(tail, []byte{0xff, 0xd9})
}

func Inspect(ctx context.Context, path string) (Metadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return Metadata{}, err
	}
	defer f.Close()
	meta, _, err := inspect(ctx, f, path)
	return meta, err
}

// InspectFile reads a caller-validated open file without resolving its path again.
func InspectFile(ctx context.Context, file *os.File, path string) (Metadata, error) {
	meta, _, err := inspect(ctx, file, path)
	return meta, err
}
