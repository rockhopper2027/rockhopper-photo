package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"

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
	return source{offline: !p.Available, path: p.Path, rev: p.Revision, name: name + "  ·  " + p.Name, width: p.Width, height: p.Height}
}
func (a *Desktop) openReceipt(i jobs.Item) {
	path := i.Receipt.Path
	a.openPair([]source{{path: path, rev: i.Receipt.SHA256, name: "最终成片   ·   " + filepath.Base(path)}})
	a.viewRefs = []domain.Ref{i.Ref}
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
	return a.loadPicture(src, kind, kind)
}

const (
	galleryPreview media.Kind = "gallery"
	embeddedPixels media.Kind = "embedded"
)

// Cameras often provide a tiny letterboxed thumbnail. Paint it immediately,
// then replace it with a downsample of the large embedded JPEG as slots free up.
// This never launches an engine or stores full-size RAW pixels in the cache.
func (a *Desktop) galleryPreview(src source) *picture {
	if media.IsRAW(src.path) {
		thumb := a.load(src, media.Thumbnail)
		if thumb.bitmap == nil || max(thumb.width, thumb.height) >= 352 {
			return thumb
		}
		if pic := a.loadPicture(src, galleryPreview, media.Quick); pic.bitmap != nil {
			return pic
		}
		return thumb
	}
	return a.loadPicture(src, galleryPreview, media.Thumbnail)
}

func (a *Desktop) loadPicture(src source, kind, decode media.Kind) *picture {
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
	if a.win == nil || (a.loading >= 4 && kind == media.Thumbnail) || (a.loading >= 3 && kind == galleryPreview) {
		return p
	}
	ctx, cancel := context.WithCancel(a.ctx)
	p.stop = cancel
	a.pictures[k] = p
	a.loading++
	edge := 1920
	if kind == media.Thumbnail {
		edge = 352
	} else if kind == galleryPreview {
		edge = 512
	} else if kind == embeddedPixels {
		edge = 16384
	} else if kind == media.Full {
		edge = 0
	}
	a.work(func() error {
		var result media.Result
		var err error
		if kind == embeddedPixels {
			result, err = media.Load(ctx, src.path, media.Quick, edge, nil)
		} else {
			result, err = a.w.Cache.Load(ctx, src.path, src.rev, decode, edge, nil)
		}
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
			if kind == media.Quick {
				m := result.Metadata
				switch {
				case media.IsRAW(src.path):
					p.status = "预览 " + p.status
				case max(m.Width, m.Height) > max(w, h):
					fw, fh := m.Width, m.Height
					if m.Orientation >= 5 {
						fw, fh = fh, fw
					}
					p.status = fmt.Sprintf("预览 %s   ·   文件 %d × %d", p.status, fw, fh)
				default:
					p.status = "文件 " + p.status
				}
			}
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
		if (a.page != viewer && a.page != studio && p.kind == media.Quick) || p.kind == media.Full || p.kind == embeddedPixels || p.used+80 < a.frame || size > 48<<20 || p.bitmap == nil && p.used+2 < a.frame {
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
	a.followCurrent = !a.only && a.selection.Len() == 1 && a.selection.Has(a.current().ID)
	a.openPair(nil)
}
func (a *Desktop) openPair(pair []source) {
	if a.page != viewer {
		a.previous = a.page
		a.restoreChat = a.chat
		a.closeChat()
	}
	a.page = viewer
	a.detail = detailPoint{}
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
	if len(a.pair) == 0 && a.current().ID == 0 {
		return
	}
	a.full = !a.full
	a.detail = detailPoint{}
	a.x, a.y = 0, 0
}

// The explicitly developed version remains available separately from a RAW
// file's camera preview, including after a restart.
func (a *Desktop) baseline() {
	p := a.current()
	if p.ID == 0 || !media.IsRAW(p.Path) {
		return
	}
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
	a.askFor("查看原片细节", "在本机显影并保存「"+p.Name+"」的基准版。不会发送给模型。", func() {
		a.propose(jobs.Base, "本地基准", a.w.Refs([]cat.Photo{p}), 0)
	})
}

func (a *Desktop) toggleSelection() {
	p := a.current()
	if p.ID == 0 {
		return
	}
	a.toggleFrame(a.pos)
	if a.autoNext && !a.only {
		a.turn(1)
	}
}

func (a *Desktop) viewPhoto(c *u.Context) {
	if !a.typing && a.confirm == "" && !a.helpOpen {
		if len(a.pair) == 0 {
			a.cullKeys(c)
			if c.Shortcut(0, u.KeySpace) && !c.ShortcutRepeated() {
				a.toggleSelection()
			}
			if c.Shortcut(0, u.KeyI) {
				a.toggleCamera()
			}
			if c.Shortcut(0, u.KeyE) && !c.ShortcutRepeated() {
				a.toggleViewerEdit()
			}
		}
		if c.Shortcut(0, u.KeyLeft) {
			a.turn(-1)
		}
		if c.Shortcut(0, u.KeyRight) {
			a.turn(1)
		}
		if c.Shortcut(0, u.KeyF) && !c.ShortcutRepeated() {
			a.immersive = !a.immersive
		}
		if c.Shortcut(0, u.KeyZ) && !c.ShortcutRepeated() {
			a.toggleFull()
		}
		if c.Shortcut(0, u.KeyC) && len(a.pair) == 2 {
			a.compare = !a.compare
		}
	}
	if !a.immersive {
		a.viewerBar(c)
		if a.page != viewer {
			return
		}
	}
	pair := a.pair
	if len(pair) == 0 {
		if p := a.current(); p.ID != 0 {
			pair = []source{original(p)}
		}
	} else if !a.compare {
		pair = pair[:1]
	}
	u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Gap(2).Background(line).Children(func() {
		for _, src := range pair {
			u.Column(c.Key(src.path)).Grow(1).Width(0).MinWidth(0).Background(canvas).Children(func() {
				p := a.screenPicture(src, a.full)
				if !a.full && len(a.pair) == 0 && p.bitmap != nil {
					for _, n := range []int{a.pos + 1, a.pos - 1} {
						if n >= 0 && n < len(a.photos) && a.photos[n].Available {
							a.load(original(a.photos[n]), media.Quick)
						}
					}
				}
				box := u.Box(c).Grow(1).MinHeight(0).Clip()
				r := box.Bounds()
				if a.full {
					a.centerDetail(src, p, r, &a.x, &a.y)
				}
				a.paintPhoto(c, box, src, p, a.full, &a.x, &a.y)
				if dx, dy, ok := box.Dragged(); ok && a.full {
					a.pan(r, p, dx, dy, &a.x, &a.y)
				}
				zoomPointer(box, a.full)
				if box.DoubleClicked() {
					a.toggleFull()
					if a.full {
						a.detail = detailAt(box, src, p)
					}
				}
				if !a.immersive {
					row(c).Padding(6, 18).Background(bg).Children(func() {
						label(c, src.name).SingleLine().MinWidth(0).Tooltip(src.name)
						spacer(c)
						label(c, p.status).SingleLine().MinWidth(0).Tooltip(p.status)
					})
				}
			})
		}
		if a.viewerEdit && len(a.pair) == 0 && !a.immersive && !a.chat {
			a.creativePanel(c)
		}
		if a.showCamera && len(a.pair) == 0 && a.current().ID != 0 && !a.immersive && !a.chat {
			u.Scroll(c).Width(260).Padding(18).Gap(14).Background(panel).Children(func() {
				row(c).Children(func() {
					title(c, "摄影信息").FontSize(16)
					spacer(c)
					if symbol(c, iconClose, "关闭摄影信息", false).Clicked() {
						a.showCamera = false
					}
				})
				p := a.current()
				u.Text(c, p.Name).SingleLine()
				label(c, fmt.Sprintf("%s   ·   %d × %d", p.Format, p.Width, p.Height))
				if p.Camera != "" {
					u.Text(c, p.Camera)
				}
				if !p.TakenAt.IsZero() {
					label(c, p.TakenAt.Local().Format("2006-01-02  15:04:05"))
				}
				rule(c)
				a.cameraInfo(c, p)
				if media.IsRAW(p.Path) && u.Button(c, "查看显影基准").Clicked() {
					a.baseline()
				}
			})
		}
	})
	if a.immersive {
		return
	}
	if len(a.pair) == 0 {
		a.cullBar(c)
	} else {
		row(c).Height(44).PaddingX(18).Background(panel).Children(func() {
			if len(a.pair) == 2 {
				label(c, "← → 切换顺序     C 切换对比")
			}
			spacer(c)
			label(c, "双击缩放     Esc 返回   ·   显示器 ICC 未校准")
		})
	}
}

func (a *Desktop) toggleCamera() {
	a.showCamera = !a.showCamera || a.chat
	a.viewerEdit = false
	a.immersive = false
	a.closeChat()
}
func (a *Desktop) toggleViewerEdit() {
	a.viewerEdit = !a.viewerEdit
	a.showCamera = false
	a.immersive = false
	a.closeChat()
}

func (a *Desktop) viewerBar(c *u.Context) {
	row(c).Height(56).PaddingX(16).Gap(6).Background(panel).Children(func() {
		if tool(c, iconBack, "返回", false).Tooltip("返回   Esc").Clicked() {
			a.nav(a.previous)
			return
		}
		divider(c)
		if len(a.pair) == 0 {
			if symbol(c, iconLeft, "上一张", false).Disabled(a.pos+a.query.Offset <= 0).Clicked() {
				a.turn(-1)
			}
			label(c, fmt.Sprintf("%d / %d", a.query.Offset+a.pos+1, a.matched)).SingleLine()
			if symbol(c, iconRight, "下一张", false).Disabled(a.pos+a.query.Offset+1 >= a.matched).Clicked() {
				a.turn(1)
			}
			if !a.chat && media.IsRAW(a.current().Path) && quiet(c, "显影基准", false).Tooltip("在本机显影，查看 RAW 细节").Clicked() {
				a.baseline()
			}
		} else if len(a.pair) == 2 {
			if tool(c, iconCompare, "同步对比  C", a.compare).Clicked() {
				a.compare = !a.compare
			}
			if quiet(c, "切换顺序", false).Clicked() {
				a.turn(1)
			}
		}
		spacer(c)
		if quiet(c, "适应窗口", !a.full).Clicked() {
			a.full = false
			a.x, a.y = 0, 0
		}
		if tool(c, iconZoom, "100%  Z", a.full).Clicked() {
			a.toggleFull()
		}
		divider(c)
		if len(a.pair) == 0 && symbol(c, iconInfo, "摄影信息", a.showCamera && !a.chat).Tooltip("摄影信息   I").Clicked() {
			a.toggleCamera()
		}
		if symbol(c, iconFocus, "沉浸", false).Tooltip("沉浸查看   F").Clicked() {
			a.immersive = true
		}
		a.chatButton(c)
		if len(a.pair) == 0 && !a.chat && tool(c, iconStudio, "修图", a.viewerEdit).Tooltip("只修当前照片   E").Clicked() {
			a.toggleViewerEdit()
		}
	})
}

// Commit each decision before moving to the next frame, preserving undo order.
func (a *Desktop) markFrame(flag string, stars int) {
	p := a.current()
	if p.ID == 0 || a.queryPending {
		return
	}
	if flag != "" && a.rosterID != 0 {
		if a.choices(a.rosterID).Picks[p.ID] == flag {
			flag = "恢复推荐"
		}
		if a.decide(a.rosterID, p.ID, flag, "") {
			a.undoRoster = true
			if a.page == viewer && a.autoNext && !a.queryPending {
				a.turn(1)
			}
		}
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
	a.lastMark = p.ID
	a.undoRoster = false
	q := a.query
	if !a.only && (q.Flag != "" && p.Flag != q.Flag || p.Stars < q.MinStars) {
		a.selection.Remove(p.ID)
		a.followCurrent = false
		a.queryPending = true
		a.reload()
	} else if a.page == viewer && a.autoNext {
		a.turn(1)
	}
}
func (a *Desktop) undoFrame() {
	if a.undoRoster && a.rosterID != 0 {
		history := a.choices(a.rosterID).History
		if len(history) > 0 && a.decide(a.rosterID, history[len(history)-1].Photo, "撤销选片", "") {
			a.undoRoster = len(history) > 1
		}
		return
	}
	if err := a.w.Library.Undo(a.ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.flash("没有可撤销的整理操作")
		} else {
			a.notice = err.Error()
		}
		return
	}
	if a.page == viewer && a.autoNext && a.lastMark != 0 {
		for k, p := range a.photos {
			if p.ID == a.lastMark {
				a.pos = k
				a.full, a.x, a.y = false, 0, 0
				break
			}
		}
	}
	if a.lastMark == 0 {
		a.groupsLoaded = false
	}
	a.lastMark = 0
	a.reload()
	a.flash("已撤销上次整理")
}
func (a *Desktop) cullKeys(c *u.Context) {
	if c.Shortcut(u.Ctrl, u.KeyZ) && !c.ShortcutRepeated() {
		a.undoFrame()
		return
	}
	for k, key := range []u.Key{u.Key0, u.Key1, u.Key2, u.Key3, u.Key4, u.Key5} {
		if c.Shortcut(0, key) && !c.ShortcutRepeated() {
			a.markFrame("", k)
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
	if r, ok := a.rosterRefs[p.ID]; ok {
		p.Flag = r.Pick
	}
	row(c).PaddingX(16).Height(52).Background(panel).Gap(3).Children(func() {
		if tool(c, iconFlag, "必选  P", p.Flag == "必选").Clicked() {
			a.markFrame("必选", 0)
		}
		if tool(c, iconClose, "排除  X", p.Flag == "排除").Clicked() {
			a.markFrame("排除", 0)
		}
		divider(c)
		starButtons(c, p.Stars, func(n int) { a.markFrame("", n) })
		if symbol(c, iconUndo, "撤销整理", false).Tooltip("撤销整理   Ctrl + Z").Clicked() {
			a.undoFrame()
		}
		spacer(c)
		u.Checkbox(c, &a.autoNext, "自动前进")
		divider(c)
		selected := a.selection.Has(p.ID)
		name := "选中此张"
		if selected {
			name = "已选此张"
		}
		if tool(c, iconPicked, name, selected).Tooltip("切换选择   空格").Disabled(a.queryPending).Clicked() {
			a.toggleSelection()
		}
		label(c, fmt.Sprintf("共选 %d 张", a.selection.Len())).SingleLine()
	})
}
func starButtons(c *u.Context, stars int, set func(int)) {
	for n := 1; n <= 5; n++ {
		icon := iconStar
		if n <= stars {
			icon = iconStarFill
		}
		btn := symbol(c, icon, fmt.Sprintf("%d 星", n), false).Width(27).Tooltip(fmt.Sprintf("%d 星   ·   0 清除评分", n))
		if n <= stars {
			btn.TextColor(accent)
		}
		if btn.Clicked() {
			if n == stars {
				set(0)
			} else {
				set(n)
			}
		}
	}
}
