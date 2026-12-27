package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	cat "autophoto/internal/adapters/catalog"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

type studioState struct {
	groupFocus               int64
	groupStart               int
	showRequest              int64
	revisionText             string
	tuneRevision             bool
	showReview               bool
	matchStyle               *styleReference
	wizard                   bool
	editText, price, limit   string
	style                    app.StyleProfile
	reference, referenceName string
	referenceGen             int
	review, rounds           string
	editJob, photoID         int64
	split                    float32
	wipe, large              bool
	panX, panY               float32
	compareVersion           int64
	tray                     []jobs.VersionRef
}

var reviews = []string{"AI 自动复审", "我自行确认"}
var grantOptions = []string{"仅本次", "另授权 1 轮", "另授权 2 轮", "另授权 3 轮", "另授权 4 轮", "另授权 5 轮"}

func (a *Desktop) initStudio() {
	a.style = a.prefs.Profile
	a.split = .5
	a.review = reviews[0]
	if a.prefs.ManualReview {
		a.review = reviews[1]
	}
	a.rounds = grantOptions[0]
	v := a.w.Client.Meter.Snapshot()
	a.price = fmt.Sprintf("%.4f", float64(v.Price)/1e4)
	a.limit = fmt.Sprintf("%.4f", float64(v.Limit)/1e4)
}
func (a *Desktop) creativePanel(c *u.Context) {
	u.Scroll(c.Key("edit")).Width(inspectorWidth).Background(panel).Padding(18).Gap(12).Children(func() {
		row(c).Children(func() {
			title(c, "修图").FontSize(17)
			spacer(c)
			if symbol(c, iconClose, "关闭修图", false).Clicked() {
				if a.page == viewer {
					a.viewerEdit = false
				} else {
					a.editing = false
				}
			}
		})
		scope := a.scopeLabel()
		if a.page == viewer {
			scope += "   ·   " + a.current().Name
		}
		label(c, scope).TextColor(accent).SingleLine().Tooltip(scope)
		if a.page == gallery {
			if off := a.offPageSelection(); off > 0 {
				if quiet(c, fmt.Sprintf("含本页外 %d 张，核对名单", off), true).Clicked() {
					a.toggleOnly()
				}
			}
		}
		u.TextInput(c, &a.editText).Label("修图要求").Placeholder("描述想要的效果（可选）").Height(40)
		label(c, "风格和强度")
		row(c).Children(func() {
			u.Select(c, &a.style.Style, app.Styles).Label("风格").MinWidth(0).Grow(1)
			u.Select(c, &a.style.Strength, app.Strengths).Label("强度").MinWidth(0).Width(92)
		})
		label(c, "试色和复审")
		row(c).Children(func() {
			u.Select(c, &a.trialCount, trialOptions).Label("试色数量").MinWidth(0).Width(114)
			u.Select(c, &a.review, reviews).Label("复审方式").MinWidth(0).Grow(1)
		})
		label(c, "交付尺寸")
		u.Select(c, &a.style.Delivery, app.DeliveryPresets).Label("交付尺寸")
		rule(c)
		if a.reference != "" {
			if quiet(c, "清除参考 · "+short(a.referenceName, 9), true).Clicked() {
				a.referenceGen++
				a.reference = ""
				a.referenceName = ""
			}
		} else if u.Button(c, "设为参考").Disabled(a.current().ID == 0 && len(a.photos) != 1).Tooltip("从当前照片提取色调，不会附加参考图").Clicked() {
			p := a.current()
			if p.ID == 0 {
				p = a.photos[0]
			}
			a.referenceGen++
			gen := a.referenceGen
			a.flash("正在本机提取色调…")
			a.work(func() error {
				text, err := a.w.ReferenceStyle(a.ctx, domain.Ref{ID: p.ID, Revision: p.Revision})
				if err == nil {
					a.post(func() {
						if a.referenceGen == gen {
							a.reference = text
							a.referenceName = p.Name
							a.flash("已使用「" + p.Name + "」的色调作为参考")
						}
					})
				}
				return err
			})
		}
		if missing := a.missingRole(jobs.Edit); len(a.connections) == 0 || missing != "" {
			hint := "先连接修图模型。"
			if len(a.connections) > 0 {
				hint = "请为「" + missing + "」分配模型。"
			}
			label(c, hint+"返回后保留选择和要求，发送预览前会请你确认。").LineHeight(1.55)
			if primary(c, iconSettings, "设置模型连接").Clicked() {
				a.configure(false)
				a.config.reason = hint + "设置完成后，返回继续修图。"
			}
			return
		}
		if primary(c, iconStudio, "创建修图方案").Disabled(len(a.photos) == 0 || a.queryPending || a.submitting).Clicked() {
			a.propose(jobs.Edit, a.rosterPrompt(a.editText), a.actionRefs(a.scope()), a.rosterID)
		}
		if u.Button(c, "三种试色").Disabled(len(a.photos) == 0 || a.queryPending || a.submitting).Clicked() {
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
	refs := a.actionRefs(ps)
	one := slices.IndexFunc(refs, func(r domain.Ref) bool { return r.ID == p.ID })
	if one < 0 {
		return
	}
	refs[0], refs[one] = refs[one], refs[0]
	if refs[0].Pick == "排除" {
		a.notice = "代表图已排除，请另选一张"
		return
	}
	style, ref, input := a.style, a.reference, a.rosterPrompt(a.editText)
	opts := a.editOptions(a.rosterID, 1, "")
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
	if strings.TrimSpace(a.revisionText) == "" {
		return
	}
	refs := []domain.Ref{i.Ref}
	if group {
		refs = j.Refs()
	}
	a.propose(jobs.Edit, a.revisionText, refs, j.ID)
}

// Keep the adopted version fixed while the user searches for other photos.
type styleReference struct {
	version             jobs.VersionRef
	style, preservation string
}

func (a *Desktop) applyReference(j jobs.Job, i jobs.Item) {
	a.matchStyle = &styleReference{versionRef(j, i), j.Style, j.Preservation}
	a.closeChat()
	a.details, a.editing = false, false
	a.nav(gallery)
	a.selectionEpoch++
	a.selection.Remove(i.ID)
	if a.only {
		a.toggleOnly()
	}
	if a.query.IDs != nil || a.matched == 1 && len(a.photos) == 1 && a.photos[0].ID == i.ID {
		a.clearRoster()
		a.back, a.smartID = nil, 0
		a.replaceResults(cat.Query{})
		a.syncFilters()
	}
	a.focusSelected()
}

func (a *Desktop) returnToReference() {
	a.currentJob = a.matchStyle.version.JobID
	a.focusPhoto(a.matchStyle.version.PhotoID)
	a.nav(studio)
}

func (a *Desktop) styleTargets(c *u.Context) {
	ref := a.matchStyle
	row(c).Gap(8).MarginBottom(6).Children(func() {
		if tool(c, iconBack, "返回作品", false).Clicked() {
			a.returnToReference()
			return
		}
		label(c, "选择要套用「"+ref.style+"」的照片").SingleLine().MinWidth(0)
		spacer(c)
		if quiet(c, "取消套用", false).Clicked() {
			a.matchStyle = nil
			return
		}
		noTargets := a.selection.Len() == 0 || a.selection.Len() == 1 && a.selection.Has(ref.version.PhotoID)
		if primary(c, iconStudio, "应用到已选").Disabled(noTargets || a.submitting || a.queryPending).Clicked() {
			refs := a.actionRefs(a.chosen())
			refs = slices.DeleteFunc(refs, func(r domain.Ref) bool { return r.ID == ref.version.PhotoID || r.Pick == "排除" })
			if len(refs) == 0 {
				a.flash("请选择代表图以外、未标为排除的照片")
				return
			}
			if missing := a.missingRole(jobs.Edit); missing != "" {
				a.configure(false)
				a.config.reason = "请分配「" + missing + "」模型，已保留代表图和选择。"
				return
			}
			opts := a.editOptions(0, 1, "")
			opts.Representative = &ref.version
			opts.Style = ref.style
			opts.Preservation = ref.preservation
			text := "参照已采用代表图的风格，逐张适配光线和主体。"
			a.askFor("应用到组照", fmt.Sprintf("将「%s」应用到另 %d 张照片，先试色一张。代表图和已排除的照片不计入。下一步核对名单与接收方。", ref.style, len(refs)), func() {
				a.startProposal(jobs.Edit, text, refs, opts)
			})
		}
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
	row(c).Gap(10).Children(func() {
		label(c, "修订授权")
		u.Select(c, &a.rounds, grantOptions).Label("修订授权").MinWidth(0).Width(154)
	})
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
