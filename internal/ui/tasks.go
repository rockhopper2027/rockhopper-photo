package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"fmt"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

func (a *Desktop) refreshJobs() {
	a.jobGeneration++
	gen := a.jobGeneration
	a.work(func() error {
		list, err := a.w.Jobs.List(a.ctx)
		if err != nil {
			return err
		}
		a.post(func() {
			if gen != a.jobGeneration {
				return
			}
			a.jobs = list
			if len(list) > 0 && a.currentJob == 0 {
				a.currentJob = list[0].ID
			}
		})
		return nil
	})
}
func (a *Desktop) job() jobs.Job {
	for _, j := range a.jobs {
		if j.ID == a.currentJob {
			return j
		}
	}
	return jobs.Job{}
}
func (a *Desktop) propose(kind, prompt string, refs []domain.Ref, parent int64) {
	a.proposeOnce(kind, prompt, refs, parent, "")
}
func (a *Desktop) proposeOnce(kind, prompt string, refs []domain.Ref, parent int64, request string) {
	if a.submitting {
		return
	}
	if len(refs) == 0 {
		a.notice = "当前范围没有照片"
		return
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = map[string]string{jobs.Inspect: "识别主体、场景、活动、光线、色彩与构图", jobs.Select: "按场景分组，每组推荐一张", jobs.LocalSelect: "本地检查相似画面、纹理与曝光，不发送照片", jobs.Edit: "自然通透，保留构图和真实质感"}[kind]
	}
	trials := 0
	if kind == jobs.Edit {
		trials = max(0, slices.Index([]string{"跳过试色", "试色 1 张", "试色 2 张", "试色 3 张"}, a.trialCount))
	}
	opts := a.editOptions(parent, trials, request)
	if kind == jobs.Edit {
		prompt = a.style.Instruction(prompt, a.reference)
	}
	a.startProposal(kind, prompt, refs, opts)
}
func (a *Desktop) startProposal(kind, prompt string, refs []domain.Ref, opts jobs.EditOptions) {
	if a.submitting {
		return
	}
	a.submitting = true
	refs = slices.Clone(refs)
	a.work(func() error {
		defer a.post(func() { a.submitting = false })
		var j jobs.Job
		var err error
		if kind == jobs.Edit {
			j, err = a.w.Jobs.CreateEdit(a.ctx, prompt, refs, opts)
		} else {
			j, err = a.w.Jobs.CreateOnce(a.ctx, kind, prompt, refs, opts.Parent, opts.Trials, opts.Request)
		}
		if err != nil {
			return err
		}
		_ = a.w.Record(app.Message{Role: "local", Text: "已创建 " + j.Kind + " · " + j.State, Job: j.ID, Scope: refs})
		a.post(func() {
			a.currentJob = j.ID
			if len(j.Items) > 0 {
				a.focusPhoto(j.Items[0].ID)
			}
			a.nav(studio)
			a.refreshMessages()
			a.notice = ""
			if j.Kind == jobs.Edit {
				a.prompt = ""
				if a.wizard {
					a.wizard = false
					a.prefs.Guided = true
					a.setPrefs()
				}
			}
			if j.State == jobs.Queued && (j.Kind == jobs.Base || j.LocalOnly || j.InheritedAuthorization) {
				a.run(j, "继续", "", 0)
			}
		})
		return nil
	})
}
func (a *Desktop) run(j jobs.Job, action, dest string, index int) {
	a.work(func() error {
		err := a.w.Jobs.RunShown(a.ctx, j, action, dest, index)
		if err == nil && (action == "采用" || action == "采用版本") {
			a.post(func() {
				for k, i := range j.Items {
					if (action == "采用" && i.State == jobs.Trial) || (action == "采用版本" && k == index) {
						a.feedback(j, i, true)
					}
				}
			})
		}
		a.post(func() { a.refreshJobs(); a.reload() })
		return err
	})
}
func (a *Desktop) stop(j jobs.Job, action string) {
	a.work(func() error { return a.w.Jobs.Stop(j.ID, action) })
}
func (a *Desktop) export(j jobs.Job) {
	dir := a.prefs.Destination
	if j.Destination != "" {
		dir = j.Destination
	}
	check := func(d string) {
		a.work(func() error {
			summary, e := a.w.Preflight(a.ctx, j, d)
			if e != nil {
				return e
			}
			a.post(func() {
				review := j.Grants[jobs.Reviewer]
				if review.Model == "" {
					review.Model = "人工或已采用版本"
				}
				preset := "原尺寸"
				if j.Delivery.MaxEdge > 0 {
					preset = fmt.Sprintf("长边 ≤ %d px · JPEG %d", j.Delivery.MaxEdge, j.Delivery.JPEGQuality)
				}
				a.ask(fmt.Sprintf("%s · 复审 %s · 共 %d 张原片\n%s\n仅发布已复核和采用的版本，保留已有文件。", preset, review.Model, len(j.Items), summary), func() { a.run(j, "导出", d, 0) })
			})
			return nil
		})
	}
	if dir == "" {
		a.choose("选择交付目录", true, check)
	} else {
		check(dir)
	}
}
func (a *Desktop) taskPhotos(j jobs.Job) {
	if a.sourceJob == j.ID {
		return
	}
	a.sourceJob = j.ID
	a.work(func() error {
		ps, err := a.w.Library.List(a.ctx, cat.Query{IDs: refIDs(j.Refs()), Limit: -1})
		if err != nil {
			return err
		}
		src := map[int64]source{}
		for _, p := range ps {
			if p.Available {
				src[p.ID] = original(p)
			}
		}
		a.post(func() {
			if a.sourceJob == j.ID {
				a.taskSources = src
			}
		})
		return nil
	})
}
func (a *Desktop) taskPage(c *u.Context) {
	j := a.job()
	if j.ID != 0 {
		a.taskPhotos(j)
	}
	u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Children(func() {
		u.Scroll(c).Width(244).Padding(14).Gap(8).Background(panel).Children(func() {
			title(c, a.page).MarginBottom(8)
			for k, t := range a.jobs {
				b := u.Column(c.Key(t.ID)).Padding(12).Gap(6).Radius(7).Focusable()
				if t.ID == j.ID {
					b.Background(tint)
				} else if b.Hovered() {
					b.Background(raised)
				}
				b.Children(func() {
					row(c).Children(func() {
						u.Text(c, fmt.Sprintf("#%d  %s", len(a.jobs)-k, t.Kind)).Bold()
						spacer(c)
						label(c, t.State).TextColor(accent)
					})
					caption := t.Prompt
					if len(t.Items) == 1 {
						caption = fmt.Sprintf("照片 %d · %s", t.Items[0].ID, t.Prompt)
					}
					if strings.HasPrefix(t.Session, "Color 24 · ") {
						caption = strings.TrimPrefix(t.Session, "Color 24 · ")
					}
					label(c, short(caption, 23)).SingleLine()
					label(c, fmt.Sprintf("%s   ·   %d 张", t.Created.Format("01-02 15:04"), len(t.Items)))
				})
				if b.Clicked() {
					a.currentJob = t.ID
					a.rounds = grantOptions[0]
				}
			}
		})
		if j.ID == 0 {
			u.Column(c).Grow(1).Center().Gap(16).Children(func() {
				title(c, "还没有任务")
				label(c, "选择一张或一组照片，告诉我想要的效果。")
				if u.Button(c, "前往照片库").Clicked() {
					a.nav(gallery)
				}
			})
			return
		}
		u.Scroll(c.Key(j.ID)).Grow(1).MinWidth(0).Padding(20).Gap(12).Children(func() {
			row(c).Children(func() {
				title(c, j.Kind+"  /  "+j.State)
				if u.Button(c, "在创作空间打开").Clicked() {
					a.nav(studio)
				}
			})
			if j.Kind == jobs.Edit {
				v := a.version(j)
				note := fmt.Sprintf("第 %d 版", v)
				if j.Approved {
					note += " · 已采用试色"
				}
				if j.Trials == 0 {
					note += " · 跳过试色"
				}
				label(c, note).TextColor(accent)
			}
			u.Text(c, j.Prompt)
			usage := fmt.Sprintf("%d tokens", j.Tokens)
			if j.UnknownUsage || j.InFlight {
				usage = "用量未知"
			}
			label(c, fmt.Sprintf("%s · %s · %d 次请求 · %s   %s", j.Session, j.Summary(), j.Calls, usage, j.Stage))
			if j.EngineVersion != "" {
				label(c, "RawTherapee "+j.EngineVersion+" · sRGB · JPEG 4:4:4")
			}
			if j.Reason != "" {
				u.Text(c, j.Reason).TextColor(accent)
			}
			if j.Parent != 0 && quiet(c, "打开上个版本", false).AlignSelf(u.Start).Clicked() {
				a.currentJob = j.Parent
				a.rounds = grantOptions[0]
			}
			a.jobActions(c, j)
			for k, i := range j.Items {
				a.jobItem(c, j, k, i)
			}
		})
	})
}
func (a *Desktop) jobActions(c *u.Context, j jobs.Job) {
	ready, send := 0, 0
	for _, i := range j.Items {
		if j.CanPublish(i) {
			ready++
		}
		if i.State != jobs.Skip && i.State != jobs.Done && i.State != jobs.Delivered && i.State != jobs.Manual && i.State != jobs.Reviewed && !i.Reused {
			send++
		}
	}
	for _, role := range []string{jobs.Vision, jobs.Planner, jobs.Reviewer} {
		if g, ok := j.Grants[role]; ok {
			label(c, g.Label())
		}
	}
	a.authorizationInfo(c, j)
	if j.State == jobs.Consent {
		u.Column(c).Padding(14).Gap(8).Background(tint).Radius(8).Children(func() {
			u.Text(c, fmt.Sprintf("授权发送 %d 张照片的预览和本任务文字 · 共 %d 张", send, len(j.Items))).Bold()
			label(c, "仅发送无元数据的 JPEG，长边不超过 1280 像素。人脸、地标和文字仍可被识别，服务商可能留存。")
			if j.Kind == jobs.Select {
				label(c, "先在本机比较相似度。长连拍会分段比较，同组首选可能再次发送复选。")
			}
			if j.Kind == jobs.Edit {
				if j.ReviewMode == jobs.ReviewManual {
					label(c, "本人检查 · 仅发送规划所需的预览，不调用复审模型。")
				}
				if j.Trials > 0 {
					label(c, fmt.Sprintf("先试色 %d 张，确认后再逐张适配、显影与复审。", j.Trials))
				} else {
					label(c, "将跳过试色，直接显影和复审。")
				}
			}
			a.grant(c, j)
			row(c).Wrap().Children(func() {
				if u.PrimaryButton(c, "授权并开始").Clicked() {
					if j.InFlight {
						a.ask("上次请求结果未知，重新授权可能重复计费。", func() { a.authorize(j) })
					} else {
						a.authorize(j)
					}
				}
				if u.Button(c, "拒绝").Clicked() {
					a.stop(j, "取消")
				}
				if u.Button(c, "缩小范围").Clicked() {
					a.show(cat.Query{IDs: refIDs(j.Refs())})
				}
			})
		})
	}
	row(c).Wrap().Children(func() {
		switch j.State {
		case jobs.Trial:
			if u.PrimaryButton(c, "采用此版并复审").Clicked() {
				a.run(j, "采用", "", 0)
			}
		case jobs.Running:
			if u.Button(c, "暂停").Clicked() {
				a.stop(j, "暂停")
			}
		case jobs.Paused, jobs.Queued, jobs.Failed, jobs.Partial:
			name := "继续"
			if j.State == jobs.Failed || j.State == jobs.Partial {
				name = "仅重试失败项"
			}
			if u.PrimaryButton(c, name).Clicked() {
				if j.InFlight {
					a.ask("请求结果未知，重试可能重复计费。", func() { a.run(j, "继续", "", 0) })
				} else {
					a.run(j, "继续", "", 0)
				}
			}
		}
		if ready > 0 && (j.State == jobs.Ready || j.State == jobs.Manual) && u.PrimaryButton(c, fmt.Sprintf("导出 %d 张", ready)).Clicked() {
			a.export(j)
		}
		if j.Destination != "" && u.Button(c, "打开目录").Clicked() {
			a.work(func() error { return mygo.Shell.OpenPath(j.Destination) })
		}
		if u.Button(c, "查看名单").Clicked() {
			a.show(cat.Query{IDs: refIDs(j.Refs())})
		}
		if (j.State == jobs.Paused || j.State == jobs.Consent) && len(j.Grants) > 0 && u.Button(c, "更新角色授权").Clicked() {
			a.work(func() error { return a.w.Jobs.Rebind(a.ctx, j.ID) })
		}
		if j.State != jobs.Done && j.State != jobs.Canceled && j.State != jobs.Consent {
			if len(j.Grants) > 0 && u.Button(c, "撤销授权").Clicked() {
				a.stop(j, "撤销授权")
			}
			if u.Button(c, "取消任务").Clicked() {
				a.stop(j, "取消")
			}
		}
	})
	if (j.Kind == jobs.Edit || j.Kind == jobs.Base) && j.State == jobs.Paused && strings.Contains(j.Reason, "显影器") {
		if u.Button(c, "配置显影器").Clicked() {
			a.nav(settings)
		}
	}
	if a.page == tasks && j.Kind == jobs.Edit && !j.DeliveryOnly && j.State != jobs.Running {
		row(c).Wrap().Children(func() {
			for _, label := range []string{"更自然", "保留构图", "再试一版"} {
				if u.Button(c, label).Clicked() {
					a.propose(jobs.Edit, label, j.Refs(), j.ID)
				}
			}
		})
	}
	if j.Kind == jobs.Select && j.State == jobs.Done {
		choices := a.choices(j.ID)
		refs := choices.Final(j)
		if j.LocalOnly {
			if u.Button(c, "交给 AI 组内比较").Clicked() {
				scope := make([]domain.Ref, 0, len(j.Items))
				for _, i := range j.Items {
					r := choices.Ref(i)
					if r.Pick != "排除" {
						scope = append(scope, r)
					}
				}
				a.propose(jobs.Select, a.prompt, scope, j.ID)
			}
		}
		if choices.Requirements != "" {
			label(c, "保留与复审要求 · "+choices.Requirements)
		}
		row(c).Wrap().Children(func() {
			if u.PrimaryButton(c, fmt.Sprintf("按最终名单试色 · %d 张", len(refs))).Disabled(len(refs) == 0).Clicked() {
				a.propose(jobs.Edit, choices.Prompt(a.prompt), refs, j.ID)
			}
			if u.Button(c, "将输入设为保留要求").Clicked() {
				if len(j.Items) > 0 {
					a.decide(j.ID, j.Items[0].ID, "保留要求", a.prompt)
				}
			}
			if len(refs) == 0 {
				label(c, "没有合格首选，可手动标为必选")
			}
		})

	}
}
func (a *Desktop) jobItem(c *u.Context, j jobs.Job, k int, i jobs.Item) {
	card := u.Column(c.Key(i.ID)).Padding(12).Background(panel).Radius(8).Gap(8)
	visible := card.InViewMargin(120)
	card.Children(func() {
		row(c).Children(func() {
			u.Text(c, fmt.Sprintf("%02d   ·   照片 %d", k+1, i.ID)).Bold()
			if i.Protect || (j.Kind == jobs.Select && j.State == jobs.Done && a.choices(j.ID).Ref(i).Protect) {
				label(c, "保护画幅").TextColor(accent)
			}
			if i.Pick != "" && !(j.Kind == jobs.Select && j.State == jobs.Done && a.choices(j.ID).Picks[i.ID] != "") {
				label(c, i.Pick)
			}
			if i.Reused {
				label(c, "复用已有识别")
			}
			if i.Group != "" {
				label(c, i.Group+" · "+i.Rank)
			}
			spacer(c)
			label(c, i.State).TextColor(accent)
		})
		if i.Reason != "" {
			u.Text(c, i.Reason).FontSize(13)
		}
		if i.Baseline.Path != "" {
			base := candidate(i.Baseline, "本地基准")
			base.crop = i.Plan.Crop
			pair := []source{base}
			if i.Output.Path != "" {
				pair = append(pair, candidate(i.Output, "候选版"))
			}
			row(c).Height(160).Children(func() {
				for _, src := range pair {
					if !visible {
						continue
					}
					pic := a.load(src, media.Thumbnail)
					if pic.bitmap != nil {
						if u.Image(c, pic.bitmap).Grow(1).Width(0).Height(156).Fit(u.Contain).Clicked() {
							a.openPair(pair)
							a.viewRefs = []domain.Ref{i.Ref}
						}
					} else {
						label(c, pic.status).Grow(1)
					}
				}
			})
			if i.Plan.Intent != "" {
				u.Text(c, i.Plan.Intent).FontSize(13)
			}
			if cr := i.Plan.Crop; cr != nil {
				label(c, fmt.Sprintf("裁剪 %.2f:1 · 框外舍弃，打开对比查看边界", float64(cr.Width)/float64(cr.Height)))
			}
			if i.Output.Path != "" {
				label(c, fmt.Sprintf("%d × %d · %.2f MB · %s", i.Output.Width, i.Output.Height, float64(i.Bytes)/1e6, i.Review))
			}
			if i.Receipt.Path != "" && i.State == jobs.Delivered {
				label(c, i.Receipt.Path)
			}
			row(c).Wrap().Children(func() {
				openLabel := "打开对比"
				if len(pair) == 1 {
					openLabel = "查看基准"
				}
				if u.Button(c, openLabel).Clicked() {
					a.openPair(pair)
					a.viewRefs = []domain.Ref{i.Ref}
				}
				if i.State == jobs.Manual && u.Button(c, "接受审美差异").Clicked() {
					a.ask("硬性质检已通过。接受此项复审分歧并允许导出？", func() { a.run(j, "接受复核", "", k) })
				}
				if len(i.Previous) > 0 && u.Button(c, "比较自动修订").Clicked() {
					a.openPair([]source{candidate(i.Previous[0], "上次候选"), candidate(i.Output, "自动修订")})
					a.viewRefs = []domain.Ref{i.Ref}
				}
				if i.Receipt.Path != "" && i.State == jobs.Delivered && u.Button(c, "打开成片").Clicked() {
					a.openPair([]source{{path: i.Receipt.Path, rev: i.Receipt.SHA256, name: "最终成片"}})
					a.viewRefs = []domain.Ref{i.Ref}
				}
				if j.Kind == jobs.Edit && !j.DeliveryOnly && u.Button(c, "只修订此张").Clicked() {
					if strings.TrimSpace(a.prompt) == "" {
						a.notice = "在底部输入修改要求后，再点「只修订此张」"
						a.focus = true
					} else {
						a.propose(jobs.Edit, a.prompt, []domain.Ref{i.Ref}, j.ID)
					}
				}
			})
		} else {
			row(c).Wrap().Children(func() {
				if visible {
					if src, ok := a.taskSources[i.ID]; ok && src.rev == i.Revision {
						thumb := a.load(src, media.Thumbnail)
						if thumb.bitmap != nil {
							u.Image(c, thumb.bitmap).Size(108, 78).Fit(u.Contain)
						} else {
							u.Box(c).Size(108, 78)
						}
					} else {
						u.Box(c).Size(108, 78)
					}
				} else {
					u.Box(c).Size(108, 78)
				}
				if u.Button(c, "查看原图").Clicked() {
					a.work(func() error {
						p, e := a.w.Library.Verify(a.ctx, i.ID, i.Revision)
						if e == nil {
							a.post(func() { a.openPair([]source{original(p)}); a.viewRefs = []domain.Ref{i.Ref} })
						}
						return e
					})
				}
				if j.State == jobs.Consent && j.Kind == jobs.Edit && k > 0 && u.Button(c, "改用此张试色").Clicked() {
					refs := j.Refs()
					refs[k], refs[0] = refs[0], refs[k]
					a.propose(jobs.Edit, j.Prompt, refs, j.ID)
				}
				if j.Kind == jobs.Select && j.State == jobs.Done {
					choices := a.choices(j.ID)
					r := choices.Ref(i)
					if pick := choices.Picks[i.ID]; pick != "" {
						label(c, "手选 · "+pick).TextColor(accent)
					}
					for _, pick := range []string{"必选", "排除", "替换本组首选", "恢复推荐"} {
						if u.Button(c, pick).Clicked() {
							a.decide(j.ID, i.ID, pick, "")
						}
					}
					protect := "保护画幅"
					if r.Protect {
						protect = "解除保护"
					}
					if u.Button(c, protect).Disabled(i.Protect || domain.Protected(choices.Requirements)).Clicked() {
						a.decide(j.ID, i.ID, protect, "")
					}
					for n := len(choices.History) - 1; n >= 0; n-- {
						d := choices.History[n]
						if d.Photo == i.ID && d.Action == "替换本组首选" && len(d.Replaced) > 0 && r.Pick == "必选" {
							label(c, fmt.Sprintf("替换照片 %v", d.Replaced))
							break
						}
					}

				}
			})
		}
	})
}
func refIDs(refs []domain.Ref) []int64 {
	out := make([]int64, len(refs))
	for k, r := range refs {
		out[k] = r.ID
	}
	return out
}

// Only revisions in the same edit branch participate in ordinal references.
func (a *Desktop) versions(j jobs.Job) []jobs.Job {
	var chain []jobs.Job
	for j.Kind == jobs.Edit {
		chain = append(chain, j)
		if j.Parent == 0 || len(chain) > len(a.jobs) {
			break
		}
		idx := slices.IndexFunc(a.jobs, func(old jobs.Job) bool { return old.ID == j.Parent })
		if idx < 0 {
			break
		}
		j = a.jobs[idx]
	}
	slices.Reverse(chain)
	return chain
}
func (a *Desktop) version(j jobs.Job) int {
	if len(j.Items) > 0 && j.Items[0].VersionNumber > 0 {
		return j.Items[0].VersionNumber
	}
	return len(a.versions(j))
}

func (a *Desktop) choices(id int64) jobs.Selection {
	if a.decisions == nil {
		a.decisions = map[int64]jobs.Selection{}
	}
	if existing, ok := a.decisions[id]; ok {
		return existing
	}
	c, err := a.w.Jobs.Selection(id)
	if err != nil {
		a.notice = err.Error()
		return jobs.Selection{}
	}
	a.decisions[id] = c
	return c
}
func (a *Desktop) decide(job, photo int64, action, requirements string) bool {
	choices, err := a.w.Jobs.Decide(job, photo, action, requirements)
	if err != nil {
		a.notice = err.Error()
		return false
	}
	if a.decisions == nil {
		a.decisions = map[int64]jobs.Selection{}
	}
	a.decisions[job] = choices
	if action == "保留要求" {
		a.prompt = ""
	}
	return true
}
