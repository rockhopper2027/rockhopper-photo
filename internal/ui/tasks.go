package ui

import (
	cat "autophoto/internal/adapters/catalog"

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
	if missing := a.missingRole(kind); missing != "" {
		a.configure(false)
		a.config.reason = fmt.Sprintf("需要「%s」模型。连接后返回继续%s，当前选择和要求会保留。", missing, kind)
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
			if a.narrow {
				a.closeChat()
			}
			if len(j.Items) > 0 {
				a.focusPhoto(j.Items[0].ID)
			}
			a.nav(studio)
			a.editing = false
			a.revisionText = ""
			a.refreshMessages()
			a.notice = ""
			if j.Kind == jobs.Edit {
				a.editText = ""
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
func (a *Desktop) taskPhotos(j jobs.Job) {
	if a.sourceJob == j.ID {
		return
	}
	a.sourceJob = j.ID
	a.taskSources = nil
	a.work(func() error {
		ps, err := a.w.Library.List(a.ctx, cat.Query{IDs: refIDs(j.Refs()), Limit: -1})
		if err != nil {
			return err
		}
		src := map[int64]source{}
		for _, p := range ps {
			src[p.ID] = original(p)
		}
		a.post(func() {
			if a.sourceJob == j.ID {
				a.taskSources = src
			}
		})
		return nil
	})
}
func adoptionLabel(j jobs.Job) string {
	if j.ReviewMode == jobs.ReviewManual {
		return "采用试色并继续"
	}
	return "采用此版并复审"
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
	a.authorizationInfo(c, j)
	if j.State == jobs.Consent {
		a.consent(c, j, send)
		return
	}
	row(c).Wrap().Children(func() {
		switch j.State {
		case jobs.Trial:
			if primary(c, iconCheck, adoptionLabel(j)).Clicked() {
				a.run(j, "采用", "", 0)
			}
		case jobs.Running:
			if u.Button(c.Key("pause"), "暂停").Clicked() {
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
		if !(j.Kind == jobs.Select && j.State == jobs.Done) && quiet(c.Key("roster"), "查看名单", false).Clicked() {
			a.browse(cat.Query{IDs: refIDs(j.Refs())})
		}
		if j.State == jobs.Paused && len(j.Grants) > 0 && u.Button(c, "更新角色授权").Clicked() {
			a.work(func() error { return a.w.Jobs.Rebind(a.ctx, j.ID) })
		}
		if j.State != jobs.Done && j.State != jobs.Canceled && j.State != jobs.Consent {
			if len(j.Grants) > 0 && quiet(c.Key("revoke"), "撤销授权", false).Tooltip("停止后续请求，已经发送的请求仍可能计费").Clicked() {
				a.stop(j, "撤销授权")
			}
			if quiet(c.Key("cancel"), "取消任务", false).Clicked() {
				a.askFor("取消任务", "确定取消这项任务？已生成的版本和原片会保留。", func() { a.stop(j, "取消") })
			}
		}
	})
	if (j.Kind == jobs.Edit || j.Kind == jobs.Base) && j.State == jobs.Paused && strings.Contains(j.Reason, "显影器") {
		if u.Button(c, "配置显影器").Clicked() {
			a.configure(true)
		}
	}
	if a.page == tasks && a.taskDetails == j.ID && j.Kind == jobs.Edit && !j.DeliveryOnly && j.State != jobs.Running {
		row(c).Wrap().Children(func() {
			for _, label := range []string{"更自然", "保留构图", "再试一版"} {
				if u.Button(c, label).Clicked() {
					a.propose(jobs.Edit, label, j.Refs(), j.ID)
				}
			}
		})
	}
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
	if a.rosterID == job {
		for _, j := range a.jobs {
			if j.ID == job {
				a.updateRoster(j, choices)
				break
			}
		}
	}
	return true
}
