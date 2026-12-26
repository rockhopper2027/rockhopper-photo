// Package rawtherapee validates adjustments and isolates photo rendering and publication.
package rawtherapee

// Crop uses oriented source image pixel coordinates.
type Crop struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// CurvePoint is an interior point on a normalized luminance curve.
type CurvePoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// SplitToning assigns separate hue and saturation to shadows and highlights.
type SplitToning struct {
	ShadowHue           int `json:"shadow_hue"`
	ShadowSaturation    int `json:"shadow_saturation"`
	HighlightHue        int `json:"highlight_hue"`
	HighlightSaturation int `json:"highlight_saturation"`
}

// Plan is the complete allowlist of candidate adjustments.
type Plan struct {
	Intent         string       `json:"intent"`
	Exposure       float64      `json:"exposure"`
	Contrast       int          `json:"contrast"`
	Saturation     int          `json:"saturation"`
	Highlights     int          `json:"highlights"`
	Shadows        int          `json:"shadows"`
	Temperature    int          `json:"temperature,omitempty"`
	Tint           int          `json:"tint,omitempty"`
	Crop           *Crop        `json:"crop,omitempty"`
	Tone           int          `json:"tone,omitempty"`
	Vibrance       int          `json:"vibrance,omitempty"`
	BlackPoint     int          `json:"black_point,omitempty"`
	WhitePoint     int          `json:"white_point,omitempty"`
	Curve          []CurvePoint `json:"curve,omitempty"`
	SplitToning    *SplitToning `json:"split_toning,omitempty"`
	Denoise        int          `json:"denoise,omitempty"`
	Sharpen        int          `json:"sharpen,omitempty"`
	Straighten     float64      `json:"straighten,omitempty"`
	LensCorrection bool         `json:"lens_correction,omitempty"`
}

// Protection records the original oriented dimensions and frame lock.
// Supply camera metadata dimensions for a first neutral render, then use
// the validated neutral candidate dimensions with ExactDimensions set.
type Protection struct {
	Width           int
	Height          int
	LockFrame       bool
	ExactDimensions bool
}

// ProfileVersion identifies the application mapping from Plan to PP3.
const ProfileVersion = "autophoto-pp3-v2"

// LegacyProfileVersion can be requested to resume an existing ARW job.
const LegacyProfileVersion = "autophoto-pp3-v1"

type Engine struct {
	Path         string
	Version      string
	BinarySHA256 string
}

type RenderRequest struct {
	Source       string
	SourceSHA256 string
	Directory    string
	Plan         Plan
	Protection   Protection
	// ProfileVersion defaults to the current mapping when empty.
	ProfileVersion string
}

type Candidate struct {
	Path           string
	Profile        string
	EngineVersion  string
	ProfileVersion string
	SHA256         string
	Width          int
	Height         int
}

type PublishIntent struct {
	Target    string
	Temporary string
	SHA256    string
	Device    uint64
	Inode     uint64
}

type Receipt struct {
	Path   string
	SHA256 string
}

// DeliveryOptions describes the version label and JPEG export settings.
type DeliveryOptions struct {
	Style       string `json:"style,omitempty"`
	Version     int    `json:"version,omitempty"`
	JPEGQuality int    `json:"jpeg_quality,omitempty"`
	MaxEdge     int    `json:"max_edge,omitempty"`
}
