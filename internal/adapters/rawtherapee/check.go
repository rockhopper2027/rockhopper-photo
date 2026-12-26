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
	"io"
	"os"
	"syscall"
)

const srgbProfileSHA = "17aebbdf8a88c39b07eb881dcd824eb1cf9828914d5e74a7324d7a31045e8871"
const rawReferenceMargin = 16

func Check(path string, plan Plan, protection Protection) (Candidate, error) {
	if err := plan.Validate(protection); err != nil {
		return Candidate{}, err
	}
	contents, err := readCheckedJPEG(context.Background(), path)
	if err != nil {
		return Candidate{}, err
	}
	if err := checkMarkers(contents); err != nil {
		return Candidate{}, err
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(contents))
	if err != nil {
		return Candidate{}, fmt.Errorf("invalid JPEG header: %w", err)
	}
	width, height := protection.Width, protection.Height
	margin := 0
	if plan.Crop != nil {
		width, height = plan.Crop.Width, plan.Crop.Height
	} else if !protection.ExactDimensions {
		// A RAW engine may include a small active area that the camera crops from its JPEGs.
		margin = rawReferenceMargin
	}
	if !matchesReference(config.Width, config.Height, width, height, margin) ||
		int64(config.Width)*int64(config.Height) > 120_000_000 {
		return Candidate{}, fmt.Errorf("unexpected oriented dimensions %d×%d (expected %d×%d +%d)", config.Width, config.Height, width, height, margin)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(contents))
	if err != nil {
		return Candidate{}, fmt.Errorf("unable to decode JPEG: %w", err)
	}
	if err := checkPixels(decoded); err != nil {
		return Candidate{}, err
	}
	digest := sha256.Sum256(contents)
	return Candidate{Path: path, SHA256: hex.EncodeToString(digest[:]), Width: config.Width, Height: config.Height}, nil
}

func readCheckedJPEG(ctx context.Context, path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 {
		return nil, errors.New("invalid or unsupported JPEG file size")
	}
	contents, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, (128<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(contents) > 128<<20 || !bytes.HasSuffix(contents, []byte{255, 217}) {
		return nil, errors.New("truncated or unsupported JPEG")
	}
	return contents, nil
}

func matchesReference(width, height, referenceWidth, referenceHeight, margin int) bool {
	return width >= referenceWidth && height >= referenceHeight && width-referenceWidth <= margin && height-referenceHeight <= margin
}

func checkMarkers(contents []byte) error {
	return inspectMarkers(contents, 0x11, nil)
}

func inspectMarkers(contents []byte, lumaSampling byte, embeddedICC *bytes.Buffer) error {
	if !bytes.HasPrefix(contents, []byte{255, 216}) {
		return errors.New("output must be JPEG")
	}
	var chunks [][]byte
	samplingOK := false
	scanOK := false
	header := contents[2:]
	for len(header) >= 4 && header[0] == 255 {
		for len(header) >= 2 && header[1] == 255 {
			header = header[1:]
		}
		if len(header) < 4 {
			break
		}
		marker := header[1]
		length := int(binary.BigEndian.Uint16(header[2:]))
		if length < 2 || length > len(header)-2 {
			return errors.New("malformed JPEG segment")
		}
		segment := header[4 : length+2]
		header = header[length+2:]
		if marker == 0xda {
			scanOK = singleJPEGScan(header)
			break
		}
		switch marker {
		case 0xc0, 0xc1:
			if len(segment) != 15 || segment[0] != 8 || segment[5] != 3 || segment[7] != lumaSampling || segment[10] != 0x11 || segment[13] != 0x11 {
				if lumaSampling == 0x11 {
					return errors.New("JPEG output must have 8-bit 4:4:4 color")
				}
				return errors.New("JPEG preset output must have 8-bit 4:2:0 color")
			}
			samplingOK = true
		case 0xe0:
			if len(segment) != 14 || !bytes.HasPrefix(segment, []byte("JFIF\x00")) ||
				segment[12] != 0 || segment[13] != 0 {
				return errors.New("unexpected JPEG APP0 metadata")
			}
		case 0xe1:
			if bytes.HasPrefix(segment, []byte("Exif\x00\x00")) && !uprightExif(segment[6:]) {
				return errors.New("JPEG output has unexpected orientation")
			}
			return errors.New("unexpected EXIF or XMP in JPEG output")
		case 0xe2:
			if !bytes.HasPrefix(segment, []byte("ICC_PROFILE\x00")) {
				return errors.New("unexpected JPEG APP2 metadata")
			}
			if len(segment) < 15 || segment[13] == 0 || segment[12] == 0 || segment[12] > segment[13] {
				return errors.New("invalid JPEG ICC segment")
			}
			if chunks == nil {
				chunks = make([][]byte, int(segment[13]))
			}
			index := int(segment[12]) - 1
			if len(chunks) != int(segment[13]) || chunks[index] != nil {
				return errors.New("inconsistent JPEG ICC segments")
			}
			chunks[index] = segment[14:]
		case 0xee:
			if len(segment) != 12 || !bytes.HasPrefix(segment, []byte("Adobe")) {
				return errors.New("unexpected JPEG APP14 metadata")
			}
		default:
			if marker == 0xfe || (marker >= 0xe0 && marker <= 0xef) {
				return errors.New("unexpected metadata in JPEG output")
			}
		}
	}
	if !scanOK {
		return errors.New("JPEG output must contain one complete scan without trailing metadata")
	}
	if !samplingOK {
		return errors.New("missing JPEG sampling data")
	}
	hash := sha256.New()
	for _, chunk := range chunks {
		if chunk == nil {
			return errors.New("incomplete JPEG ICC profile")
		}
		hash.Write(chunk)
	}
	if hex.EncodeToString(hash.Sum(nil)) != srgbProfileSHA {
		return errors.New("JPEG does not contain the expected RawTherapee sRGB profile")
	}
	if embeddedICC != nil {
		for _, chunk := range chunks {
			embeddedICC.Write(chunk)
		}
	}
	return nil
}

// RawTherapee export uses a single sequential JPEG scan. Validate the scan's
// marker boundaries to reject content after EOI or metadata inside the scan.
func singleJPEGScan(scan []byte) bool {
	for offset := 0; offset < len(scan); offset++ {
		if scan[offset] != 0xff {
			continue
		}
		offset++
		for offset < len(scan) && scan[offset] == 0xff {
			offset++
		}
		if offset >= len(scan) {
			return false
		}
		switch marker := scan[offset]; {
		case marker == 0x00 || (marker >= 0xd0 && marker <= 0xd7):
		case marker == 0xd9:
			return offset == len(scan)-1
		default:
			return false
		}
	}
	return false
}

func uprightExif(tiff []byte) bool {
	if len(tiff) < 8 {
		return false
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch string(tiff[:2]) {
	case "II":
	case "MM":
		order = binary.BigEndian
	default:
		return false
	}
	offset := int64(order.Uint32(tiff[4:]))
	if order.Uint16(tiff[2:]) != 42 || offset < 8 || offset > int64(len(tiff)-2) {
		return false
	}
	ifd := tiff[offset:]
	count := int(order.Uint16(ifd))
	if len(ifd) < 2+count*12 {
		return false
	}
	for index := range count {
		entry := ifd[2+index*12:]
		if order.Uint16(entry) == 0x112 {
			return order.Uint16(entry[2:]) == 3 && order.Uint32(entry[4:]) == 1 && order.Uint16(entry[8:]) == 1
		}
	}
	return true
}

func checkPixels(img image.Image) error {
	bounds := img.Bounds()
	var magenta, samples int
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			r, g, b, _ := img.At(bounds.Min.X+(2*x+1)*bounds.Dx()/128, bounds.Min.Y+(2*y+1)*bounds.Dy()/128).RGBA()
			if r > 15000 && b > 15000 && min(r, b) > g+12000 {
				magenta++
			}
			samples++
		}
	}
	if magenta*100 >= samples*96 {
		return errors.New("severe whole-frame magenta cast")
	}
	if bounds.Dx() >= 32 && bounds.Dy() >= 32 {
		for side := range 4 {
			if suspiciousBorder(img, side) {
				return errors.New("unexpected solid image border")
			}
		}
	}
	return nil
}

func suspiciousBorder(img image.Image, side int) bool {
	bounds := img.Bounds()
	var reference [3]uint32
	var outerSimilar, outerSolid int
	var transitions [129]int
	limit := min(128, min(bounds.Dx(), bounds.Dy())/6)
	for sample := range 64 {
		x := bounds.Min.X + (2*sample+1)*bounds.Dx()/128
		y := bounds.Min.Y + (2*sample+1)*bounds.Dy()/128
		var dx, dy int
		switch side {
		case 0:
			y, dy = bounds.Min.Y, 1
		case 1:
			y, dy = bounds.Max.Y-1, -1
		case 2:
			x, dx = bounds.Min.X, 1
		case 3:
			x, dx = bounds.Max.X-1, -1
		}
		r, g, b, _ := img.At(x, y).RGBA()
		if sample == 0 {
			reference = [3]uint32{r, g, b}
		}
		if similar(reference, r, g, b) {
			outerSimilar++
		}
		r, g, b, _ = img.At(x+dx, y+dy).RGBA()
		if similar(reference, r, g, b) {
			outerSolid++
		}
		previousSimilar := similar(reference, r, g, b)
		for depth := 2; depth <= limit; depth++ {
			r, g, b, _ = img.At(x+dx*depth, y+dy*depth).RGBA()
			currentSimilar := similar(reference, r, g, b)
			change := max(distance(reference[0], r), distance(reference[1], g), distance(reference[2], b))
			if previousSimilar && change > 20*257 {
				transitions[depth]++
				break
			}
			previousSimilar = currentSimilar
		}
	}
	if outerSimilar < 63 || outerSolid < 63 {
		return false
	}
	for depth := 2; depth <= limit; depth++ {
		nearby := transitions[depth-1] + transitions[depth]
		if depth < limit {
			nearby += transitions[depth+1]
		}
		if nearby >= 48 {
			return true
		}
	}
	return false
}

func similar(reference [3]uint32, r, g, b uint32) bool {
	return max(distance(reference[0], r), distance(reference[1], g), distance(reference[2], b)) <= 9*257
}

func distance(a, b uint32) uint32 { return max(a, b) - min(a, b) }
