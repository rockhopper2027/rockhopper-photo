package ui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"autophoto/internal/adapters/media"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
)

func (a *Desktop) studioThumb(c *u.Context, src source, w, h float32) {
	if src.path != "" {
		pic := a.galleryPreview(src)
		if pic.bitmap != nil {
			u.Image(c, pic.bitmap).Size(w, h).Fit(u.Contain)
			return
		}
	}
	u.Box(c).Size(w, h).Background(raised).Radius(4)
}
func (a *Desktop) studioSource(i jobs.Item) source {
	if i.Output.Path != "" {
		if i.AdoptedSHA256 != "" && i.AdoptedSHA256 == i.Output.SHA256 {
			return candidate(i.Output, "已采用版本")
		}
		return candidate(i.Output, "候选版")
	}
	if i.Baseline.Path != "" {
		return candidate(i.Baseline, "本地基准")
	}
	if src, ok := a.taskSources[i.ID]; ok && src.rev == i.Revision {
		return src
	}
	if a.taskSources != nil && a.sourceJob != 0 {
		return source{name: "原片不可用或已更改"}
	}
	return source{name: "正在读取照片…"}
}
func (a *Desktop) focusPhoto(id int64) {
	a.photoID = id
	a.compareVersion = 0
	a.showReview = false
	a.detail = detailPoint{}
	a.large = false
	a.panX, a.panY = 0, 0
}
func (a *Desktop) studioPage(c *u.Context) {
	j := a.job()
	if len(j.Items) == 0 {
		a.emptyWorkspace(c)
		return
	}
	a.taskPhotos(j)
	if a.editJob != j.ID {
		a.editJob = j.ID
		a.wipe, a.split = false, .5
		if j.Style != "" {
			a.style.Style = j.Style
		}
		if j.ReviewMode == jobs.ReviewManual {
			a.review = reviews[1]
		} else if j.ReviewMode == jobs.ReviewAI {
			a.review = reviews[0]
		}
		a.rounds = grantOptions[0]
		a.focusPhoto(a.photoID)
	}
	k := slices.IndexFunc(j.Items, func(i jobs.Item) bool { return i.ID == a.photoID })
	if k < 0 {
		k = 0
		a.focusPhoto(j.Items[0].ID)
	}
	if !a.typing && a.confirm == "" && a.sheet == nil && !a.helpOpen {
		if c.Shortcut(0, u.KeyLeft) && k > 0 {
			k--
			a.focusPhoto(j.Items[k].ID)
		}
		if c.Shortcut(0, u.KeyRight) && k+1 < len(j.Items) {
			k++
			a.focusPhoto(j.Items[k].ID)
		}
		if c.Shortcut(0, u.KeyZ) && !c.ShortcutRepeated() {
			a.zoomStudio(j.Items[k])
		}
		if c.Shortcut(0, u.KeyF) && !c.ShortcutRepeated() {
			a.immersive = !a.immersive
		}
		if c.Shortcut(0, u.KeyC) && !c.ShortcutRepeated() && j.Items[k].Output.Path != "" && j.Items[k].Baseline.Path != "" {
			a.wipe = !a.wipe
		}
		if j.Kind == jobs.Select && j.State == jobs.Done {
			if c.Shortcut(u.Ctrl, u.KeyZ) && !c.ShortcutRepeated() {
				a.quickPick(j, k, "撤销选片")
			}
			if c.Shortcut(0, u.KeyP) && !c.ShortcutRepeated() {
				a.quickPick(j, k, "必选")
			}
			if c.Shortcut(0, u.KeyX) && !c.ShortcutRepeated() {
				a.quickPick(j, k, "排除")
			}
		}
	}
	i := j.Items[k]
	selectionDone := j.Kind == jobs.Select && j.State == jobs.Done
	u.Row(c).Grow(1).MinHeight(0).AlignItems(u.Stretch).Children(func() {
		u.Column(c).Grow(1).MinWidth(0).Clip().Children(func() {
			a.workCanvas(c, j, i, k)
			if !a.immersive && len(j.Items) > 1 {
				a.filmstrip(c, j, k)
			}
		})
		if a.immersive || a.narrow && a.chat {
			return
		}
		u.Scroll(c.Key(j.ID)).Width(310).MinHeight(0).Padding(18).Gap(14).Background(panel).Border(1, line).BorderWidth(0, 0, 0, 1).Children(func() {
			if selectionDone {
				a.pickPanel(c, j, k)
				return
			}
			a.studioActions(c, j, i, k)
		})
	})
}

func (a *Desktop) studioActions(c *u.Context, j jobs.Job, i jobs.Item, k int) {
	row(c).Children(func() {
		title(c, taskTitle(j)).FontSize(17).SingleLine().MinWidth(0)
		spacer(c)
		label(c, j.State).TextColor(accent)
	})
	if j.Reason != "" {
		u.Text(c, j.Reason).TextColor(accent).LineHeight(1.5)
	}
	if j.State == jobs.Running {
		u.Progress(c, -1).Height(3).Label("任务运行中")
		if j.Stage != "" {
			u.Text(c, j.Stage).FontSize(14)
		}
		label(c, "可以返回图库，任务会在后台继续。")
	}
	if j.State == jobs.Consent {
		if j.Preservation != "" {
			label(c, "保留要求 · "+j.Preservation)
		}
	}
	if j.State == jobs.Consent || j.State == jobs.Running || j.State == jobs.Failed || j.State == jobs.Partial || j.State == jobs.Paused || j.State == jobs.Queued || j.Kind == jobs.Select || j.Kind == jobs.Inspect {
		a.jobActions(c, j)
	} else {
		a.authorizationInfo(c, j)
	}
	if j.State == jobs.Trial {
		if remaining := len(j.Items) - j.Trials; remaining > 0 {
			label(c, fmt.Sprintf("采用后，按此风格继续处理余下 %d 张。", remaining))
		}
		if primary(c, iconCheck, adoptionLabel(j)).Clicked() {
			a.run(j, "采用", "", 0)
		}
	}
	if j.State == jobs.Ready || j.State == jobs.Manual {
		if count := publishCount(j); count > 0 {
			name := fmt.Sprintf("导出 %d 张", count)
			if count == len(j.Items) || j.CanPublish(i) {
				if primary(c, iconExport, name).Clicked() {
					a.export(j)
				}
			} else if tool(c, iconExport, name, false).Tooltip("仅导出已复核并采用的版本").Clicked() {
				a.export(j)
			}
		}
	}
	delivered := i.Receipt.Path != "" && i.State == jobs.Delivered
	if delivered {
		u.Column(c).Gap(6).Children(func() {
			row(c).Children(func() {
				u.Icon(c, iconPicked).FontSize(18).TextColor(accent)
				u.Text(c, filepath.Base(i.Receipt.Path)).SingleLine().MinWidth(0).Tooltip(i.Receipt.Path)
			})
			label(c, "成片 "+deliverySize(j, i)+"   ·   JPEG   ·   sRGB").MarginStart(26)
		})
	}
	if delivered || j.Destination != "" {
		row(c).Children(func() {
			if delivered && primary(c, iconPhoto, "查看成片").Grow(1).Clicked() {
				a.openReceipt(i)
			}
			if j.Destination != "" && tool(c, iconFolder, "打开目录", false).Grow(1).Height(36).Background(raised).Tooltip(j.Destination).Clicked() {
				a.work(func() error { return mygo.Shell.OpenPath(j.Destination) })
			}
		})
	}
	if len(a.tray) > 0 && u.Button(c, fmt.Sprintf("汇集交付 · %d", len(a.tray))).Clicked() {
		a.assemble()
	}
	if j.DeliveryOnly {
		label(c, fmt.Sprintf("已汇集 · %s · v%d", i.DeliveryStyle, i.VersionNumber))
		if i.FromVersion != nil && u.Button(c, "打开来源版本").Clicked() {
			a.currentJob = i.FromVersion.JobID
		}
	} else if j.Kind == jobs.Edit {
		a.editPanel(c, j, i, k)
	}
	if i.Reason != "" {
		label(c, i.Reason).LineHeight(1.55)
	}
	if j.Kind != jobs.Edit && j.State != jobs.Consent && j.Prompt != "" {
		label(c, requestTitle(j)).LineHeight(1.5)
	}
}

func (a *Desktop) filmstrip(c *u.Context, j jobs.Job, k int) {
	width, _ := c.Size()
	if !a.narrow || !a.chat {
		width -= 310
	}
	if a.chat {
		width -= 334
	}
	count := max(2, int((width-106)/104))
	start := max(0, min(k-count/2, len(j.Items)-count))
	row(c).Padding(8, 12).Height(100).Gap(6).Background(bg).Children(func() {
		if symbol(c, iconLeft, "上一张", false).Disabled(k == 0).Clicked() {
			a.focusPhoto(j.Items[k-1].ID)
		}
		spacer(c)
		for n := start; n < min(start+count, len(j.Items)); n++ {
			i := j.Items[n]
			state := i.State
			if i.Rank != "" {
				state = pickLabel(a.choices(j.ID), i)
			}
			box := u.ButtonBase(c.Key(i.ID)).Column().Size(98, 82).Clip().AlignItems(u.Center).Padding(4).Gap(3).Radius(6).Label(fmt.Sprintf("第 %d 张 · %s", n+1, state))
			if n == k {
				box.Border(1, accent).Background(tint)
			} else if box.Hovered() {
				box.Background(raised)
			}
			box.Children(func() {
				a.studioThumb(c, a.studioSource(i), 84, 52)
				caption := label(c, fmt.Sprintf("%02d   %s", n+1, state)).SingleLine()
				if n == k || state == "必选" {
					caption.TextColor(accent)
				}
			})
			if box.Clicked() {
				a.focusPhoto(i.ID)
			}
		}
		spacer(c)
		if symbol(c, iconRight, "下一张", false).Disabled(k == len(j.Items)-1).Clicked() {
			a.focusPhoto(j.Items[k+1].ID)
		}
	})
}

func (a *Desktop) zoomStudio(i jobs.Item) {
	src := a.studioSource(i)
	if src.path == "" || src.offline {
		return
	}
	a.large = !a.large
	a.detail = detailPoint{}
	a.panX, a.panY = 0, 0
}

func (a *Desktop) workCanvas(c *u.Context, j jobs.Job, i jobs.Item, k int) {
	right := a.studioSource(i)
	left := candidate(i.Baseline, "本地基准")
	if a.compareVersion != 0 {
		for _, j := range a.jobs {
			if j.ID != a.compareVersion {
				continue
			}
			for _, other := range j.Items {
				if other.ID == i.ID && other.Revision == i.Revision && other.Output.Path != "" {
					left = candidate(other.Output, fmt.Sprintf("版本 %d", other.VersionNumber))
				}
			}
		}
	}
	pair := i.Output.Path != "" && left.path != ""
	hold := pair && !c.FocusTakesText() && a.confirm == "" && c.KeyDown(u.KeyB)
	if !a.immersive {
		row(c).Height(54).PaddingX(16).Gap(5).Children(func() {
			if pair {
				hold = quiet(c, "按住 B 看"+left.name, false).Pressed() || hold
				if quiet(c, "分割对比", a.wipe).Tooltip("开启或关闭分割对比   C").Clicked() {
					a.wipe = !a.wipe
				}
				if quiet(c, "打开对比", false).Clicked() {
					if a.compareVersion == 0 {
						left.crop = i.Plan.Crop
					}
					a.openPair([]source{left, right})
					a.viewRefs = []domain.Ref{i.Ref}
				}
			} else {
				name := fmt.Sprintf("照片 %d", i.ID)
				if src := a.taskSources[i.ID]; src.path != "" {
					name = filepath.Base(src.path)
				}
				u.Text(c, name).Bold().SingleLine().MinWidth(0).Tooltip(name)
			}
			label(c, fmt.Sprintf("%d / %d", k+1, len(j.Items))).MarginStart(6).SingleLine()
			spacer(c)
			zoom := "100%  Z"
			if a.large {
				zoom = "适应窗口  Z"
			}
			if tool(c, iconZoom, zoom, a.large).Disabled(right.path == "" || right.offline).Clicked() {
				a.zoomStudio(i)
			}
			if symbol(c, iconFocus, "沉浸", false).Tooltip("沉浸查看   F").Clicked() {
				a.immersive = true
			}
		})
	}
	visible := right
	if hold {
		visible = left
	}
	pic := a.screenPicture(visible, a.large)
	box := u.Box(c).Grow(1).MinHeight(0).Clip().Background(canvas)
	r := box.Bounds()
	if a.large {
		a.centerDetail(visible, pic, r, &a.panX, &a.panY)
	}
	a.paintPhoto(c, box, visible, pic, a.large, &a.panX, &a.panY)
	if pair && !hold && a.wipe {
		before := a.screenPicture(left, a.large)
		scale := float32(0)
		if a.large {
			scale = 1 / a.screenScale()
		}
		box.Children(func() {
			bar := u.Box(c).Absolute().Top(0).LeftPercent(100 * a.split).MarginStart(-12).Width(24).HeightPercent(100).Cursor(u.CursorResizeE)
			if dx, _, ok := bar.Dragged(); ok && r.W > 0 {
				a.split = max(.025, min(.975, a.split+dx/r.W))
			}
		})
		split := a.split
		box.DrawOver(func(p *u.Painter, r u.Rect) {
			clip := r
			clip.W = split * r.W
			p.Clip(clip, 0, func() {
				p.Fill(clip, canvas, 0)
				if before.bitmap != nil {
					drawPhoto(p, r, left, before, scale, a.panX, a.panY)
				} else {
					p.Text(r.X+15, r.Y+15, before.status, 12, muted)
				}
			})
			at, mid := r.X+clip.W, r.Y+r.H/2
			p.Fill(u.Rect{X: at - 1, Y: r.Y, W: 2, H: r.H}, accent, 0)
			p.Fill(u.Rect{X: at - 10, Y: mid - 16, W: 20, H: 32}, accent, 10)
			p.Icon(iconCompare, u.Rect{X: at - 7, Y: mid - 7, W: 14, H: 14}, bg)
		})
	} else if pair && !a.large && pic.bitmap != nil {
		if hold {
			a.screenPicture(right, false)
		} else {
			a.screenPicture(left, false)
		}
	} else if !pair && !a.large && pic.bitmap != nil && len(j.Items) > 1 {
		for _, n := range []int{k + 1, k - 1} {
			if n >= 0 && n < len(j.Items) {
				a.screenPicture(a.studioSource(j.Items[n]), false)
			}
		}
	}
	if dx, dy, ok := box.Dragged(); ok && a.large {
		a.pan(r, pic, dx, dy, &a.panX, &a.panY)
	}
	zoomPointer(box, a.large)
	if box.DoubleClicked() {
		a.zoomStudio(i)
		if a.large {
			a.detail = detailAt(box, visible, pic)
		}
	}
	if !a.immersive {
		row(c).Padding(6, 16).Children(func() {
			name := visible.name
			if src := a.taskSources[i.ID]; src.path != "" && visible.path == src.path {
				name = "JPEG 原图"
				if media.IsRAW(src.path) {
					name = "相机内嵌预览"
				}
			}
			if pair && a.wipe && !hold {
				name = "左 · " + left.name + "     右 · " + right.name
			}
			if src := a.taskSources[i.ID]; pair && src.path != "" {
				name = filepath.Base(src.path) + "    ·    " + name
			}
			label(c, name).SingleLine().MinWidth(0).Tooltip(name)
			spacer(c)
			label(c, pic.status).SingleLine().MinWidth(0).Tooltip(pic.status)
		})
	}
}

func (a *Desktop) editPanel(c *u.Context, j jobs.Job, i jobs.Item, k int) {
	if j.Preservation != "" && j.State != jobs.Consent {
		label(c, "保留要求 · "+j.Preservation).LineHeight(1.55).TextColor(accent)
	}
	if j.ReviewMode != "" && j.Delivery.MaxEdge > 0 && i.State != jobs.Delivered {
		label(c, deliveryFormat(j))
	}
	if i.Protect || i.BaselineReused {
		row(c).Children(func() {
			if i.Protect {
				label(c, "已锁定画幅").TextColor(accent)
			}
			if i.BaselineReused {
				label(c, "复用已校验基准")
			}
		})
	}
	if j.State == jobs.Running {
		return
	}
	// Older single-photo trials could include a prompt to compare with themselves.
	_, grouped := j.GroupReference(i.ID)
	if i.Plan.Intent != "" || i.Review != "" || grouped && i.Consistency != "" {
		expanded := i.State == jobs.Manual || j.State == jobs.Trial
		if !expanded {
			icon := iconRight
			if a.showReview {
				icon = iconDown
			}
			if tool(c, icon, "调整与复审记录", a.showReview).Justify(u.Start).Clicked() {
				a.showReview = !a.showReview
			}
		}
		if expanded || a.showReview {
			u.Column(c).Gap(7).Children(func() {
				if i.Plan.Intent != "" {
					label(c, "调整说明")
					u.Text(c, i.Plan.Intent).LineHeight(1.55).FontSize(13)
				}
				if i.Review != "" {
					label(c, "复审意见")
					u.Text(c, i.Review).FontSize(13).LineHeight(1.55)
				}
				if grouped && i.Consistency != "" {
					label(c, "组照 · "+i.Consistency).LineHeight(1.55)
				}
			})
		}
	}
	if j.State == jobs.Consent && k > 0 {
		if u.Button(c, "改用此张试色").Clicked() {
			refs := j.Refs()
			refs[0], refs[k] = refs[k], refs[0]
			o := a.editOptions(j.ID, j.Trials, "")
			o.Representative = j.Representative
			a.startProposal(jobs.Edit, j.Prompt, refs, o)
		}
	}
	if i.Output.Path != "" {
		if i.State == jobs.Manual || i.State == jobs.Trial && (j.ReviewMode == jobs.ReviewManual || j.Preservation != "") && i.ConfirmedSHA256 != i.Output.SHA256 {
			var check u.Element
			if i.State == jobs.Trial {
				check = tool(c, iconCheck, "我已检查此张", false).Background(raised)
			} else {
				check = primary(c, iconCheck, "我已检查此张")
			}
			if check.Clicked() {
				a.askFor("确认复核通过", "请核对此版本的色彩、构图和保留细节。"+j.Preservation, func() { a.run(j, "接受复核", "", k) })
			}
		}
		if i.State == jobs.Reviewed && j.ReviewMode != "" && i.Output.SHA256 != i.AdoptedSHA256 {
			if primary(c, iconCheck, "采用此张").Clicked() {
				a.run(j, "采用版本", "", k)
			}
		}
		if (j.CanPublish(i) || i.State == jobs.Delivered) && i.AdoptedSHA256 != "" {
			row(c).Gap(6).Wrap().Children(func() {
				if tool(c, iconLayers, "应用到组照", false).Tooltip("到照片库选择其他照片，沿用本版风格").Clicked() {
					a.applyReference(j, i)
				}
				a.trayButton(c, j, i)
			})
			if len(j.Items) > 1 && u.Button(c, "整组已采用版本加入清单").Clicked() {
				for _, other := range j.Items {
					if (j.CanPublish(other) || other.State == jobs.Delivered) && other.AdoptedSHA256 != "" && !slices.ContainsFunc(a.tray, func(v jobs.VersionRef) bool { return v.PhotoID == other.ID }) {
						a.tray = append(a.tray, versionRef(j, other))
					}
				}
				a.flash(fmt.Sprintf("清单共 %d 张，已有版本保持不变", len(a.tray)))
			}
		}
		rule(c)
		row(c).Children(func() {
			u.Text(c, "修订").Bold()
			spacer(c)
			if tool(c, iconStudio, "修订设置", a.tuneRevision).Clicked() {
				a.tuneRevision = !a.tuneRevision
			}
		})
		u.TextInput(c.Key("revision"), &a.revisionText).Label("修订要求").Height(38).Placeholder("例如，天空再冷一点")
		if a.tuneRevision {
			row(c).Gap(6).Children(func() {
				u.Select(c, &a.style.Style, app.Styles).Label("风格").MinWidth(0).Grow(1)
				u.Select(c, &a.style.Strength, app.Strengths).Label("强度").MinWidth(0).Grow(1)
			})
			row(c).Gap(6).Children(func() {
				u.Select(c, &a.review, reviews).Label("复审方式").MinWidth(0).Grow(1)
				u.Select(c, &a.style.Delivery, app.DeliveryPresets).Label("交付尺寸").MinWidth(0).Grow(1)
			})
			u.Select(c, &a.trialCount, trialOptions).Label("试色数量")
		}
		row(c).Wrap().Children(func() {
			off := a.submitting || strings.TrimSpace(a.revisionText) == ""
			if u.Button(c, "只修订此张").Disabled(off).Clicked() {
				a.revise(j, i, false)
			}
			if len(j.Items) > 1 && u.Button(c, "修订整组").Disabled(off).Clicked() {
				a.revise(j, i, true)
			}
			if a.style.Learn && quiet(c, "不喜欢此风格", false).Clicked() {
				a.feedback(j, i, false)
			}
		})
		if len(i.Previous) > 0 && u.Button(c, "比较自动修订").Clicked() {
			a.openPair([]source{candidate(i.Previous[0], "上次候选"), candidate(i.Output, "自动修订")})
			a.viewRefs = []domain.Ref{i.Ref}
		}
	}
	if len(a.jobs) == 1 {
		return
	}
	showVersions := false
	for _, v := range a.jobs {
		if v.Kind != jobs.Edit || v.DeliveryOnly {
			continue
		}
		for _, item := range v.Items {
			if item.ID != i.ID || item.Revision != i.Revision {
				continue
			}
			if !showVersions {
				rule(c)
				u.Text(c, "此图版本").Bold()
				showVersions = true
			}
			number := item.VersionNumber
			if number == 0 {
				number = a.version(v)
			}
			name := fmt.Sprintf("v%d  %s · %s", number, v.Style, item.State)
			row(c.Key(v.ID)).Children(func() {
				if quiet(c, name, v.ID == j.ID).Grow(1).MinWidth(0).Clicked() {
					a.currentJob = v.ID
					if v.Style != "" {
						a.style.Style = v.Style
					}
				}
				if item.Output.Path != "" && v.ID != j.ID && i.Output.Path != "" {
					if quiet(c, "比较", a.compareVersion == v.ID).Clicked() {
						if a.compareVersion == v.ID {
							a.compareVersion = 0
						} else {
							a.compareVersion = v.ID
							a.wipe = true
						}
					}
				}
			})
		}
	}
}
func publishCount(j jobs.Job) int {
	n := 0
	for _, i := range j.Items {
		if j.CanPublish(i) {
			n++
		}
	}
	return n
}
func (a *Desktop) trayButton(c *u.Context, j jobs.Job, i jobs.Item) {
	ref := versionRef(j, i)
	k := slices.IndexFunc(a.tray, func(v jobs.VersionRef) bool { return v.PhotoID == i.ID })
	name := "加入交付清单"
	if k >= 0 {
		if a.tray[k] == ref {
			name = "移出交付清单"
		} else {
			name = "替换清单中的旧版"
		}
	}
	if quiet(c, name, k >= 0).Clicked() {
		switch {
		case k < 0:
			a.tray = append(a.tray, ref)
		case a.tray[k] == ref:
			a.tray = slices.Delete(a.tray, k, k+1)
		default:
			a.tray[k] = ref
		}
	}
}
func (a *Desktop) assemble() {
	refs := slices.Clone(a.tray)
	preset := a.delivery()
	a.ask(fmt.Sprintf("将清单中 %d 张已采用照片汇集为「%s」交付批次，待核对后再导出。", len(refs), a.style.Delivery), func() {
		a.work(func() error {
			j, err := a.w.Jobs.Assemble(a.ctx, refs, preset)
			if err == nil {
				a.post(func() { a.currentJob = j.ID; a.tray = nil; a.nav(studio) })
			}
			return err
		})
	})
}

func (a *Desktop) quickPick(j jobs.Job, k int, action string) {
	photo := j.Items[k].ID
	if (action == "必选" || action == "排除") && a.choices(j.ID).Picks[photo] == action {
		action = "恢复推荐"
	}
	if action == "撤销选片" {
		history := a.choices(j.ID).History
		if len(history) > 0 {
			photo = history[len(history)-1].Photo
		}
	}
	if !a.decide(j.ID, photo, action, "") {
		return
	}
	if action == "撤销选片" {
		a.focusPhoto(photo)
	} else if a.autoNext && k+1 < len(j.Items) {
		a.focusPhoto(j.Items[k+1].ID)
	}
}
