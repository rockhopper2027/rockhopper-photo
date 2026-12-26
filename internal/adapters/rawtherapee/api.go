// Package rawtherapee validates adjustments and isolates RAW rendering and publication.
package rawtherapee

// Crop uses oriented source image pixel coordinates.
type Crop struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Plan is the complete allowlist of candidate adjustments.
type Plan struct {
	Intent      string  `json:"intent"`
	Exposure    float64 `json:"exposure"`
	Contrast    int     `json:"contrast"`
	Saturation  int     `json:"saturation"`
	Highlights  int     `json:"highlights"`
	Shadows     int     `json:"shadows"`
	Temperature int     `json:"temperature,omitempty"`
	Crop        *Crop   `json:"crop,omitempty"`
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
const ProfileVersion = "autophoto-pp3-v1"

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
