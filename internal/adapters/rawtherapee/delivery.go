package rawtherapee

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/draw"
)

// DeliveryName returns a basename. A caller handling a conflict can append
// another suffix before .jpg and retry the same no-overwrite publication.
func DeliveryName(source, style string, version int) (string, error) {
	if !supportedSource(source) || version < 1 {
		return "", errors.New("delivery name requires a supported source and a positive version")
	}
	base := filepath.Base(source)
	name := nameComponent(strings.TrimSuffix(base, filepath.Ext(base)), 140)
	if name == "" {
		name = "照片"
	}
	label := nameComponent(style, 65)
	if label == "" {
		label = "自定义"
	}
	return fmt.Sprintf("%s - %s - v%02d.jpg", name, label, version), nil
}

func nameComponent(value string, maxBytes int) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if len(value) > maxBytes {
		for !utf8.RuneStart(value[maxBytes]) {
			maxBytes--
		}
		value = value[:maxBytes]
	}
	return strings.Trim(value, " .")
}

// Validate checks the preset settings. Zero values preserve the working JPEG
// dimensions and avoid re-encoding unless the preset asks for a resize.
func (options DeliveryOptions) Validate() error {
	if options.Version < 0 || (options.JPEGQuality != 0 && (options.JPEGQuality < 50 || options.JPEGQuality > 100)) ||
		(options.MaxEdge != 0 && (options.MaxEdge < 256 || options.MaxEdge > 16384)) {
		return errors.New("invalid delivery preset version, JPEG quality, or maximum edge")
	}
	return nil
}

// PrepareDelivery stages a checked derivative. Persist the returned intent
// before calling Publish, which commits the staged bytes without overwriting.
func PrepareDelivery(ctx context.Context, candidate Candidate, target string, options DeliveryOptions) (PublishIntent, error) {
	if err := ctx.Err(); err != nil {
		return PublishIntent{}, err
	}
	if err := options.Validate(); err != nil {
		return PublishIntent{}, err
	}
	if options.JPEGQuality == 0 && options.MaxEdge == 0 {
		return prepareCopy(ctx, candidate, target)
	}
	if !validSHA(candidate.SHA256) {
		return PublishIntent{}, errors.New("delivery requires a checked JPEG")
	}
	return prepare(target, func(temp *os.File) (string, error) {
		contents, err := readCheckedJPEG(ctx, candidate.Path)
		if err != nil {
			return "", err
		}
		digest := sha256.Sum256(contents)
		if hex.EncodeToString(digest[:]) != candidate.SHA256 {
			return "", errors.New("candidate changed after checking")
		}
		var profile bytes.Buffer
		if err := inspectMarkers(contents, 0x11, &profile); err != nil {
			return "", err
		}
		encoded, err := encodeDelivery(ctx, contents, profile.Bytes(), options)
		if err != nil {
			return "", err
		}
		if _, err := temp.Write(encoded); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		digest = sha256.Sum256(encoded)
		return hex.EncodeToString(digest[:]), nil
	})
}

// Dimensions gives the encoded pixel size for a validated preset, without upscaling.
func (options DeliveryOptions) Dimensions(width, height int) (int, int) {
	edge := max(width, height)
	if options.MaxEdge > 0 && edge > options.MaxEdge {
		return max(1, width*options.MaxEdge/edge), max(1, height*options.MaxEdge/edge)
	}
	return width, height
}

func encodeDelivery(ctx context.Context, contents, profile []byte, options DeliveryOptions) ([]byte, error) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(contents))
	if err != nil || config.Width < 16 || config.Height < 16 || int64(config.Width)*int64(config.Height) > 120_000_000 {
		return nil, errors.New("invalid delivery source dimensions")
	}
	if options.JPEGQuality == 0 && options.MaxEdge >= max(config.Width, config.Height) {
		return contents, nil
	}
	img, err := jpeg.Decode(contextReader{ctx, bytes.NewReader(contents)})
	if err != nil {
		return nil, err
	}
	width, height := options.Dimensions(config.Width, config.Height)
	if width != config.Width || height != config.Height {
		resized := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.ApproxBiLinear.Scale(resized, resized.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = resized
	}
	quality := options.JPEGQuality
	if quality == 0 {
		quality = 95
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	// The validated engine profile fits in one APP2 segment. Preserve it
	// since the JPEG encoder carries forward only pixel data.
	const iccMarker = "ICC_PROFILE\x00\x01\x01"
	if len(profile)+len(iccMarker)+2 > 65535 || jpegData.Len()+len(profile)+(4+len(iccMarker)) > 128<<20 {
		return nil, errors.New("encoded delivery exceeds JPEG limits")
	}
	encoded := make([]byte, 6, jpegData.Len()+len(profile)+(4+len(iccMarker)))
	copy(encoded, []byte{0xff, 0xd8, 0xff, 0xe2})
	binary.BigEndian.PutUint16(encoded[4:], uint16(len(profile)+len(iccMarker)+2))
	encoded = append(encoded, iccMarker...)
	encoded = append(encoded, profile...)
	encoded = append(encoded, jpegData.Bytes()[2:]...)
	if err := inspectMarkers(encoded, 0x22, nil); err != nil {
		return nil, err
	}
	verified, err := jpeg.Decode(contextReader{ctx, bytes.NewReader(encoded)})
	if err != nil || verified.Bounds().Dx() != width || verified.Bounds().Dy() != height {
		return nil, errors.New("unable to validate JPEG preset output or its dimensions")
	}
	if err := checkPixels(verified); err != nil {
		return nil, err
	}
	return encoded, ctx.Err()
}
