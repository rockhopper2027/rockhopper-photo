package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	cat "autophoto/internal/adapters/catalog"

	u "github.com/egoist/mygo/ui"
)

// A row has a common image height but keeps each frame's aspect ratio. Rows
// are virtualized; a 240-frame page never has to decode 240 previews at once.
type photoRow struct {
	start, end int
	height     float32
}
type photoGrid struct {
	list   u.ListState
	focus  bool
	anchor int
	top    int
	reveal int // one-based; zero leaves the scroll position alone
	width  float32
}

func (g *photoGrid) reset() {
	g.anchor, g.reveal, g.top = -1, 0, 0
	g.list.ScrollTo(0, u.Start)
}
func (g *photoGrid) ScrollIntoView(index int) { g.reveal = index + 1 }

const (
	photoGap      float32 = 12
	captionHeight float32 = 26
)

func aspect(p cat.Photo) float32 {
	if p.Width <= 0 || p.Height <= 0 {
		return 1.5
	}
	return min(3, max(.45, float32(p.Width)/float32(p.Height)))
}

// Prefer lines close to the chosen height over a rigid column count. A short
// last line stays left aligned and never blows one small frame up to full width.
func layoutPhotos(ps []cat.Photo, width, target float32) []photoRow {
	width = max(width, 1)
	var out []photoRow
	for first := 0; first < len(ps); {
		last := first
		var sum, h float32
		for last < len(ps) {
			r := aspect(ps[last])
			next := (width - float32(last-first)*photoGap) / (sum + r)
			if sum > 0 && next < target && h-target < target-next {
				break
			}
			sum += r
			last++
			h = next
			if h <= target {
				break
			}
		}
		if last == len(ps) {
			limit := target
			if first == 0 {
				limit = target * 1.45
			}
			h = min(h, limit)
		}
		out = append(out, photoRow{first, last, h})
		first = last
	}
	return out
}

func (a *Desktop) photoGrid(c *u.Context, width float32) {
	target := float32(182)
	if a.thumbSize == "小" {
		target = 126
	} else if a.thumbSize == "大" {
		target = 254
	}
	width = max(width, 180)
	rows := layoutPhotos(a.photos, width, target)
	if len(a.photos) == 1 && a.matched == 1 && len(a.extraHits) == 0 {
		_, height := c.Size()
		space := height - 224
		if len(a.evidence.Counts) > 0 {
			space -= 36
		}
		if a.rosterID != 0 {
			space -= 38
		}
		if a.matchStyle != nil {
			space -= 46
		}
		if a.expandedEvidence {
			space -= 64
		}
		rows[0].height = min(max(180, space), width/aspect(a.photos[0]), target*3.1)
	}
	grid := &a.grid
	if grid.width != width {
		if grid.width > 0 && grid.reveal == 0 {
			top, _ := grid.list.Visible()
			prev := layoutPhotos(a.photos, grid.width, target)
			if top >= 0 && top < len(prev) {
				grid.ScrollIntoView(prev[top].start)
			}
		}
		grid.width = width
	}
	if !c.FocusTakesText() && a.confirm == "" && a.albumForm == "" && !a.helpOpen && !a.filters {
		a.gridKeys(c, rows)
		// Removing the last checkmark can replace the whole result set.
		if a.queryPending {
			return
		}
	}
	if grid.reveal > 0 {
		i := grid.reveal - 1
		for n, r := range rows {
			if r.start <= i && i < r.end {
				grid.list.ScrollIntoView(n)
				break
			}
		}
		grid.reveal = 0
	}
	u.List(c.Key("photos"), &grid.list, len(rows), func(n int) {
		r := rows[n]
		images := row(c).Height(r.height + captionHeight).Gap(photoGap).AlignItems(u.Stretch)
		if len(a.photos) == 1 && a.matched == 1 {
			images.Justify(u.Center)
		}
		images.Children(func() {
			for k := r.start; k < r.end; k++ {
				a.gridCell(c.Key(a.photos[k].ID), k, r.height)
			}
		})
	}).Grow(1).MinHeight(0).Gap(7).Focusable().FocusRing(false).Label("照片").ScrollbarInsets(2, 0, 2, 0)
	if grid.focus {
		grid.list.Focus(c)
		grid.focus = false
	}
	if top, _ := grid.list.Visible(); top >= 0 && top < len(rows) {
		grid.top = rows[top].start
	}
}

func (a *Desktop) gridCell(c *u.Context, k int, h float32) {
	p := a.photos[k]
	active := a.selection.Has(p.ID)
	box := u.Column(c).Width(aspect(p)*h).MinWidth(0).Shrink(1).Padding(0).Gap(0).AlignItems(u.Stretch).Role(u.RoleListItem).Label(p.Name).PositionInSet(k+1, len(a.photos)).AccessSelected(active)
	box.Children(func() {
		var pic *picture
		if len(a.photos) == 1 && a.matched == 1 {
			src := original(p)
			pic = a.screenPicture(src, false)
			if pic.bitmap == nil && pic.status == "正在读取…" {
				if prior := a.cachedPreview(src, false); prior != nil {
					pic = prior
				}
			}
		} else {
			pic = a.galleryPreview(original(p))
		}
		frame := u.Box(c).Height(h).Clip().Background(panel).Radius(4)
		frame.Children(func() {
			if pic.bitmap != nil {
				u.Image(c, pic.bitmap).Fill().Fit(u.Contain)
			} else if pic.status != "正在读取…" {
				u.Column(c).Fill().Center().Gap(6).Children(func() {
					u.Icon(c, iconPhoto).TextColor(muted).FontSize(22)
					label(c, "预览不可用").SingleLine()
				})
			}
			if active || box.Hovered() {
				outline := u.Box(c).Absolute().Left(0).Top(0).Fill().Radius(4).Border(1, secondary)
				if active {
					outline.Border(1, accent)
					if k == a.pos {
						outline.Border(2, accent)
					}
				}
				name := "加入选择"
				if active {
					name = "取消选择"
				}
				check := u.ButtonBase(c).Absolute().Top(3).Left(3).Size(32, 32).Center().Label(name + " " + p.Name).Tooltip(name).TabStop(false)
				check.Children(func() {
					ring := u.Box(c).Size(21, 21).Radius(11).Center()
					if active {
						ring.Background(accent).Children(func() {
							u.Icon(c, iconCheck).TextColor(bg).FontSize(16)
						})
					} else {
						ring.Background(u.RGBA(0, 0, 0, .45)).Border(1.5, ink)
					}
				})
				if check.Clicked() {
					a.toggleFrame(k)
					a.grid.list.Focus(c)
				}
			}
		})
		row(c).Height(captionHeight).Gap(5).MinWidth(0).Children(func() {
			name := u.Text(c, p.Name).SingleLine().FontSize(12).TextColor(secondary).Grow(1).MinWidth(0).Tooltip(p.Name)
			if active {
				name.TextColor(accent)
				if k == a.pos {
					name.Bold()
				}
			}
			if p.Stars > 0 {
				label(c, fmt.Sprintf("%d★", p.Stars)).TextColor(accent).SingleLine()
			}
			state := a.photoState(p)
			if state != "" {
				label(c, state).TextColor(accent).SingleLine().MinWidth(0)
			}
		})
	})
	if box.DoubleClicked() {
		a.pos = k
		a.openCurrent()
	} else if box.Clicked() {
		mods := box.ClickModifiers()
		if mods == 0 && active {
			a.pos, a.grid.anchor = k, k
		} else {
			a.selectFrame(k, mods)
		}
		a.grid.list.Focus(c)
	}
}
func (a *Desktop) photoState(p cat.Photo) string {
	if !p.Available {
		return "离线"
	}
	if p.Error != "" {
		return "异常"
	}
	if a.matchStyle != nil && p.ID == a.matchStyle.version.PhotoID {
		return "代表图"
	}
	if s := a.rosterLabels[p.ID]; s != "" {
		return s
	}
	if p.Flag != "" {
		return p.Flag
	}
	if p.EditStatus != "" {
		return p.EditStatus
	}
	if p.Exported {
		return "已交付"
	}
	return strings.Split(a.basis[p.ID], " · ")[0]
}

func (a *Desktop) selectFrame(k int, mods u.Modifiers) {
	if k < 0 || k >= len(a.photos) {
		return
	}
	g := &a.grid
	a.selectionEpoch++
	switch {
	case a.only && mods&u.Ctrl == 0:
		g.anchor = k
	case mods&u.Shift != 0 && !a.only && g.anchor >= 0 && g.anchor < len(a.photos):
		if mods&u.Ctrl == 0 {
			a.selection.Clear()
		}
		for i := min(k, g.anchor); i <= max(k, g.anchor); i++ {
			a.selection.Add(a.photos[i].ID)
		}
	case mods&u.Ctrl != 0:
		a.toggleFrame(k)
		return
	default:
		a.selection.Clear()
		a.selection.Add(a.photos[k].ID)
		g.anchor = k
	}
	a.pos = k
	a.scopeChoice = ""
}

// Arrow keys move to the nearest image center in the adjacent row, including
// rows with a different number of portrait frames.
func vertical(ps []cat.Photo, rows []photoRow, at, d int) int {
	n := slices.IndexFunc(rows, func(r photoRow) bool { return r.start <= at && at < r.end })
	if n < 0 {
		return 0
	}
	if n+d < 0 || n+d >= len(rows) {
		return at
	}
	center := func(r photoRow, k int) float32 {
		x := aspect(ps[k]) * r.height / 2
		for i := r.start; i < k; i++ {
			x += aspect(ps[i])*r.height + photoGap
		}
		return x
	}
	x := center(rows[n], at)
	next := rows[n+d]
	best, dist := next.start, float32(math.MaxFloat32)
	for i := next.start; i < next.end; i++ {
		delta := center(next, i) - x
		if delta*delta < dist {
			best, dist = i, delta*delta
		}
	}
	return best
}
func (a *Desktop) gridKeys(c *u.Context, rows []photoRow) {
	if c.Shortcut(u.Ctrl, u.KeyA) {
		a.selectionEpoch++
		for _, p := range a.photos {
			a.selection.Add(p.ID)
		}
		a.focusSelected()
		a.scopeChoice = ""
		return
	}
	if c.Shortcut(u.Ctrl, u.KeySpace) && !c.ShortcutRepeated() {
		a.toggleFrame(max(0, a.pos))
		return
	}
	if c.Shortcut(0, u.KeySpace) || c.Shortcut(0, u.KeyEnter) {
		if a.pos < 0 {
			if a.selection.Len() == 0 {
				a.selectFrame(0, 0)
			} else {
				a.focusSelected()
				a.pos = max(a.pos, 0)
			}
		}
		a.openCurrent()
		return
	}
	to := a.pos
	mod := c.Modifiers() & u.Shift
	switch {
	case c.Shortcut(mod, u.KeyHome):
		to = 0
	case c.Shortcut(mod, u.KeyEnd):
		to = len(a.photos) - 1
	case c.Shortcut(mod, u.KeyLeft):
		to = max(a.pos-1, 0)
	case c.Shortcut(mod, u.KeyRight):
		to = min(a.pos+1, len(a.photos)-1)
	case c.Shortcut(mod, u.KeyUp):
		to = vertical(a.photos, rows, a.pos, -1)
	case c.Shortcut(mod, u.KeyDown):
		to = vertical(a.photos, rows, a.pos, 1)
	default:
		if a.current().ID != 0 && a.selection.Has(a.current().ID) && (a.selection.Len() == 1 || a.only) {
			a.cullKeys(c)
		}
		return
	}
	a.selectFrame(to, mod)
	a.grid.ScrollIntoView(to)
}
