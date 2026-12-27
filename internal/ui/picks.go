package ui

import (
	"fmt"
	"slices"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

func pickLabel(sheet jobs.Selection, i jobs.Item) string {
	if flag := sheet.Ref(i).Pick; flag != "" {
		return flag
	}
	return i.Rank
}

// Keep a task's decisions separate from the library's temporary multi-selection.
// The edit opened from this list uses exactly the revisions and protections shown.
func (a *Desktop) showRoster(j jobs.Job, final bool) {
	sheet := a.choices(j.ID)
	title := "全部候选"
	refs := j.Refs()
	if final {
		refs = sheet.Final(j)
		title = "入选照片"
	}
	a.browse(cat.Query{IDs: refIDs(refs)})
	a.rosterTitle, a.rosterID = title, j.ID
	a.rosterFinal = final
	a.updateRoster(j, sheet)
}

func (a *Desktop) updateRoster(j jobs.Job, sheet jobs.Selection) {
	a.rosterLabels = make(map[int64]string, len(j.Items))
	a.rosterRefs = make(map[int64]domain.Ref, len(j.Items))
	for _, i := range j.Items {
		a.rosterLabels[i.ID] = pickLabel(sheet, i)
		a.rosterRefs[i.ID] = sheet.Ref(i)
	}
	if !a.rosterFinal {
		return
	}
	updated := refIDs(sheet.Final(j))
	if slices.Equal(updated, a.query.IDs) {
		return
	}
	a.query.IDs = updated
	a.query.Offset = 0
	a.grid.reset()
	a.selection.Clear()
	a.picked = nil
	a.only = false
	a.scopeChoice = ""
	a.queryPending = true
	a.back = nil
	a.reload()
}

func (a *Desktop) actionRefs(ps []cat.Photo) []domain.Ref {
	refs := a.w.Refs(ps)
	if a.rosterID == 0 {
		return refs
	}
	for k, r := range refs {
		if saved, ok := a.rosterRefs[r.ID]; ok {
			// Keep both the task's protection and any stricter library lock.
			saved.Protect = saved.Protect || r.Protect
			refs[k] = saved
		}
	}
	return refs
}
func (a *Desktop) rosterPrompt(prompt string) string {
	if a.rosterID != 0 {
		return a.choices(a.rosterID).Prompt(prompt)
	}
	return prompt
}

func (a *Desktop) selectionActions(c *u.Context, j jobs.Job) {
	sheet := a.choices(j.ID)
	refs := sheet.Final(j)
	if a.noteJob != j.ID {
		a.noteJob = j.ID
		a.noteDraft = sheet.Requirements
		a.showNote = false
	}
	a.selectionLinks(c, j, len(refs))
	if len(refs) > 0 {
		u.TextInput(c, &a.editText).Height(38).Label("试色要求").Placeholder("试色要求（可选）")
	}
	if len(refs) == 0 {
		label(c, "按 P 标为必选，加入试色名单。")
	} else if a.missingRole(jobs.Edit) != "" {
		label(c, "下一步先连接修图模型，照片不会自动发送。").LineHeight(1.5)
	}
	if primary(c, iconStudio, fmt.Sprintf("按最终名单试色 · %d 张", len(refs))).Disabled(len(refs) == 0 || a.submitting).Clicked() {
		a.propose(jobs.Edit, sheet.Prompt(a.editText), refs, j.ID)
	}
	row(c).Gap(6).Children(func() {
		if j.LocalOnly {
			if quiet(c, "AI 组内比较", false).Disabled(a.submitting).Tooltip("只比较尚未排除的照片，发送前需确认").Clicked() {
				scope := make([]domain.Ref, 0, len(j.Items))
				for _, i := range j.Items {
					if r := sheet.Ref(i); r.Pick != "排除" {
						scope = append(scope, r)
					}
				}
				a.propose(jobs.Select, "", scope, j.ID)
			}
		}
		if quiet(c, "保留要求", a.showNote || sheet.Requirements != "").Clicked() {
			a.showNote = !a.showNote
			a.noteDraft = sheet.Requirements
		}
	})
	if sheet.Requirements != "" {
		label(c, "保留要求  ·  "+sheet.Requirements).LineHeight(1.55)
	}
	if a.showNote {
		input := u.TextInput(c, &a.noteDraft).AutoFocus().Placeholder("例如，保留构图和远处的行人")
		row(c).Children(func() {
			if quiet(c, "取消", false).Clicked() {
				a.showNote = false
			}
			if u.Button(c, "保存保留要求").Clicked() || input.Submitted() {
				if a.decide(j.ID, j.Items[0].ID, "保留要求", a.noteDraft) {
					a.showNote = false
				}
			}
		})
	}
}

func (a *Desktop) pickPanel(c *u.Context, j jobs.Job, k int) {
	i := j.Items[k]
	sheet := a.choices(j.ID)
	r := sheet.Ref(i)
	row(c).Children(func() {
		title(c, taskTitle(j)).FontSize(17)
		spacer(c)
		label(c, pickLabel(sheet, i)).TextColor(accent)
	})
	if r.Pick == "必选" {
		for n := len(sheet.History) - 1; n >= 0; n-- {
			d := sheet.History[n]
			if d.Photo == i.ID && d.Action == "替换本组首选" && len(d.Replaced) > 0 {
				label(c, fmt.Sprintf("已替换同组 %d 张首选", len(d.Replaced)))
				break
			}
		}
	}
	if i.Reason != "" {
		u.Text(c, i.Reason).FontSize(13).TextColor(secondary).LineHeight(1.6)
	}
	row(c).Gap(8).Children(func() {
		for _, pick := range []struct {
			name, key string
			icon      *u.SVG
		}{{"必选", "P", iconFlag}, {"排除", "X", iconClose}} {
			btn := flatButton(c, pick.name, r.Pick == pick.name).Height(40).MinWidth(0).Grow(1)
			if r.Pick != pick.name && !btn.Hovered() {
				btn.Background(raised)
			}
			btn.Children(func() { u.Icon(c, pick.icon).FontSize(16); u.Text(c, pick.name); label(c, pick.key) })
			if btn.Clicked() {
				a.quickPick(j, k, pick.name)
			}
		}
	})
	row(c).Gap(6).Children(func() {
		u.Checkbox(c, &a.autoNext, "自动前进")
		spacer(c)
		canUndo := len(sheet.History) > 0 && sheet.History[len(sheet.History)-1].Previous != nil
		if tool(c, iconUndo, "撤销选片", false).Tooltip("撤销选片   Ctrl + Z").Disabled(!canUndo).Clicked() {
			a.quickPick(j, k, "撤销选片")
		}
	})
	row(c).Gap(2).Children(func() {
		name := "保护画幅"
		if r.Protect {
			name = "解除保护"
		}
		if quiet(c, name, r.Protect).Disabled(i.Protect || domain.Protected(sheet.Requirements)).Clicked() {
			a.decide(j.ID, i.ID, name, "")
		}
		if quiet(c, "恢复推荐", false).Disabled(sheet.Picks[i.ID] == "").Clicked() {
			a.quickPick(j, k, "恢复推荐")
		}
	})
	var otherFrames []int
	group := j.GroupKey(k)
	canReplace := false
	for n, other := range j.Items {
		if n != k && j.GroupKey(n) == group {
			otherFrames = append(otherFrames, n)
			flag := sheet.Ref(other).Pick
			if flag == "必选" || flag == "" && other.Rank == "首选" {
				canReplace = true
			}
		}
	}
	if len(otherFrames) > 0 {
		if a.groupFocus != i.ID {
			a.groupFocus = i.ID
			a.groupStart = 0
		}
		a.groupStart = max(0, min(a.groupStart, len(otherFrames)-3))
		rule(c)
		row(c).Gap(4).Children(func() {
			label(c, fmt.Sprintf("同组 %d 张  ·  点击对比", len(otherFrames)+1)).Tooltip(i.Group)
			spacer(c)
			if canReplace && quiet(c, "替换本组首选", false).Height(28).Clicked() {
				a.quickPick(j, k, "替换本组首选")
			}
		})
		row(c).Gap(4).Children(func() {
			if len(otherFrames) > 3 && symbol(c, iconLeft, "上一组对比", false).Width(22).Disabled(a.groupStart == 0).Clicked() {
				a.groupStart = max(0, a.groupStart-3)
			}
			for _, n := range otherFrames[a.groupStart:min(a.groupStart+3, len(otherFrames))] {
				other := j.Items[n]
				name := fmt.Sprintf("对比第 %d 张 · %s", n+1, pickLabel(sheet, other))
				button := u.ButtonBase(c.Key(n)).Column().Gap(1).Width(70).Height(62).Radius(5).Label(name).Tooltip(name)
				if button.Hovered() {
					button.Background(raised)
				}
				button.Children(func() {
					a.studioThumb(c, a.studioSource(other), 64, 42)
					label(c, fmt.Sprintf("%02d", n+1)).FontSize(11)
				})
				if button.Clicked() {
					a.openPair([]source{a.studioSource(i), a.studioSource(other)})
					a.viewRefs = []domain.Ref{r, sheet.Ref(other)}
				}
			}
			if len(otherFrames) > 3 && symbol(c, iconRight, "下一组对比", false).Width(22).Disabled(a.groupStart+3 >= len(otherFrames)).Clicked() {
				a.groupStart = min(len(otherFrames)-3, a.groupStart+3)
			}
		})
	}
	rule(c)
	a.selectionActions(c, j)
}

func (a *Desktop) selectionLinks(c *u.Context, j jobs.Job, count int) {
	row(c).Gap(6).Children(func() {
		if tool(c, iconPicked, fmt.Sprintf("查看入选 %d 张", count), count > 0).Disabled(count == 0).Clicked() {
			a.showRoster(j, true)
		}
		if quiet(c, fmt.Sprintf("全部 %d 张", len(j.Items)), false).Clicked() {
			a.showRoster(j, false)
		}
	})
}
