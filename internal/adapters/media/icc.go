package media

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"runtime"
	"strconv"
	"sync"
	"unsafe"
)

const maxICCBytes = 4 << 20

type iccChunks struct {
	data    [][]byte
	bytes   int
	invalid bool
}

func (c *iccChunks) add(segment []byte) {
	if c.invalid {
		return
	}
	if len(segment) < 3 || segment[0] == 0 || segment[1] == 0 || segment[0] > segment[1] {
		c.invalid = true
		return
	}
	if c.data == nil {
		c.data = make([][]byte, int(segment[1]))
	}
	index := int(segment[0]) - 1
	data := segment[2:]
	if len(c.data) != int(segment[1]) || c.data[index] != nil || len(data) > maxICCBytes-c.bytes {
		c.invalid = true
		return
	}
	c.data[index] = data
	c.bytes += len(data)
}

func (c *iccChunks) profile() []byte {
	if c.invalid || c.bytes < 132 {
		return nil
	}
	profile := make([]byte, 0, c.bytes)
	for _, chunk := range c.data {
		if chunk == nil {
			return nil
		}
		profile = append(profile, chunk...)
	}
	if binary.BigEndian.Uint32(profile) != uint32(len(profile)) || string(profile[36:40]) != "acsp" {
		return nil
	}
	return profile
}

type cmsAPI struct {
	openProfile     func(unsafe.Pointer, uint32) uintptr
	closeProfile    func(uintptr) int32
	createSRGB      func() uintptr
	space           func(uintptr) uint32
	createTransform func(uintptr, uint32, uintptr, uint32, uint32, uint32) uintptr
	deleteTransform func(uintptr)
	transform       func(uintptr, unsafe.Pointer, unsafe.Pointer, uint32)
	version         func() int32
}

var getCMS = sync.OnceValue(loadCMS)

func colorCacheKey() string {
	if cms := getCMS(); cms != nil {
		return "icc-v1-lcms-" + strconv.Itoa(int(cms.version()))
	}
	return "icc-v1-unavailable"
}

var ErrColorUnreliable = errors.New("预览色彩不可靠，无法生成可上传的 sRGB JPEG")

func (cms *cmsAPI) prepareColor(ctx context.Context, src image.Image, meta Metadata, profile []byte, maxEdge int) (image.Image, Metadata, error) {
	if meta.ColorStatus == ColorUnreliable {
		return resize(src, maxEdge), meta, ctx.Err()
	}
	if !meta.HasICC {
		if _, cmyk := src.(*image.CMYK); cmyk {
			meta.ColorStatus = ColorUnreliable
			meta.ColorWarning = "CMYK JPEG 缺少 ICC 配置，当前预览色彩不可靠"
		} else {
			meta.ColorStatus = ColorAssumedSRGB
		}
		return resize(src, maxEdge), meta, ctx.Err()
	}
	if cms == nil {
		meta.ColorStatus = ColorUnreliable
		meta.ColorWarning = "本机缺少可用的 Little CMS 2，当前 ICC 预览色彩不可靠"
		return resize(src, maxEdge), meta, ctx.Err()
	}
	converted, err := cms.convert(ctx, src, profile, maxEdge)
	if ctx.Err() != nil {
		return nil, meta, ctx.Err()
	}
	if err != nil {
		meta.ColorStatus = ColorUnreliable
		meta.ColorWarning = "ICC 配置无效或与图像不匹配，当前预览色彩不可靠"
		return resize(src, maxEdge), meta, ctx.Err()
	}
	meta.ColorStatus = ColorConvertedSRGB
	return converted, meta, nil
}

// Little CMS TYPE_*_8 formatters from lcms2.h, encoding colorspace,
// channel count and sample size.
const (
	cmsGray8                  = 3<<16 | 1<<3 | 1
	cmsRGB8                   = 4<<16 | 3<<3 | 1
	cmsCMYK8                  = 6<<16 | 4<<3 | 1
	cmsGray                   = 0x47524159 // GRAY
	cmsRGB                    = 0x52474220 // RGB followed by a space
	cmsCMYK                   = 0x434d594b // CMYK
	cmsRelativeColorimetric   = 1
	cmsBlackPointCompensation = 0x2000
)

func (cms *cmsAPI) convert(ctx context.Context, src image.Image, profile []byte, maxEdge int) (image.Image, error) {
	if len(profile) == 0 {
		return nil, errors.New("missing ICC profile")
	}
	defer runtime.KeepAlive(profile)
	input := cms.openProfile(unsafe.Pointer(&profile[0]), uint32(len(profile)))
	if input == 0 {
		return nil, errors.New("invalid ICC profile")
	}
	defer cms.closeProfile(input)
	bounds := src.Bounds()
	format, signature, channels := uint32(cmsRGB8), uint32(cmsRGB), 3
	switch src.(type) {
	case *image.Gray:
		format, signature, channels = cmsGray8, cmsGray, 1
	case *image.CMYK:
		format, signature, channels = cmsCMYK8, cmsCMYK, 4
	}
	if cms.space(input) != signature {
		return nil, errors.New("ICC profile colorspace does not match JPEG pixels")
	}
	output := cms.createSRGB()
	if output == 0 {
		return nil, errors.New("cannot create destination sRGB profile")
	}
	defer cms.closeProfile(output)
	transform := cms.createTransform(input, format, output, cmsRGB8, cmsRelativeColorimetric, cmsBlackPointCompensation)
	if transform == 0 {
		return nil, errors.New("could not transform ICC profile to sRGB")
	}
	defer cms.deleteTransform(transform)
	rows := convertedRows{
		ctx: ctx, cms: cms, transform: transform, source: src,
		input:  make([]byte, bounds.Dx()*channels),
		pixels: [2][]byte{make([]byte, bounds.Dx()*3), make([]byte, bounds.Dx()*3)},
		cached: [2]int{-1, -1},
	}
	if maxEdge > 0 && max(bounds.Dx(), bounds.Dy()) > maxEdge {
		// Scale transformed rows directly so thumbnails don't need a full
		// frame of extra RGBA storage.
		return resize(&rows, maxEdge), ctx.Err()
	}
	out := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := range bounds.Dy() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := rows.row(y)
		for x := range bounds.Dx() {
			index := y*out.Stride + x*4
			out.Pix[index+0], out.Pix[index+1], out.Pix[index+2], out.Pix[index+3] = row[x*3], row[x*3+1], row[x*3+2], 255
		}
	}
	return out, nil
}

type convertedRows struct {
	ctx       context.Context
	cms       *cmsAPI
	transform uintptr
	source    image.Image
	input     []byte
	pixels    [2][]byte
	cached    [2]int
}

func (r *convertedRows) ColorModel() color.Model { return color.RGBAModel }

func (r *convertedRows) Bounds() image.Rectangle {
	bounds := r.source.Bounds()
	return bounds.Sub(bounds.Min)
}

func (r *convertedRows) At(x, y int) color.Color {
	if !image.Pt(x, y).In(r.Bounds()) {
		return color.RGBA{}
	}
	row := r.row(y)
	return color.RGBA{R: row[x*3], G: row[x*3+1], B: row[x*3+2], A: 255}
}

func (r *convertedRows) row(y int) []byte {
	parity := y & 1
	row := r.pixels[parity]
	if r.cached[parity] == y || r.ctx.Err() != nil {
		return row
	}
	bounds := r.source.Bounds()
	minX, sourceY := bounds.Min.X, bounds.Min.Y+y
	width := bounds.Dx()
	switch src := r.source.(type) {
	case *image.YCbCr:
		for x := range width {
			c := src.YCbCrAt(minX+x, sourceY)
			r.input[x*3], r.input[x*3+1], r.input[x*3+2] = color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
		}
	case *image.Gray:
		index := src.PixOffset(minX, sourceY)
		copy(r.input, src.Pix[index:index+width])
	case *image.CMYK:
		index := src.PixOffset(minX, sourceY)
		copy(r.input, src.Pix[index:index+width*4])
	default:
		for x := range width {
			red, green, blue, _ := src.At(minX+x, sourceY).RGBA()
			r.input[x*3], r.input[x*3+1], r.input[x*3+2] = byte(red>>8), byte(green>>8), byte(blue>>8)
		}
	}
	r.cms.transform(r.transform, unsafe.Pointer(&r.input[0]), unsafe.Pointer(&row[0]), uint32(width))
	runtime.KeepAlive(r)
	r.cached[parity] = y
	return row
}
