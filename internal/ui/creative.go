package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

type studioState struct {
	wizard                     bool
	engineReport, price, limit string
	style                      app.StyleProfile
	reference, referenceName   string
	referenceGen               int
	review, rounds             string
	editJob, photoID           int64
	split                      float32
	wipe, large                bool
	panX, panY                 float32
	compareVersion             int64
	tray                       []jobs.VersionRef
}

var reviews = []string{"AI 自动复审", "我自行确认"}
var grantOptions = []string{"仅本次", "另授权 1 轮", "另授权 2 轮", "另授权 3 轮", "另授权 4 轮", "另授权 5 轮"}

func (a *Desktop) initStudio() {
	a.style = a.prefs.Profile
	a.split = .5
	a.review = reviews[0]
	a.rounds = grantOptions[0]
	v := a.w.Client.Meter.Snapshot()
	a.price = fmt.Sprintf("%.4f", float64(v.Price)/1e4)
	a.limit = fmt.Sprintf("%.4f", float64(v.Limit)/1e4)
}
func (a *Desktop) styleFields(c *u.Context) {
	u.Select(c, &a.style.Style, app.Styles).Width(119)
	u.Select(c, &a.style.Strength, app.Strengths).Width(86)
	u.Select(c, &a.review, reviews).Width(126)
	u.Select(c, &a.style.Delivery, app.DeliveryPresets).Width(124)
}
func (a *Desktop) creativeBar(c *u.Context) {
	row(c).Padding(4, 18).Background(panel).Children(func() {
		label(c, "修图")
		a.styleFields(c)
		if a.reference != "" {
			if quiet(c, "清除参考 · "+short(a.referenceName, 9), true).Clicked() {
				a.referenceGen++
				a.reference = ""
				a.referenceName = ""
			}
		} else if u.Button(c, "设为参考").Disabled(a.current().ID == 0).Clicked() {
			p := a.current()
			a.referenceGen++
			gen := a.referenceGen
			a.notice = "在本机提取参考图色调，修图时仅附加统计值"
			a.work(func() error {
				text, err := a.w.ReferenceStyle(a.ctx, domain.Ref{ID: p.ID, Revision: p.Revision})
				if err == nil {
					a.post(func() {
						if a.referenceGen == gen {
							a.reference = text
							a.referenceName = p.Name
							a.notice = text
						}
					})
				}
				return err
			})
		}
		spacer(c)
		if u.Button(c, "三种试色").Disabled(len(a.photos) == 0 || a.submitting).Clicked() {
			a.alternatives()
		}
	})
}

func (a *Desktop) delivery() rt.DeliveryOptions {
	switch a.style.Delivery {
	case app.DeliveryPresets[1]:
		return rt.DeliveryOptions{JPEGQuality: 92, MaxEdge: 2560}
	case app.DeliveryPresets[2]:
		return rt.DeliveryOptions{JPEGQuality: 88, MaxEdge: 1280}
	}
	return rt.DeliveryOptions{}
}

func (a *Desktop) editOptions(parent int64, trials int, request string) jobs.EditOptions {
	mode := jobs.ReviewAI
	if a.review == reviews[1] {
		mode = jobs.ReviewManual
	}
	o := jobs.EditOptions{Parent: parent, Trials: trials, Request: request, Style: a.style.Style, ReviewMode: mode, Delivery: a.delivery()}
	for _, j := range a.jobs {
		if j.ID == parent && j.Kind == jobs.Edit {
			o.Representative = j.Representative
		}
		if j.ID == parent && j.Kind == jobs.Select {
			o.Preservation = a.choices(parent).Requirements
		}
	}
	return o
}

// A new direction is a separate proposal. The user sees the exact target
// before any preview or model call, even for side-by-side alternatives.
func (a *Desktop) alternatives() {
	ps := a.scope()
	if len(ps) == 0 {
		return
	}
	p := ps[0]
	if cur := a.current(); cur.ID != 0 && (a.selection.Len() == 0 || a.selection.Has(cur.ID)) {
		p = cur
	}
	refs := a.w.Refs(ps)
	one := slices.IndexFunc(refs, func(r domain.Ref) bool { return r.ID == p.ID })
	if one < 0 {
		return
	}
	refs[0], refs[one] = refs[one], refs[0]
	if refs[0].Pick == "排除" {
		a.notice = "代表图已排除，请另选一张"
		return
	}
	style, ref, input := a.style, a.reference, a.prompt
	opts := a.editOptions(0, 1, "")
	names := []string{style.Style}
	for _, n := range app.Styles {
		if n != style.Style && len(names) < 3 {
			names = append(names, n)
		}
	}
	a.ask(fmt.Sprintf("以 %s 为代表图，建立「%s」三个试色方案。每版分别授权，只在采用后继续余下名单，共 %d 张。", p.Name, strings.Join(names, "、"), len(refs)), func() {
		a.submitting = true
		a.work(func() error {
			defer a.post(func() { a.submitting = false; a.refreshJobs() })
			for n, name := range names {
				opts.Style = name
				style.Style = name
				j, err := a.w.Jobs.CreateEdit(a.ctx, style.Instruction(input, ref), refs, opts)
				if err != nil {
					return err
				}
				if n == 0 {
					a.post(func() { a.currentJob = j.ID; a.nav(studio) })
				}
			}
			return nil
		})
	})
}

func (a *Desktop) revise(j jobs.Job, i jobs.Item, group bool) {
	if strings.TrimSpace(a.prompt) == "" {
		a.notice = "请在底部输入修订要求"
		a.focus = true
		return
	}
	refs := []domain.Ref{i.Ref}
	if group {
		refs = j.Refs()
	}
	a.propose(jobs.Edit, a.prompt, refs, j.ID)
}
func (a *Desktop) applyReference(j jobs.Job, i jobs.Item) {
	refs := a.w.Refs(a.chosen())
	if len(refs) == 0 {
		refs = j.Refs()
	}
	refs = slices.DeleteFunc(refs, func(r domain.Ref) bool { return r.ID == i.ID || r.Pick == "排除" })
	if len(refs) == 0 {
		a.notice = "先在照片库勾选其他照片，再回到此作品应用风格"
		return
	}
	opts := a.editOptions(0, 1, "")
	v := versionRef(j, i)
	opts.Representative = &v
	opts.Style = j.Style
	opts.Preservation = j.Preservation
	text := "参照已采用代表图的风格，逐张适配光线和主体。" + a.prompt
	a.ask(fmt.Sprintf("将照片 %d 的已采用风格应用到另 %d 张，先试色一张。下一步核对名单与接收方。", i.ID, len(refs)), func() {
		a.startProposal(jobs.Edit, text, refs, opts)
	})
}
func (a *Desktop) feedback(j jobs.Job, i jobs.Item, yes bool) {
	if !a.style.Learn || i.Output.SHA256 == "" {
		return
	}
	a.style = a.style.Feedback(fmt.Sprintf("%d/%d/%s", j.ID, i.ID, i.Output.SHA256), j.Style, yes)
	a.prefs.Profile.Votes = a.style.Votes
	a.prefs.Profile.Learn = true
	if err := a.w.Set(a.prefs); err != nil {
		a.notice = err.Error()
		return
	}
	a.notice = "已记录本地偏好 · " + a.style.Summary()
}
func (a *Desktop) grant(c *u.Context, j jobs.Job) {
	if j.Kind != jobs.Edit || j.ReviewMode == "" {
		return
	}
	u.Select(c, &a.rounds, grantOptions).Width(152)
	if a.rounds != grantOptions[0] {
		label(c, "自确认起 2 小时内，仅同作品、同名单、同用途、同接收方的修订可复用。")
	}
}
func (a *Desktop) authorize(j jobs.Job) {
	rounds := slices.Index(grantOptions, a.rounds)
	a.rounds = grantOptions[0]
	if rounds <= 0 || j.ReviewMode == "" {
		a.run(j, "授权", "", 0)
		return
	}
	a.work(func() error {
		defer a.post(a.refreshJobs)
		return a.w.Jobs.AuthorizeShown(a.ctx, j, jobs.RevisionAuthorization{Rounds: rounds, ExpiresAt: time.Now().Add(2 * time.Hour)})
	})
}
func (a *Desktop) authorizationInfo(c *u.Context, j jobs.Job) {
	v := j.RevisionAuthorization
	if v == nil || !v.Revoked.IsZero() {
		return
	}
	label(c, fmt.Sprintf("修订授权剩余 %d 轮 · 到期 %s", v.Remaining, v.ExpiresAt.Format("01-02 15:04")))
	if u.Button(c, "撤销多轮授权").Clicked() {
		a.work(func() error { defer a.post(a.refreshJobs); return a.w.Jobs.RevokeRevisionAuthorization(j) })
	}
}

func versionRef(j jobs.Job, i jobs.Item) jobs.VersionRef {
	return jobs.VersionRef{JobID: j.ID, PhotoID: i.ID, SHA256: i.Output.SHA256, Attempt: len(i.PriorVersions) + 1}
}
