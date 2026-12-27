package ui

import (
	"fmt"
	"strings"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

// Use the short, human-authored request in lists. The full text, including
// preferences, preservation and reference statistics, stays inspectable.
func requestTitle(j jobs.Job) string {
	if _, s, ok := strings.Cut(j.Prompt, "本次要求优先，始终遵守保护要求："); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return j.Prompt
}

func recipients(j jobs.Job) []domain.Grant {
	var out []domain.Grant
	for _, role := range []string{jobs.Vision, jobs.Planner, jobs.Reviewer} {
		g, ok := j.Grants[role]
		if !ok {
			continue
		}
		if n := len(out); n > 0 {
			prev := &out[n-1]
			if prev.Connection == g.Connection && prev.URL == g.URL && prev.Model == g.Model && prev.Version == g.Version && prev.Protocol == g.Protocol {
				prev.Purpose += "、" + g.Purpose
				prev.Preview += "\n" + g.Preview
				continue
			}
		}
		out = append(out, g)
	}
	return out
}
func (a *Desktop) consent(c *u.Context, j jobs.Job, send int) {
	for _, g := range recipients(j) {
		u.Column(c).Gap(4).Children(func() {
			u.Text(c, g.Purpose).FontSize(13).TextColor(muted)
			u.Text(c, g.Model).Bold()
			label(c, g.URL).TextColor(secondary)
			if a.showRequest == j.ID {
				label(c, g.Preview).LineHeight(1.5)
			}
		})
	}
	if a.showRequest == j.ID {
		label(c, j.Prompt).LineHeight(1.55)
	} else if a.page == studio && j.Prompt != "" {
		u.Text(c, short(requestTitle(j), 90)).FontSize(13).TextColor(secondary).LineHeight(1.55)
	}
	row(c).Gap(4).Wrap().Children(func() {
		if quiet(c, "发送详情", a.showRequest == j.ID).Clicked() {
			if a.showRequest == j.ID {
				a.showRequest = 0
			} else {
				a.showRequest = j.ID
			}
		}
		if quiet(c, fmt.Sprintf("核对名单 %d 张", len(j.Items)), false).Clicked() {
			a.browse(cat.Query{IDs: refIDs(j.Refs())})
		}
	})
	rule(c)
	u.Text(c, fmt.Sprintf("发送 %d 张照片的预览和任务文字", send)).Bold()
	label(c, "只发送去除元数据的 JPEG 预览，长边最多 1280 像素。人脸、地标和文字仍可辨认，服务商可能留存。").LineHeight(1.55)
	if j.Kind == jobs.Select {
		label(c, "先在本机比较相似度。长连拍会分段比较，同组首选可能再次发送复选。")
	}
	if j.Kind == jobs.Edit {
		if j.ReviewMode == jobs.ReviewManual {
			label(c, "由你复核，仅向规划模型发送预览。")
		}
		if j.Trials > 0 {
			label(c, fmt.Sprintf("先试色 %d 张，采用后再继续。", j.Trials)).TextColor(secondary)
		} else {
			label(c, "跳过试色，直接显影和复审。").TextColor(accent)
		}
		if j.Parent != 0 || j.Representative != nil || len(j.Items) > 1 {
			label(c, "修订或组照可能附带已选版本、代表图的预览和参数。").LineHeight(1.55)
		}
	}
	a.grant(c, j)
	row(c).Gap(10).Wrap().Children(func() {
		if primary(c, iconCheck, "授权并开始").Clicked() {
			if j.InFlight {
				a.askFor("重新授权", "上次请求结果未知，重新授权可能重复计费。", func() { a.authorize(j) })
			} else {
				a.authorize(j)
			}
		}
		if quiet(c, "拒绝", false).Clicked() {
			a.stop(j, "取消")
		}
	})
	if len(j.Grants) > 0 && quiet(c, "更新角色授权", false).AlignSelf(u.Start).Clicked() {
		a.work(func() error { return a.w.Jobs.Rebind(a.ctx, j.ID) })
	}
}
