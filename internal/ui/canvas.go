package ui

import (
	"autophoto/internal/adapters/media"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
)

func zoomPointer(box u.Element, full bool) {
	if !full {
		box.Cursor(u.CursorZoomIn)
	} else if box.Pressed() {
		box.Cursor(u.CursorGrabbing)
	} else {
		box.Cursor(u.CursorGrab)
	}
}

// Keep the clicked point in image coordinates until the actual pixels arrive.
// A camera preview, exported JPEG and sensor can all have different sizes.
type detailPoint struct {
	path string
	x, y float32
}

func detailAt(box u.Element, src source, pic *picture) detailPoint {
	r := box.Bounds()
	if r.W <= 0 || r.H <= 0 || pic.width == 0 || pic.height == 0 {
		return detailPoint{}
	}
	x, y, _ := box.PointerPosition()
	fit := min(r.W/float32(pic.width), r.H/float32(pic.height))
	dx := (r.W/2 - x) / (float32(pic.width) * fit)
	dy := (r.H/2 - y) / (float32(pic.height) * fit)
	if dx < -.5 || dx > .5 || dy < -.5 || dy > .5 {
		return detailPoint{}
	}
	return detailPoint{path: src.path, x: dx, y: dy}
}

func (a *Desktop) centerDetail(src source, pic *picture, r u.Rect, x, y *float32) {
	if a.detail.path == "" || a.detail.path != src.path || pic.bitmap == nil {
		return
	}
	scale := a.screenScale()
	w, h := float32(pic.width)/scale, float32(pic.height)/scale
	*x = clampedShift(a.detail.x*w, r.W, w)
	*y = clampedShift(a.detail.y*h, r.H, h)
	a.detail = detailPoint{}
}

func (a *Desktop) screenScale() float32 {
	if a.win == nil {
		return 1
	}
	return float32(max(1, mygo.Screen.DisplayMatching(a.win.Bounds()).ScaleFactor))
}

// Both the canvas and the film viewer must agree on which pixels 100% means.
// RAW previews are the camera JPEG. Only an explicit development action creates
// a local baseline; toggling magnification never sends a request or starts a job.
func (a *Desktop) screenPicture(src source, full bool) *picture {
	switch {
	case src.offline:
		return &picture{status: "原片离线，请重新定位"}
	case src.path == "":
		return &picture{status: src.name}
	case !full:
		return a.load(src, media.Quick)
	case media.IsRAW(src.path):
		return a.loadPicture(src, embeddedPixels, media.Quick)
	default:
		return a.load(src, media.Full)
	}
}

func (a *Desktop) cachedPreview(src source, full bool) *picture {
	if src.offline || src.path == "" {
		return nil
	}
	kinds := []media.Kind{galleryPreview, media.Thumbnail}
	if full {
		kinds = []media.Kind{media.Quick, galleryPreview, media.Thumbnail}
	}
	for _, kind := range kinds {
		if p := a.pictures[src.path+":"+src.rev+":"+string(kind)]; p != nil && p.bitmap != nil {
			p.used = a.frame
			return p
		}
	}
	return nil
}

func clampedShift(value, viewport, content float32) float32 {
	limit := max(0, (content-viewport)/2)
	return max(-limit, min(limit, value))
}

// Draw uses the box from the current layout. Element.Bounds is the previous
// frame, which would clip an image for a frame (or until the next key press)
// when toggling the inspector, a comparison or immersive mode.
func (a *Desktop) paintPhoto(c *u.Context, box u.Element, src source, pic *picture, full bool, panX, panY *float32) {
	if pic.bitmap == nil {
		box.Children(func() {
			if pic.status == "正在读取…" {
				if old := a.cachedPreview(src, full); old != nil {
					u.Image(c, old.bitmap).Fill().Fit(u.Contain)
					return
				}
			}
			u.Column(c).Fill().Center().Padding(22).Children(func() { label(c, pic.status) })
		})
		return
	}
	scale := float32(0)
	if full {
		scale = 1 / a.screenScale()
	}
	// The second pane can set the shared center after the first is laid out.
	// Both draws must use the final position from this frame.
	box.Draw(func(p *u.Painter, r u.Rect) { drawPhoto(p, r, src, pic, scale, *panX, *panY) })
}

func drawPhoto(p *u.Painter, r u.Rect, src source, pic *picture, scale, panX, panY float32) {
	if r.W <= 0 || r.H <= 0 || pic.bitmap == nil {
		return
	}
	w, h := float32(pic.width), float32(pic.height)
	full := scale > 0
	if !full {
		scale = min(r.W/w, r.H/h)
	}
	w *= scale
	h *= scale
	x, y := r.X+(r.W-w)/2, r.Y+(r.H-h)/2
	if full {
		if cr := src.crop; cr != nil && src.width > 0 && src.height > 0 {
			panX += w * (.5 - (float32(cr.X)+float32(cr.Width)*.5)/float32(src.width))
			panY += h * (.5 - (float32(cr.Y)+float32(cr.Height)*.5)/float32(src.height))
		}
		x += clampedShift(panX, r.W, w)
		y += clampedShift(panY, r.H, h)
	}
	p.Clip(r, 0, func() {
		p.Image(pic.bitmap, u.Rect{X: x, Y: y, W: w, H: h}, u.FillBox)
		if cr := src.crop; cr != nil && src.width > 0 && src.height > 0 {
			sx, sy := w/float32(src.width), h/float32(src.height)
			p.Stroke(u.Rect{X: x + float32(cr.X)*sx, Y: y + float32(cr.Y)*sy, W: float32(cr.Width) * sx, H: float32(cr.Height) * sy}, accent, 0, 2)
		}
	})
}
func (a *Desktop) pan(r u.Rect, pic *picture, dx, dy float32, x, y *float32) {
	scale := a.screenScale()
	*x = clampedShift(*x+dx, r.W, float32(pic.width)/scale)
	*y = clampedShift(*y+dy, r.H, float32(pic.height)/scale)
}
