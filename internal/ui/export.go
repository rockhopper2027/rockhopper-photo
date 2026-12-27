package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

// A directory change invalidates the old check immediately. The final click
// passes the exact job snapshot and directory that were checked.
type exportSheet struct {
	job                             jobs.Job
	path, checked, summary, problem string
	cancel                          context.CancelFunc
	serial                          int
}

func deliveryFormat(j jobs.Job) string {
	if j.Delivery.MaxEdge > 0 {
		return fmt.Sprintf("JPEG %d   ·   长边 ≤ %d px   ·   sRGB", j.Delivery.JPEGQuality, j.Delivery.MaxEdge)
	}
	return "JPEG   ·   原尺寸   ·   sRGB"
}

func deliverySize(j jobs.Job, i jobs.Item) string {
	w, h := j.Delivery.Dimensions(i.Output.Width, i.Output.Height)
	return fmt.Sprintf("%d × %d", w, h)
}

func (a *Desktop) export(j jobs.Job) {
	path := j.Destination
	if path == "" {
		path = a.prefs.Destination
	}
	a.sheet = &exportSheet{job: j, path: path}
	if path != "" {
		a.checkExport(a.sheet)
	}
}
func (a *Desktop) checkExport(s *exportSheet) {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.serial++
	s.checked, s.problem, s.summary = "", "", ""
	if s.path == "" {
		return
	}
	if !filepath.IsAbs(s.path) {
		s.problem = "请填写本机目录的完整路径"
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	s.cancel = cancel
	path, serial, j := s.path, s.serial, s.job
	a.work(func() error {
		defer cancel()
		desc, err := a.w.Preflight(ctx, j, path)
		a.post(func() {
			if a.sheet != s || s.serial != serial {
				return
			}
			s.cancel = nil
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.checked, s.summary = path, desc
		})
		return nil
	})
}

func (a *Desktop) exportDialog(c *u.Context) {
	s := a.sheet
	j := s.job
	open := true
	dialog(c, &open, fmt.Sprintf("导出 %d 张照片", publishCount(j)), func() {
		label(c, deliveryFormat(j)).FontSize(14)
		if review := j.Grants[jobs.Reviewer].Model; review != "" {
			label(c, "复审模型   "+review).SingleLine().Tooltip(review)
		}
		rule(c)
		u.Text(c, "交付目录").Bold()
		row(c).Children(func() {
			if j.Destination != "" {
				label(c, s.path).Grow(1)
				return
			}
			field := u.TextInput(c, &s.path).Label("导出路径").Placeholder("选择文件夹或输入完整路径").Grow(1).MinWidth(0).Height(36)
			if field.Changed() || field.Submitted() {
				a.checkExport(s)
			}
			if tool(c, iconFolder, "选择目录", false).Background(raised).Height(36).Clicked() {
				a.choose("选择交付目录", true, func(path string) {
					if a.sheet == s {
						s.path = path
						a.checkExport(s)
					}
				})
			}
		})
		switch {
		case s.problem != "":
			u.Text(c, s.problem).TextColor(accent).FontSize(13)
		case s.cancel != nil:
			label(c, "正在检查空间和重名文件…")
		case s.summary != "":
			u.Column(c).Gap(8).Padding(13).Radius(8).Background(raised).Children(func() {
				for _, part := range strings.Split(s.summary, "\n") {
					u.Text(c, part).FontSize(13).SingleLine().Tooltip(part)
				}
			})
		}
		label(c, "只导出已复核和采用的版本。遇到重名会保留已有文件。").LineHeight(1.5)
		row(c).MarginTop(6).Children(func() {
			spacer(c)
			if u.Button(c, "取消").Width(80).Clicked() {
				open = false
			}
			if primary(c, iconExport, "确认导出").Disabled(s.path == "" || s.checked != s.path || s.summary == "").Clicked() {
				a.wipe, a.compareVersion = false, 0
				a.run(j, "导出", s.checked, 0)
				open = false
			}
		})
	})
	if !open {
		if s.cancel != nil {
			s.cancel()
		}
		a.sheet = nil
	}
}
