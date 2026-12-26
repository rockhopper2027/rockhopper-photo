package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrRAWDimensionsUnavailable identifies files without a reliable RAW
// reference. Their embedded previews remain available independently.
var ErrRAWDimensionsUnavailable = errors.New("无法确认原片的 RAW 有效尺寸")

type geometry struct {
	width, height int
}

func (g geometry) valid() bool {
	return g.width >= 16 && g.height >= 16 &&
		g.width <= 20000 && g.height <= 20000 &&
		int64(g.width)*int64(g.height) <= 120_000_000
}

type rawFrame struct {
	storage, crop, origin geometry
	activeArea            activeArea
	compression           int
	isCFA                 bool
	hasCrop, badCrop      bool
	hasOrigin, badOrigin  bool
}

// SourceDimensions returns the upright reference for development of RAW or
// JPEG. JPEG dimensions come from its own image header and EXIF orientation.
func SourceDimensions(ctx context.Context, path string) (width, height int, err error) {
	if IsRAW(path) {
		return RAWDimensions(ctx, path)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		metadata, err := Inspect(ctx, path)
		if err != nil {
			return 0, 0, err
		}
		frame := geometry{metadata.Width, metadata.Height}
		if !frame.valid() {
			return 0, 0, errors.New("unsupported JPEG dimensions")
		}
		width, height := frame.oriented(metadata.Orientation)
		return width, height, nil
	default:
		return 0, 0, errors.New("unsupported image format")
	}
}

// RAWDimensions returns the upright active-frame reference used to check RAW
// development. It does not decode an image or use an embedded preview as an
// independent authority for the frame.
func RAWDimensions(ctx context.Context, path string) (width, height int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if !IsRAW(path) {
		return 0, 0, fmt.Errorf("%w：需要 ARW 或 DNG", ErrRAWDimensionsUnavailable)
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, 0, ErrRAWDimensionsUnavailable
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()
	source, err := readTIFF(file)
	if ctx.Err() != nil {
		return 0, 0, ctx.Err()
	}
	if err != nil {
		return 0, 0, fmt.Errorf("%w：%v", ErrRAWDimensionsUnavailable, err)
	}
	reference, err := source.rawReference(path)
	if err != nil {
		return 0, 0, err
	}
	width, height = reference.oriented(source.meta.Orientation)
	return width, height, nil
}

func (g geometry) oriented(orientation int) (int, int) {
	if orientation >= 5 && orientation <= 8 {
		return g.height, g.width
	}
	return g.width, g.height
}

func (t *tiff) rawReference(path string) (geometry, error) {
	if strings.EqualFold(filepath.Ext(path), ".dng") {
		return t.dngReference()
	}
	if !strings.EqualFold(t.maker, "SONY") || t.badOrientation || len(t.rawFrames) != 1 {
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	raw := t.rawFrames[0]
	if !raw.storage.valid() || (raw.compression != 1 && raw.compression != 7 && raw.compression != 32767) {
		return geometry{}, ErrRAWDimensionsUnavailable
	}
	if raw.hasCrop {
		if raw.badCrop || raw.badOrigin || !raw.crop.valid() ||
			raw.origin.width < 0 || raw.origin.height < 0 ||
			raw.origin.width > raw.storage.width || raw.origin.height > raw.storage.height ||
			raw.crop.width > raw.storage.width-raw.origin.width || raw.crop.height > raw.storage.height-raw.origin.height {
			return geometry{}, fmt.Errorf("%w：RAW 默认裁剪超出感光区或元数据无效", ErrRAWDimensionsUnavailable)
		}
		if reference, ok := rawTherapeeReference(t.meta.Camera, raw); ok {
			return reference, nil
		}
		return raw.crop, nil
	}
	if reference, ok := rawTherapeeReference(t.meta.Camera, raw); ok {
		return reference, nil
	}
	// Sony's documented full-frame still size for the a7 II. Restrict the
	// fallback to the identified model and full sensor storage layout.
	if t.meta.Camera == "ILCE-7M2" && raw.storage == (geometry{6048, 4024}) {
		return geometry{6000, 4000}, nil
	}
	// Legacy Sony data may omit DefaultCropSize. Use recorded EXIF
	// dimensions only when independently corroborated by the CFA storage
	// frame on both axes, allowing for modest sample and row alignment.
	preview := geometry{t.meta.Width, t.meta.Height}
	const maxStorageAlignment = 64
	if t.dimensions && preview.valid() &&
		raw.storage.width >= preview.width && raw.storage.width-preview.width <= maxStorageAlignment &&
		raw.storage.height >= preview.height && raw.storage.height-preview.height <= maxStorageAlignment {
		return preview, nil
	}
	return geometry{}, fmt.Errorf("%w：相机预览尺寸与 RAW 存储框不一致", ErrRAWDimensionsUnavailable)
}

// These modes have independent geometry rules in RawTherapee 5.13.
// The sensor layout and compression distinguish them from smaller or
// pixel-shift modes. A wrong size is still an error in the adapter.
func rawTherapeeReference(model string, raw rawFrame) (geometry, bool) {
	const bayerEdges = 2 * 4
	switch {
	case model == "ILCE-7R" && raw.storage == (geometry{7392, 4920}) && raw.compression == 32767:
		// Both built-in decoders remove 30 stored columns.
		return geometry{raw.storage.width - 30 - bayerEdges, raw.storage.height - bayerEdges}, true
	case model == "ILCE-7RM5" && raw.storage == (geometry{9728, 6656}) && raw.compression == 7:
		// LibRaw selects 9566×6374 and camconst limits it to 9564×6374.
		return geometry{9564 - bayerEdges, 6374 - bayerEdges}, true
	default:
		return geometry{}, false
	}
}

// rawPair reads the two unsigned integer pixel coordinates carried by a DNG
// DefaultCrop field. Some writers encode whole-pixel coordinates as RATIONAL.
func (t *tiff) rawPair(typ uint16, count uint32, value []byte, duplicate bool) (geometry, bool) {
	if duplicate || count != 2 {
		return geometry{}, true
	}
	var data [16]byte
	offset := int64(t.order.Uint32(value))
	switch typ {
	case 3:
		return geometry{int(t.order.Uint16(value[:2])), int(t.order.Uint16(value[2:4]))}, false
	case 4:
		if _, err := t.reader.ReadAt(data[:8], offset); err != nil {
			return geometry{}, true
		}
		return geometry{int(t.order.Uint32(data[:4])), int(t.order.Uint32(data[4:8]))}, false
	case 5:
		if _, err := t.reader.ReadAt(data[:], offset); err != nil {
			return geometry{}, true
		}
		xn, xd := t.order.Uint32(data[:4]), t.order.Uint32(data[4:8])
		yn, yd := t.order.Uint32(data[8:12]), t.order.Uint32(data[12:16])
		if xd == 0 || yd == 0 || xn%xd != 0 || yn%yd != 0 {
			return geometry{}, true
		}
		return geometry{int(xn / xd), int(yn / yd)}, false
	default:
		return geometry{}, true
	}
}
