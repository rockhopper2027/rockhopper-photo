package ui

import (
	"fmt"
	"path/filepath"
	"slices"

	"autophoto/internal/adapters/media"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
)

func (a *Desktop) studioThumb(c *u.Context, src source, w, h float32) {
	if src.path != "" {
		pic := a.load(src, media.Thumbnail)
		if pic.bitmap != nil {
			u.Image(c, pic.bitmap).Size(w, h).Fit(u.Contain)
			return
		}
	}
	u.Box(c).Size(w, h).Background(raised).Radius(4)
}
func (a *Desktop) studioSource(i jobs.Item) source {
	if i.Output.Path != "" {
		return candidate(i.Output, "候选版")
	}
	if i.Baseline.Path != "" {
		return candidate(i.Baseline, "本地基准")
	}
	if src, ok := a.taskSources[i.ID]; ok && src.rev == i.Revision {
		return src
	}
	return source{name: "等待预览"}
}
func (a *Desktop) focusPhoto(id int64) {
	a.photoID = id
	a.compareVersion = 0
	a.large = false
	a.panX, a.panY = 0, 0
}
func (a *Desktop) studioPage(c *u.Context) {
	j := a.job()
	if len(j.Items) == 0 {
		u.Column(c).Grow(1).Center().Gap(15).Children(func() {
			title(c, "从一张照片开始")
			label(c, "在照片库选择作品，点「选片」或「修图」开始。")
			if u.PrimaryButton(c, "前往照片库").Clicked() {
				a.nav(gallery)
			}
		})
		return
	}
	a.taskPhotos(j)
	if a.editJob != j.ID {
		a.editJob = j.ID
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
	if !a.typing && a.confirm == "" {
		if c.Shortcut(0, u.KeyLeft) && k > 0 {
			k--
			a.focusPhoto(j.Items[k].ID)
		}
		if c.Shortcut(0, u.KeyRight) && k+1 < len(j.Items) {
			k++
			a.focusPhoto(j.Items[k].ID)
		}
		if c.Shortcut(0, u.KeyZ) {
			a.large = !a.large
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
	row(c).Padding(8, 16).Background(panel).Children(func() {
		name := fmt.Sprintf("照片 %d", i.ID)
		if src := a.taskSources[i.ID]; src.path != "" {
			name = filepath.Base(src.path)
		}
		u.Text(c, short(name, 24)).Bold().SingleLine().MinWidth(0)
		label(c, fmt.Sprintf("%d / %d   ·   %s", k+1, len(j.Items), j.State)).TextColor(accent)
		spacer(c)
		if j.State == jobs.Trial {
			if u.PrimaryButton(c, "采用此版并复审").Clicked() {
				a.run(j, "采用", "", 0)
			}
		}
		if !j.DeliveryOnly && (j.CanPublish(i) || i.State == jobs.Delivered) && i.Output.Path != "" && i.AdoptedSHA256 == i.Output.SHA256 {
			if u.Button(c, "应用到组照").Clicked() {
				a.applyReference(j, i)
			}
		}
		if j.State == jobs.Ready || j.State == jobs.Manual {
			if count := publishCount(j); count > 0 && u.PrimaryButton(c, fmt.Sprintf("导出 %d 张", count)).Clicked() {
				a.export(j)
			}
		}
		if len(a.tray) > 0 && u.Button(c, fmt.Sprintf("汇集交付 · %d", len(a.tray))).Clicked() {
			a.assemble()
		}
	})
	u.Row(c).Grow(1).MinHeight(0).AlignItems(u.Stretch).Children(func() {
		u.Column(c).Grow(1).MinWidth(0).Clip().Children(func() {
			a.workCanvas(c, i)
			a.filmstrip(c, j, k)
		})
		u.Scroll(c.Key(j.ID)).Width(310).MinHeight(0).Padding(14).Gap(10).Background(panel).Children(func() {
			if j.Reason != "" {
				u.Text(c, j.Reason).TextColor(accent)
			}
			if j.Stage != "" {
				label(c, j.Stage)
			}
			if j.State == jobs.Consent {
				u.Text(c, j.Prompt).FontSize(13)
				if j.Preservation != "" {
					label(c, "保留要求 · "+j.Preservation)
				}
			}
			if j.State == jobs.Consent || j.State == jobs.Running || j.State == jobs.Failed || j.State == jobs.Partial || j.State == jobs.Paused || j.State == jobs.Queued || j.Kind == jobs.Select || j.Kind == jobs.Inspect {
				a.jobActions(c, j)
			} else {
				a.authorizationInfo(c, j)
			}
			if j.DeliveryOnly {
				label(c, fmt.Sprintf("已汇集 · %s · v%d", i.DeliveryStyle, i.VersionNumber))
				if i.FromVersion != nil && u.Button(c, "打开来源版本").Clicked() {
					a.currentJob = i.FromVersion.JobID
				}
			} else if j.Kind == jobs.Edit {
				a.editPanel(c, j, i, k)
			}
			if j.Kind == jobs.Select && j.State == jobs.Done {
				a.pickPanel(c, j, k)
			}
			if i.Reason != "" {
				label(c, i.Reason)
			}
			if i.Receipt.Path != "" {
				label(c, i.Receipt.Path)
			}
			if j.Destination != "" && u.Button(c, "打开交付目录").Clicked() {
				a.work(func() error { return mygo.Shell.OpenPath(j.Destination) })
			}
			if j.State != jobs.Consent {
				label(c, j.Prompt)
			}
			if quiet(c, "前往任务中心", false).Clicked() {
				a.nav(tasks)
			}
		})
	})
}

func (a *Desktop) filmstrip(c *u.Context, j jobs.Job, k int) {
	row(c).Padding(8, 10).Gap(6).Height(102).Background(panel).Children(func() {
		if u.Button(c, "‹").Disabled(k == 0).Clicked() {
			a.focusPhoto(j.Items[k-1].ID)
		}
		start := max(0, min(k-2, len(j.Items)-5))
		for n := start; n < min(start+5, len(j.Items)); n++ {
			i := j.Items[n]
			box := u.Column(c.Key(i.ID)).Grow(1).Width(0).MinWidth(0).Clip().AlignItems(u.Center).Padding(4).Gap(4).Radius(6).Focusable()
			if n == k {
				box.Background(tint).Border(1, accent)
			} else if box.Hovered() {
				box.Background(raised)
			}
			box.Children(func() {
				a.studioThumb(c, a.studioSource(i), 76, 50)
				state := i.State
				if i.Rank != "" {
					state = i.Rank
					if r := a.choices(j.ID).Ref(i); r.Pick != "" {
						state = r.Pick
					}
				}
				label(c, fmt.Sprintf("%02d  %s", n+1, state)).SingleLine()
			})
			if box.Clicked() {
				a.focusPhoto(i.ID)
			}
		}
		if u.Button(c, "›").Disabled(k == len(j.Items)-1).Clicked() {
			a.focusPhoto(j.Items[k+1].ID)
		}
	})
}

func (a *Desktop) workCanvas(c *u.Context, i jobs.Item) {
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
	hold := false
	row(c).Height(42).PaddingX(10).Children(func() {
		if pair {
			hold = quiet(c, "按住 B 看"+left.name, false).Pressed() || !a.typing && c.KeyDown(u.KeyB)
			if quiet(c, "分割对比", a.wipe).Clicked() {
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
			label(c, right.name).SingleLine().Grow(1).MinWidth(0)
		}
		spacer(c)
		if quiet(c, "100%  Z", a.large).Disabled(i.Baseline.Path == "").Clicked() {
			a.large = !a.large
			a.panX, a.panY = 0, 0
		}
	})
	box := u.Box(c).Grow(1).MinHeight(0).Clip().Background(u.Hex("#0d0e0f"))
	r := box.Bounds()
	large := a.large && i.Baseline.Path != ""
	paint := func(src source) {
		if src.path == "" {
			u.Column(c).Fill().Center().Children(func() { label(c, "正在读取照片…") })
			return
		}
		kind := media.Quick
		if large {
			kind = media.Full
		}
		pic := a.load(src, kind)
		if pic.bitmap == nil {
			u.Column(c).Fill().Center().Children(func() { label(c, pic.status) })
			return
		}
		w, h := float32(pic.width), float32(pic.height)
		scale := min(r.W/w, r.H/h)
		var x, y float32
		if large {
			scale = 1
			if a.win != nil {
				scale = 1 / float32(max(1, mygo.Screen.DisplayMatching(a.win.Bounds()).ScaleFactor))
			}
			x, y = a.panX, a.panY
		}
		w *= scale
		h *= scale
		u.Image(c, pic.bitmap).Absolute().Left((r.W-w)/2+x).Top((r.H-h)/2+y).Size(w, h).Fit(u.FillBox)
	}
	box.Children(func() {
		if r.W <= 0 || r.H <= 0 {
			c.Invalidate()
			return
		}
		if hold {
			paint(left)
			return
		}
		paint(right)
		if pair && a.wipe {
			at := a.split * r.W
			u.Box(c).Absolute().Top(0).Left(0).Size(at, r.H).Clip().Background(bg).Children(func() { paint(left) })
			bar := u.Box(c).Absolute().Top(0).Left(at-10).Size(20, r.H)
			bar.Children(func() { u.Box(c).Absolute().Left(9).Top(0).Size(2, r.H).Background(accent) })
			if dx, _, ok := bar.Dragged(); ok {
				a.split = max(.02, min(.98, a.split+dx/r.W))
			}
		}
	})
	if dx, dy, ok := box.Dragged(); ok && large && !(pair && a.wipe) {
		a.panX += dx
		a.panY += dy
	}
	if box.DoubleClicked() && i.Baseline.Path != "" {
		a.large = !a.large
	}
}

func (a *Desktop) pickPanel(c *u.Context, j jobs.Job, k int) {
	i := j.Items[k]
	r := a.choices(j.ID).Ref(i)
	u.Text(c, fmt.Sprintf("场景 %d · %s · %s", i.Scene, i.Group, i.Rank)).Bold()
	row(c).Wrap().Children(func() {
		for _, action := range []string{"必选", "排除", "替换本组首选", "恢复推荐"} {
			if quiet(c, action, r.Pick == action).Clicked() {
				a.quickPick(j, k, action)
			}
		}
		u.Checkbox(c, &a.autoNext, "自动前进")
		if u.Button(c, "撤销选片").Clicked() {
			a.quickPick(j, k, "撤销选片")
		}
		protect := "保护画幅"
		if r.Protect {
			protect = "解除保护"
		}
		if u.Button(c, protect).Disabled(i.Protect).Clicked() {
			a.decide(j.ID, i.ID, protect, "")
		}
	})
	for n, other := range j.Items {
		if n == k || j.GroupKey(n) != j.GroupKey(k) {
			continue
		}
		if u.Button(c.Key(n), fmt.Sprintf("对比第 %d 张 · %s", n+1, other.Rank)).Clicked() {
			a.openPair([]source{a.studioSource(i), a.studioSource(other)})
			a.viewRefs = []domain.Ref{i.Ref, other.Ref}
		}
	}
}

func (a *Desktop) editPanel(c *u.Context, j jobs.Job, i jobs.Item, k int) {
	if i.Protect {
		label(c, "已锁定画幅").TextColor(accent)
	}
	if j.Preservation != "" && j.State != jobs.Consent {
		label(c, "保留要求 · "+j.Preservation)
	}
	if j.ReviewMode != "" && j.Delivery.MaxEdge > 0 {
		label(c, fmt.Sprintf("交付预设 · 长边 ≤ %d px · JPEG %d", j.Delivery.MaxEdge, j.Delivery.JPEGQuality))
	}
	if i.BaselineReused {
		label(c, "复用已校验基准")
	}
	if i.Plan.Intent != "" {
		u.Text(c, i.Plan.Intent).FontSize(14)
	}
	if i.Review != "" {
		label(c, i.Review).TextColor(accent)
	}
	if i.Consistency != "" {
		label(c, "组照 · "+i.Consistency)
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
			if u.PrimaryButton(c, "我已检查此张").Clicked() {
				a.ask("请核对此版本的色彩、构图和保留细节，确认通过人工复核。"+j.Preservation, func() { a.run(j, "接受复核", "", k) })
			}
		}
		if i.State == jobs.Reviewed && j.ReviewMode != "" && i.Output.SHA256 != i.AdoptedSHA256 {
			if u.PrimaryButton(c, "采用此张").Clicked() {
				a.run(j, "采用版本", "", k)
			}
		}
		if (j.CanPublish(i) || i.State == jobs.Delivered) && i.AdoptedSHA256 != "" {
			a.trayButton(c, j, i)
			if len(j.Items) > 1 && u.Button(c, "整组已采用版本加入清单").Clicked() {
				for _, other := range j.Items {
					if (j.CanPublish(other) || other.State == jobs.Delivered) && other.AdoptedSHA256 != "" && !slices.ContainsFunc(a.tray, func(v jobs.VersionRef) bool { return v.PhotoID == other.ID }) {
						a.tray = append(a.tray, versionRef(j, other))
					}
				}
				a.notice = fmt.Sprintf("清单共 %d 张，已有版本保持不变", len(a.tray))
			}
		}
		if j.State != jobs.Running && !j.DeliveryOnly {
			row(c).Wrap().Children(func() {
				if u.Button(c, "只修订此张").Clicked() {
					a.revise(j, i, false)
				}
				if len(j.Items) > 1 && u.Button(c, "修订整组").Clicked() {
					a.revise(j, i, true)
				}
				if a.style.Learn && u.Button(c, "不喜欢此风格").Clicked() {
					a.feedback(j, i, false)
				}
			})
			row(c).Gap(6).Children(func() {
				u.Select(c, &a.style.Style, app.Styles).MinWidth(0).Grow(1)
				u.Select(c, &a.style.Strength, app.Strengths).MinWidth(0).Grow(1)
			})
			row(c).Gap(6).Children(func() {
				u.Select(c, &a.review, reviews).MinWidth(0).Grow(1)
				u.Select(c, &a.style.Delivery, app.DeliveryPresets).MinWidth(0).Grow(1)
			})
			label(c, "下次修订使用以上设置，修改要求填在底部")
		}
		if len(i.Previous) > 0 && u.Button(c, "比较自动修订").Clicked() {
			a.openPair([]source{candidate(i.Previous[0], "上次候选"), candidate(i.Output, "自动修订")})
			a.viewRefs = []domain.Ref{i.Ref}
		}
	}
	u.Text(c, "此图版本").Bold()
	for _, v := range a.jobs {
		if v.Kind != jobs.Edit || v.DeliveryOnly {
			continue
		}
		for _, item := range v.Items {
			if item.ID != i.ID || item.Revision != i.Revision {
				continue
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
	if u.Button(c, name).Clicked() {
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
