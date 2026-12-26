package media

import (
	"context"
	"image"
	"time"
)

type Metadata struct {
	Width, Height, Orientation int
	Camera                     string
	TakenAt                    time.Time
	HasICC                     bool
	ColorStatus                ColorStatus
	ColorWarning               string
}

// ColorStatus describes the source pixels after Load prepares them for display.
type ColorStatus string

const (
	ColorAssumedSRGB   ColorStatus = "assumed-srgb"
	ColorConvertedSRGB ColorStatus = "converted-srgb"
	ColorUnreliable    ColorStatus = "unreliable"
)

type Kind string

const (
	Thumbnail Kind = "thumbnail"
	Quick     Kind = "quick"
	Full      Kind = "full"
)

type Result struct {
	Image    image.Image
	Source   string
	Metadata Metadata
}

type Developer func(ctx context.Context, path string) (image.Image, error)
