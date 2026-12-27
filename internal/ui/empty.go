package ui

import (
	"autophoto/internal/app/jobs"
	"fmt"
	u "github.com/egoist/mygo/ui"
)

// Do not send the user back through the library just to start a first job.
func (a *Desktop) emptyWorkspace(c *u.Context) {
	u.Column(c).Grow(1).Center().Gap(16).Children(func() {
		if a.page == studio && len(a.photos) > 0 && !a.queryPending {
			ps := a.scope()
			if len(ps) > 0 {
				row(c).Gap(8).Children(func() {
					for _, p := range ps[:min(3, len(ps))] {
						a.studioThumb(c, original(p), 164, 122)
					}
				})
				title(c, "开始创作")
				label(c, fmt.Sprintf("已选定 %d 张照片，可以先在本机挑片，也可以直接修图。", len(ps)))
				row(c).Children(func() {
					if primary(c, iconPicked, jobs.LocalSelect).Disabled(a.submitting).Clicked() {
						a.propose(jobs.LocalSelect, "", a.actionRefs(ps), 0)
					}
					if tool(c, iconStudio, "修图", false).Background(raised).Clicked() {
						a.closeChat()
						a.nav(gallery)
						a.details, a.editing = false, true
					}
				})
				if quiet(c, "重新选图", false).Clicked() {
					a.nav(gallery)
				}
				return
			}
		}
		if a.page == studio {
			u.Icon(c, iconPhoto).FontSize(36).TextColor(muted)
			title(c, "从一张照片开始")
			label(c, "打开照片，挑选喜欢的画面或创建修图方案。")
		} else {
			u.Icon(c, iconTasks).FontSize(34).TextColor(muted)
			title(c, "还没有任务")
			label(c, "在照片库开始初筛或修图后，可在这里查看进度和成片。")
		}
		if primary(c, iconLibrary, "前往照片库").Clicked() {
			a.nav(gallery)
		}
	})
}
