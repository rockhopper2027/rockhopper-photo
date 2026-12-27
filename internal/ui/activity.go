package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

func taskTitle(j jobs.Job) string {
	switch {
	case j.LocalOnly:
		return "本地初筛"
	case j.DeliveryOnly:
		return "汇集交付"
	case j.Kind == jobs.Select:
		return "AI 选片"
	case j.Kind == jobs.Edit && j.Style != "":
		return j.Style
	}
	return j.Kind
}
func (a *Desktop) taskPage(c *u.Context) {
	j := a.job()
	if j.ID == 0 {
		a.emptyWorkspace(c)
		return
	}
	a.taskPhotos(j)
	u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Children(func() {
		u.Column(c).Width(248).Background(panel).Border(1, line).BorderWidth(0, 1, 0, 0).Children(func() {
			row(c).Padding(22, 22, 16).Children(func() {
				title(c, tasks)
				spacer(c)
				label(c, fmt.Sprint(len(a.jobs)))
			})
			u.List(c, nil, len(a.jobs), func(k int) {
				t := a.jobs[k]
				on := t.ID == j.ID
				card := u.ButtonBase(c.Key(t.ID)).Column().AlignItems(u.Stretch).Gap(7).Radius(8).Padding(13).Label(fmt.Sprintf("任务 %d · %s · %s", len(a.jobs)-k, taskTitle(t), t.State))
				if on {
					card.Background(tint)
				} else if card.Hovered() {
					card.Background(raised)
				}
				card.Children(func() {
					row(c).Children(func() {
						u.Text(c, taskTitle(t)).Bold().SingleLine().MinWidth(0)
						spacer(c)
						s := label(c, t.State).SingleLine()
						if on || t.State == jobs.Running {
							s.TextColor(accent)
						}
					})
					if !t.LocalOnly && t.Prompt != "" {
						label(c, requestTitle(t)).SingleLine().TextColor(secondary)
					}
					label(c, fmt.Sprintf("%s     ·     %d 张", t.Created.Local().Format("01-02  15:04"), len(t.Items)))
				})
				if card.Clicked() {
					a.currentJob = t.ID
					a.rounds = grantOptions[0]
					a.taskDetails = 0
				}
			}).Padding(0, 12, 16).Gap(6).Grow(1).MinHeight(0).Label("任务历史")
		})
		// The header and photo details scroll together, even with a long
		// consent request. Only on-screen job items build thumbnails.
		u.List(c.Key(j.ID), nil, len(j.Items)+1, func(index int) {
			if index == 0 {
				a.taskHeading(c, j)
				return
			}
			a.taskItem(c, j, index-1)
		}).Grow(1).MinWidth(0).Padding(0, 24, 18).Gap(0).Label("任务照片")
	})
}

func (a *Desktop) taskHeading(c *u.Context, j jobs.Job) {
	u.Column(c).Padding(22, 0, 14).Gap(12).Children(func() {
		row(c).Wrap().Children(func() {
			title(c, taskTitle(j)).SingleLine().MinWidth(0)
			label(c, j.State).TextColor(accent)
			spacer(c)
			if tool(c, iconStudio, "在创作空间打开", false).Background(raised).Clicked() {
				a.nav(studio)
			}
		})
		if text := requestTitle(j); text != "" {
			u.Text(c, short(text, 120)).TextColor(secondary).LineHeight(1.5)
		}
		done, delivered, failed := j.Counts()
		counts := []string{fmt.Sprintf("共 %d 张", len(j.Items))}
		if j.Kind == jobs.Edit && !j.DeliveryOnly {
			counts = append(counts, fmt.Sprintf("第 %d 版", a.version(j)))
		}
		if done > delivered {
			counts = append(counts, fmt.Sprintf("完成 %d 张", done))
		}
		if delivered > 0 {
			counts = append(counts, fmt.Sprintf("已交付 %d 张", delivered))
		}
		if failed > 0 {
			counts = append(counts, fmt.Sprintf("失败 %d 张", failed))
		}
		row(c).Wrap().Children(func() {
			label(c, strings.Join(counts, "     ·     "))
			spacer(c)
			if quiet(c, "任务详情", a.taskDetails == j.ID).Clicked() {
				if a.taskDetails == j.ID {
					a.taskDetails = 0
				} else {
					a.taskDetails = j.ID
				}
			}
		})
		if j.State == jobs.Running {
			u.Progress(c, -1).Height(3).Label("进度")
		}
		if j.Stage != "" {
			label(c, j.Stage)
		}
		if j.Reason != "" {
			u.Text(c, j.Reason).TextColor(accent)
		}
		if a.taskDetails == j.ID {
			u.Column(c).Background(panel).Padding(15).Gap(10).Radius(8).Children(func() {
				usage := fmt.Sprintf("%d tokens", j.Tokens)
				if j.UnknownUsage || j.InFlight {
					usage = "用量未知"
				}
				label(c, fmt.Sprintf("%s    ·    %s    ·    %d 次请求    ·    %s", j.Created.Local().Format("2006-01-02 15:04"), j.Session, j.Calls, usage))
				if j.Kind == jobs.Edit {
					if j.Approved {
						label(c, "已采用试色")
					} else if j.Trials == 0 {
						label(c, "跳过试色")
					}
				}
				if j.EngineVersion != "" {
					label(c, "RawTherapee "+j.EngineVersion+"   ·   "+deliveryFormat(j))
				}
				if j.Prompt != requestTitle(j) {
					label(c, j.Prompt).LineHeight(1.5)
				}
				if j.State != jobs.Consent {
					for _, g := range recipients(j) {
						label(c, g.Label()).LineHeight(1.45)
					}
				}
				if j.Parent != 0 && quiet(c, "打开来源任务", false).AlignSelf(u.Start).Clicked() {
					a.currentJob = j.Parent
					a.rounds = grantOptions[0]
				}
			})
		}
		if j.Kind == jobs.Select && j.State == jobs.Done {
			a.selectionLinks(c, j, len(a.choices(j.ID).Final(j)))
		} else {
			a.jobActions(c, j)
		}
	})
	rule(c)
}

func (a *Desktop) taskItem(c *u.Context, j jobs.Job, k int) {
	i := j.Items[k]
	name := fmt.Sprintf("照片 %d", i.ID)
	src := a.taskSources[i.ID]
	if src.path != "" && src.rev == i.Revision {
		name = filepath.Base(src.path)
	}
	if i.Receipt.Path != "" {
		name = filepath.Base(i.Receipt.Path)
	}
	w, _ := c.Size()
	narrow := w < 1230 && a.chat
	row(c.Key(i.ID)).Padding(14, 0).Gap(16).Children(func() {
		if i.Baseline.Path != "" && i.Output.Path != "" && !narrow {
			a.studioThumb(c, candidate(i.Baseline, "本地基准"), 96, 70)
		}
		a.studioThumb(c, a.studioSource(i), 96, 70)
		u.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			u.Text(c, name).Bold().SingleLine().MinWidth(0).Tooltip(name)
			status := i.State
			if j.Kind == jobs.Select && j.State == jobs.Done {
				status = pickLabel(a.choices(j.ID), i)
			}
			if i.Protect || j.Kind == jobs.Select && j.State == jobs.Done && a.choices(j.ID).Ref(i).Protect {
				status += "   ·   保护画幅"
			}
			if i.Reused {
				status += "   ·   复用识别"
			}
			if i.Output.Width > 0 {
				status += "   ·   " + deliverySize(j, i)
			}
			label(c, status).SingleLine().Tooltip(status)
			info := i.Reason
			if info == "" {
				info = i.Review
			}
			if info == "" {
				info = i.Plan.Intent
			}
			if info != "" {
				l := label(c, info).LineHeight(1.45).Tooltip(info)
				if i.State == jobs.Failed {
					l.TextColor(accent)
				} else {
					l.SingleLine()
				}
			}
			if a.taskDetails == j.ID && i.Receipt.Path != "" {
				label(c, i.Receipt.Path).LineHeight(1.5)
			}
		})
		if !narrow {
			switch {
			case i.State == jobs.Delivered && i.Receipt.Path != "":
				if tool(c, iconPhoto, "打开成片", false).Clicked() {
					a.openReceipt(i)
				}
			case i.Baseline.Path != "" && i.Output.Path != "":
				if tool(c, iconCompare, "打开对比", false).Clicked() {
					base := candidate(i.Baseline, "本地基准")
					base.crop = i.Plan.Crop
					a.openPair([]source{base, candidate(i.Output, "候选版")})
					a.viewRefs = []domain.Ref{i.Ref}
				}
			case src.path != "" && src.rev == i.Revision:
				if quiet(c, "查看原图", false).Clicked() {
					a.work(func() error {
						p, err := a.w.Library.Verify(a.ctx, i.ID, i.Revision)
						if err == nil {
							a.post(func() { a.openPair([]source{original(p)}); a.viewRefs = []domain.Ref{i.Ref} })
						}
						return err
					})
				}
			}
		}
		if symbol(c, iconRight, "在创作空间打开 "+name, false).Clicked() {
			a.focusPhoto(i.ID)
			a.nav(studio)
		}
	})
	rule(c)
}
