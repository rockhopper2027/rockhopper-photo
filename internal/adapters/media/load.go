package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
)

const maxDecodedPixels = 64_000_000

// A single decode at a time bounds the decoder's peak storage on rapid navigation.
var decodeSlot = make(chan struct{}, 1)

func Load(ctx context.Context, path string, kind Kind, maxEdge int, develop Developer) (Result, error) {
	file, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	return loadFile(ctx, file, path, kind, maxEdge, develop)
}

func loadFile(ctx context.Context, file *os.File, path string, kind Kind, maxEdge int, develop Developer) (Result, error) {
	if kind != Thumbnail && kind != Quick && kind != Full {
		return Result{}, errors.New("invalid preview kind")
	}
	if maxEdge < 0 || maxEdge > 16384 {
		return Result{}, errors.New("invalid preview dimensions")
	}
	select {
	case decodeSlot <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer func() { <-decodeSlot }()
	if kind != Full && maxEdge == 0 {
		maxEdge = 2048
		if kind == Thumbnail {
			maxEdge = 256
		}
	}
	raw := IsRAW(path)
	meta, previews, err := inspect(ctx, file, path)
	if err != nil && !(raw && kind == Full && errors.Is(err, ErrNoPreview)) {
		return Result{}, err
	}
	if raw && kind == Full {
		if develop == nil {
			return Result{}, ErrDeveloperRequired
		}
		img, err := develop(ctx, path)
		if err != nil {
			return Result{}, err
		}
		if img == nil {
			return Result{}, errors.New("RAW developer returned no image")
		}
		if err = ctx.Err(); err != nil {
			return Result{}, err
		}
		meta.ColorStatus = ColorUnreliable
		meta.ColorWarning = "显影回调未提供 ICC 信息，当前预览色彩未校验"
		return Result{Image: resize(img, maxEdge), Source: "RAW development", Metadata: meta}, nil
	}
	for i := range previews {
		index := len(previews) - 1 - i
		if kind == Thumbnail {
			index = i
		}
		p := previews[index]
		r := io.NewSectionReader(file, p.offset, p.length)
		config, derr := jpeg.DecodeConfig(contextReader{ctx, r})
		if derr == nil && int64(config.Width)*int64(config.Height) > maxDecodedPixels {
			derr = errors.New("JPEG exceeds decode pixel budget")
		}
		if derr == nil {
			_, derr = r.Seek(0, io.SeekStart)
		}
		var img image.Image
		if derr == nil {
			img, derr = jpeg.Decode(contextReader{ctx, r})
		}
		if derr == nil {
			if err = ctx.Err(); err != nil {
				return Result{}, err
			}
			source := "JPEG"
			orientation := meta.Orientation
			header, profile, headerErr := jpegHeader(contextReader{ctx, io.NewSectionReader(file, p.offset, p.length)}, true)
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			if headerErr != nil {
				header.ColorStatus = ColorUnreliable
				header.ColorWarning = "无法读取 JPEG 色彩信息，当前预览色彩不可靠"
			}
			meta.HasICC, meta.ColorStatus, meta.ColorWarning = header.HasICC, header.ColorStatus, header.ColorWarning
			if raw {
				source = strings.ToUpper(filepath.Ext(path)[1:]) + " embedded JPEG"
				if headerErr == nil && header.Orientation != 1 {
					orientation = header.Orientation
				}
				// Some cameras store their embedded preview in display orientation.
				if orientation >= 5 && meta.Width != meta.Height && ((config.Width > config.Height) != (meta.Width > meta.Height)) {
					orientation = 1
				}
			}
			prepared, preparedMeta, err := getCMS().prepareColor(ctx, img, meta, profile, maxEdge)
			if err != nil {
				return Result{}, err
			}
			return Result{Image: orient(prepared, orientation), Source: source, Metadata: preparedMeta}, nil
		}
		if !raw {
			return Result{}, fmt.Errorf("decode JPEG: %w", derr)
		}
		if err = ctx.Err(); err != nil {
			return Result{}, err
		}

	}
	return Result{}, ErrNoPreview
}

func resize(img image.Image, maxEdge int) image.Image {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	edge := max(w, h)
	if maxEdge == 0 || edge <= maxEdge {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, max(1, w*maxEdge/edge), max(1, h*maxEdge/edge)))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), img, bounds, draw.Src, nil)
	return out
}

func orient(img image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return img
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	outW, outH := w, h
	if orientation >= 5 {
		outW, outH = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			var sx, sy int
			switch orientation {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			out.Set(x, y, img.At(bounds.Min.X+sx, bounds.Min.Y+sy))
		}
	}
	return out
}

func UploadJPEG(ctx context.Context, path string, maxEdge int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return UploadJPEGFile(ctx, file, path, maxEdge)
}

// UploadJPEGFile re-encodes a preview from an already validated open source.
func UploadJPEGFile(ctx context.Context, file *os.File, path string, maxEdge int) ([]byte, error) {
	if maxEdge <= 0 || maxEdge > 1600 {
		return nil, errors.New("upload JPEG long edge must be between 1 and 1600 pixels")
	}
	result, err := loadFile(ctx, file, path, Quick, maxEdge, nil)
	if err != nil {
		return nil, err
	}
	if result.Metadata.ColorStatus == ColorUnreliable {
		return nil, fmt.Errorf("%w：%s", ErrColorUnreliable, result.Metadata.ColorWarning)
	}
	var output bytes.Buffer
	if err = jpeg.Encode(&output, result.Image, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	encoded := output.Bytes()
	if err := ValidateUploadJPEG(encoded, maxEdge); err != nil {
		return nil, err
	}
	return encoded, ctx.Err()
}

func ValidateUploadJPEG(encoded []byte, maxEdge int) error {
	if maxEdge <= 0 || maxEdge > 1600 {
		return errors.New("invalid upload bound")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(encoded))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || max(cfg.Width, cfg.Height) > maxEdge {
		return errors.New("invalid upload JPEG dimensions")
	}
	if len(encoded) < 4 || !bytes.Equal(encoded[len(encoded)-2:], []byte{0xff, 0xd9}) {
		return errors.New("invalid upload JPEG ending")
	}
	for offset := 2; offset < len(encoded)-1; {
		if encoded[offset] != 0xff {
			return errors.New("invalid upload JPEG marker")
		}
		code := encoded[offset+1]
		if offset+4 > len(encoded) {
			break
		}
		size := int(encoded[offset+2])*256 + int(encoded[offset+3])
		if size < 2 || size > len(encoded)-offset-2 {
			break
		}
		if code == 0xda {
			// A fresh baseline encoder emits entropy bytes, escaped 0xff bytes and EOI.
			for pos := offset + 2 + size; pos < len(encoded)-2; pos++ {
				if encoded[pos] != 0xff {
					continue
				}
				pos++
				if encoded[pos] != 0 {
					return errors.New("unexpected JPEG metadata or marker after scan")
				}
			}
			return nil
		}
		if code >= 0xe0 && code <= 0xef || code == 0xfe {
			return errors.New("unexpected JPEG application metadata")
		}
		offset += 2 + size
	}
	return errors.New("invalid upload JPEG stream")
}
