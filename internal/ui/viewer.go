package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"context"
	"fmt"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
)

type source struct {
	offline         bool
	path, rev, name string
	crop            *rt.Crop
	width, height   int
}

func original(p cat.Photo) source {
	name := "JPEG 原图"
	if p.Format != "JPEG" {
		name = "相机内嵌预览"
	}
	return source{offline: !p.Available, path: p.Path, rev: p.Revision, name: name + "  ·  " + p.Name}
}
func candidate(c rt.Candidate, name string) source {
	return source{path: c.Path, rev: c.SHA256, name: name, width: c.Width, height: c.Height}
}

type picture struct {
	bitmap        *u.Bitmap
	status        string
	width, height int
	used          uint64
	stop          context.CancelFunc
	kind          media.Kind
}

func (a *Desktop) load(src source, kind media.Kind) *picture {
	// A replaced path can now refer to different pixels. Never let that
	// file populate a cache keyed by an older revision.
	if src.offline {
		return &picture{status: "原片离线，请重新定位"}
	}
	k := src.path + ":" + src.rev + ":" + string(kind)
	if p := a.pictures[k]; p != nil {
		p.used = a.frame
		return p
	}
	p := &picture{kind: kind, used: a.frame, status: "正在读取…"}
	if a.loading >= 4 && kind == media.Thumbnail || a.win == nil {
		return p
	}
	ctx, cancel := context.WithCancel(a.ctx)
	p.stop = cancel
	a.pictures[k] = p
	a.loading++
	edge := 1920
	if kind == media.Thumbnail {
		edge = 352
	} else if kind == media.Full {
		edge = 0
	}
	a.work(func() error {
		result, err := a.w.Cache.Load(ctx, src.path, src.rev, kind, edge, nil)
		var bitmap *u.Bitmap
		var w, h int
		if err == nil && ctx.Err() == nil {
			bounds := result.Image.Bounds()
			w = bounds.Dx()
			h = bounds.Dy()
			bitmap = u.NewBitmap(result.Image)
		}
		a.post(func() {
			a.loading--
			if a.pictures[k] != p {
				return
			}
			if err != nil {
				p.status = "无法解码，请检查预览"
				if kind != media.Thumbnail {
					p.status += " · " + err.Error()
				}
				return
			}
			p.bitmap = bitmap
			p.width = w
			p.height = h
			p.status = fmt.Sprintf("%d × %d", w, h)
			switch result.Metadata.ColorStatus {
			case media.ColorUnreliable:
				p.status += " · " + result.Metadata.ColorWarning
			case media.ColorConvertedSRGB:
				p.status += " · ICC → sRGB"
			case media.ColorAssumedSRGB:
				p.status += " · 假定 sRGB"
			}
		})
		return nil
	})
	return p
}
func (a *Desktop) trim() {
	var size int64
	for _, p := range a.pictures {
		size += int64(p.width) * int64(p.height) * 4
	}
	for k, p := range a.pictures {
		if p.used == a.frame {
			continue
		}
		if (a.page != viewer && a.page != studio && p.kind == media.Quick) || p.kind == media.Full || p.used+80 < a.frame || size > 48<<20 || p.bitmap == nil && p.used+2 < a.frame {
			size -= int64(p.width) * int64(p.height) * 4
			p.stop()
			delete(a.pictures, k)
		}
	}
}
func (a *Desktop) openCurrent() {
	if a.current().ID == 0 {
		return
	}
	a.openPair(nil)
}
func (a *Desktop) openPair(pair []source) {
	if a.page != viewer {
		a.previous = a.page
	}
	a.page = viewer
	a.pair = pair
	a.viewRefs = nil
	a.full = false
	a.compare = len(pair) > 1
	a.x = 0
	a.y = 0
}
func (a *Desktop) turn(d int) {
	if len(a.pair) > 0 {
		if len(a.pair) == 2 {
			a.pair[0], a.pair[1] = a.pair[1], a.pair[0]
		}
		return
	}
	if a.queryPending {
		return
	}
	if a.pos+d < 0 || a.pos+d >= len(a.photos) {
		a.turnPage(a.query.Offset + d*pageSize)
		return
	}
	if n := a.pos + d; n >= 0 && n < len(a.photos) {
		a.pos = n
		a.grid.ScrollIntoView(n)
		a.x = 0
		a.y = 0
		a.full = false
	}
}
func (a *Desktop) toggleFull() {
	if len(a.pair) == 0 && a.current().Format != "JPEG" {
		p := a.current()
		for _, j := range a.jobs {
			for _, item := range j.Items {
				if item.ID == p.ID && item.Revision == p.Revision && item.Baseline.Path != "" {
					a.openPair([]source{candidate(item.Baseline, "本地基准")})
					a.full = true
					a.viewRefs = []domain.Ref{item.Ref}
					return
				}
			}
		}
		a.immersive = false
		a.ask("原尺寸查看需要本机显影。将生成并保存此图的基准版，不发送给模型。", func() { a.propose(jobs.Base, "本地基准", a.w.Refs([]cat.Photo{p}), 0) })
		return
	}
	pair := append([]source{}, a.pair...)
	for k, src := range pair {
		if media.IsRAW(src.path) {
			var found bool
			for _, j := range a.jobs {
				for _, i := range j.Items {
					if i.Revision == src.rev && i.Baseline.Path != "" {
						pair[k] = candidate(i.Baseline, "本地基准")
						found = true
						break
					}
				}
				if found {
					break
				}
			}
			if !found {
				a.immersive = false
				a.notice = "请先在单张查看中生成本地基准，再比较原尺寸"
				return
			}
		}
	}
	a.pair = pair
	a.full = !a.full
	a.x = 0
	a.y = 0
}
func (a *Desktop) viewPhoto(c *u.Context) {
	if !a.typing && a.confirm == "" {
		if len(a.pair) == 0 {
			a.cullKeys(c)
		}
		if c.Shortcut(0, u.KeyLeft) {
			a.turn(-1)
		}
		if c.Shortcut(0, u.KeyRight) {
			a.turn(1)
		}
		if c.Shortcut(0, u.KeyF) {
			a.immersive = !a.immersive
		}
		if c.Shortcut(0, u.KeyZ) {
			a.toggleFull()
		}
		if c.Shortcut(0, u.KeySpace) && !c.ShortcutRepeated() && len(a.pair) == 0 && a.current().ID != 0 {
			p := a.current()
			if a.selection.Has(p.ID) {
				a.selection.Remove(p.ID)
			} else {
				a.selection.Add(p.ID)
			}
			if a.autoNext {
				a.turn(1)
			}
		}
		if c.Shortcut(0, u.KeyC) && len(a.pair) == 2 {
			a.compare = !a.compare
		}
	}
	if !a.immersive {
		row(c).Padding(10, 16).Children(func() {
			if u.Button(c, "返回").Clicked() {
				a.nav(a.previous)
				return
			}
			if u.Button(c, "‹").Clicked() {
				a.turn(-1)
			}
			if u.Button(c, "›").Clicked() {
				a.turn(1)
			}
			if len(a.pair) == 0 {
				label(c, fmt.Sprintf("%d / %d", a.query.Offset+a.pos+1, a.matched))
				u.Checkbox(c, &a.autoNext, "自动前进")
				if quiet(c, "摄影信息", a.showCamera).Clicked() {
					a.showCamera = !a.showCamera
				}
			}
			spacer(c)
			if len(a.pair) == 2 && quiet(c, "同步对比  C", a.compare).Clicked() {
				a.compare = !a.compare
			}
			if quiet(c, "适应窗口", !a.full).Clicked() {
				a.full = false
				a.x = 0
				a.y = 0
			}
			if quiet(c, "100%  Z", a.full).Clicked() {
				a.toggleFull()
			}
			if u.Button(c, "沉浸  F").Clicked() {
				a.immersive = true
			}
		})
	}
	pair := a.pair
	if len(pair) == 0 {
		if p := a.current(); p.ID != 0 {
			pair = []source{original(p)}
		}
	} else if !a.compare {
		pair = pair[:1]
	}
	u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Gap(3).Background(bg).Children(func() {
		if a.showCamera && len(a.pair) == 0 && a.current().ID != 0 && !a.immersive {
			u.Scroll(c).Width(236).Padding(12).Gap(10).Children(func() { a.cameraInfo(c, a.current()) })
		}
		for _, src := range pair {
			u.Column(c).Grow(1).Width(0).MinWidth(0).Children(func() {
				kind := media.Quick
				if a.full {
					kind = media.Full
				}
				p := a.load(src, kind)
				if kind == media.Quick && len(a.pair) == 0 && p.bitmap != nil {
					for _, n := range []int{a.pos + 1, a.pos - 1} {
						if n >= 0 && n < len(a.photos) && a.photos[n].Available {
							a.load(original(a.photos[n]), media.Quick)
						}
					}
				}
				box := u.Box(c).Grow(1).MinHeight(0).Clip().Background(u.Hex("#0e0f10"))
				r := box.Bounds()
				box.Children(func() {
					if p.bitmap == nil && !a.full && len(a.pair) == 0 && p.status == "正在读取…" {
						thumb := a.load(src, media.Thumbnail)
						if thumb.bitmap != nil {
							u.Image(c, thumb.bitmap).Fill().Fit(u.Contain)
							return
						}
					}
					if p.bitmap == nil {
						u.Column(c).Fill().Center().Children(func() { label(c, p.status) })
						return
					}
					w, h := float32(p.width), float32(p.height)
					scale := min(r.W/w, r.H/h)
					if a.full {
						scale = 1
						if a.win != nil {
							scale = 1 / float32(max(1, mygo.Screen.DisplayMatching(a.win.Bounds()).ScaleFactor))
						}
					}
					w *= scale
					h *= scale
					x, y := (r.W-w)/2, (r.H-h)/2
					if a.full {
						if cr := src.crop; cr != nil && src.width != 0 && src.height != 0 {
							x += w * (0.5 - (float32(cr.X)+float32(cr.Width)*0.5)/float32(src.width))
							y += h * (0.5 - (float32(cr.Y)+float32(cr.Height)*0.5)/float32(src.height))
						}
						x += a.x
						y += a.y
					}
					if r.W == 0 || r.H == 0 {
						u.Image(c, p.bitmap).Fill().Fit(u.Contain)
						c.Invalidate()
						return
					}
					u.Image(c, p.bitmap).Absolute().Left(x).Top(y).Size(w, h).Fit(u.FillBox)
					if crop := src.crop; crop != nil && src.width > 0 && src.height > 0 {
						sx, sy := w/float32(src.width), h/float32(src.height)
						u.Box(c).Absolute().Left(x+float32(crop.X)*sx).Top(y+float32(crop.Y)*sy).Size(float32(crop.Width)*sx, float32(crop.Height)*sy).Border(2, accent)
					}
				})
				if dx, dy, ok := box.Dragged(); ok && a.full {
					a.x += dx
					a.y += dy
				}
				if box.DoubleClicked() {
					a.toggleFull()
				}
				if !a.immersive {
					label(c, src.name+"  ·  "+p.status).SingleLine().Padding(8, 12)
				}
			})
		}
	})
	if !a.immersive {
		if len(a.pair) == 0 {
			a.cullBar(c)
		} else {
			label(c, "方向键翻片或切换版本   ·   空格选择   ·   拖动查看原尺寸   ·   Esc 返回   ·   显示器 ICC 未校准").Padding(4, 14)
		}
	}
}

// Commit each decision before moving to the next frame, preserving undo order.
func (a *Desktop) markFrame(flag string, stars int) {
	p := a.current()
	if p.ID == 0 || a.queryPending {
		return
	}
	var change cat.Change
	if flag != "" {
		if flag == p.Flag {
			flag = ""
		}
		change.Flag = &flag
		p.Flag = flag
	} else {
		change.Stars = &stars
		p.Stars = stars
	}
	if err := a.w.Library.Organize(a.ctx, []int64{p.ID}, change); err != nil {
		a.notice = err.Error()
		return
	}
	a.photos[a.pos] = p
	if a.autoNext {
		a.turn(1)
	}
}
func (a *Desktop) undoFrame() {
	if err := a.w.Library.Undo(a.ctx); err != nil {
		a.notice = err.Error()
		return
	}
	a.reload()
}
func (a *Desktop) cullKeys(c *u.Context) {
	if c.Shortcut(u.Ctrl, u.KeyZ) && !c.ShortcutRepeated() {
		a.undoFrame()
		return
	}
	for k, key := range []u.Key{u.Key1, u.Key2, u.Key3, u.Key4, u.Key5} {
		if c.Shortcut(0, key) && !c.ShortcutRepeated() {
			a.markFrame("", k+1)
			return
		}
	}
	if c.Shortcut(0, u.KeyP) && !c.ShortcutRepeated() {
		a.markFrame("必选", 0)
	}
	if c.Shortcut(0, u.KeyX) && !c.ShortcutRepeated() {
		a.markFrame("排除", 0)
	}
}
func (a *Desktop) cullBar(c *u.Context) {
	p := a.current()
	row(c).Padding(6, 14).Children(func() {
		for k, flag := range []string{"必选", "排除"} {
			if quiet(c, flag+[]string{"  P", "  X"}[k], p.Flag == flag).Clicked() {
				a.markFrame(flag, 0)
			}
		}
		for n := 1; n <= 5; n++ {
			if quiet(c, fmt.Sprint(n)+"★", n == p.Stars).Clicked() {
				a.markFrame("", n)
			}
		}
		if quiet(c, "撤销整理", false).Clicked() {
			a.undoFrame()
		}
		spacer(c)
		label(c, fmt.Sprintf("空格选择 · 已选 %d 张 · Esc 返回", a.selection.Len()))
	})
}
