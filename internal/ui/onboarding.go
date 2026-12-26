package ui

import (
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"fmt"
	u "github.com/egoist/mygo/ui"
	"math"
	"strconv"
	"strings"
)

func (a *Desktop) firstUse(c *u.Context) {
	u.Scroll(c).Grow(1).Padding(32, 46).Gap(16).Children(func() {
		title(c, "第一次试色")
		label(c, "先在本机挑一张照片。只有你在作品中授权后，才会向模型发送照片预览。")
		row(c).Wrap().Children(func() {
			if u.Button(c, "1   选择照片目录").Clicked() {
				a.choose("选择照片目录", true, a.importDir)
			}
			label(c, fmt.Sprintf("当前目录 %d 张", a.matched))
		})
		row(c).Wrap().Children(func() {
			if u.Button(c, "2   检测显影器").Clicked() {
				a.engineReport = "正在检测…"
				a.work(func() error {
					e, err := a.w.Engine(a.ctx)
					a.post(func() {
						a.engineReport = "RawTherapee " + e.Version
						if err != nil {
							a.engineReport = "未就绪，请在设置中指定程序或安装引擎"
						}
					})
					return nil
				})
			}
			label(c, a.engineReport)
		})
		row(c).Wrap().Children(func() {
			if u.Button(c, "3   配置模型连接").Clicked() {
				a.nav(settings)
			}
			label(c, "按文字工具和视觉测试结果推荐角色")
		})
		for _, v := range a.connections {
			var rs []string
			if v.Capabilities.Tools {
				rs = append(rs, roleNames[0])
			}
			if v.Capabilities.Vision {
				rs = append(rs, roleNames[1:]...)
			}
			label(c, v.Name+" · "+strings.Join(rs, "、"))
		}
		if len(a.photos) > 0 {
			label(c, "4   选择试色照片")
			row(c).Wrap().Children(func() {
				for k, p := range a.photos[:min(5, len(a.photos))] {
					if quiet(c, short(p.Name, 18), a.pos == k).Clicked() {
						a.pos = k
					}
				}
			})
			if p := a.current(); p.ID != 0 {
				a.studioThumb(c, original(p), 220, 138)
				if u.PrimaryButton(c, "为此图创建试色").Clicked() {
					a.propose(jobs.Edit, "自然还原，保留构图", a.w.Refs(a.photos[a.pos:a.pos+1]), 0)
				}
			}
		}
		if u.Button(c, "进入照片库").Clicked() {
			a.wizard = false
			a.prefs.Guided = true
			a.setPrefs()
		}
	})
}
func (a *Desktop) styleSettings(c *u.Context) {
	u.Text(c, "个人风格与交付").Bold().FontSize(16)
	row(c).Wrap().Children(func() {
		a.styleFields(c)
		u.Checkbox(c, &a.style.Learn, "在本地记录采用和拒绝")
	})
	u.TextInput(c, &a.style.Notes).Placeholder("偏好，例如保留暗部氛围，肤色自然")
	label(c, "偏好及启用的反馈摘要会随修图要求发送。清除偏好保留已有作品和记录。")
	if s := a.style.Summary(); s != "" {
		label(c, s)
	}
	row(c).Wrap().Children(func() {
		if u.Button(c, "保存为默认").Clicked() {
			a.prefs.Profile = a.style
			a.setPrefs()
		}
		if u.Button(c, "清除偏好与反馈").Clicked() {
			a.ask("清除本地风格偏好和反馈？已生成的作品记录保持不变。", func() {
				a.style = app.StyleProfile{Style: app.Styles[0], Strength: app.Strengths[1], Delivery: app.DeliveryPresets[0]}
				a.prefs.Profile = a.style
				a.setPrefs()
			})
		}
		if u.Button(c, "重新打开向导").Clicked() {
			a.wizard = true
			a.nav(gallery)
		}
	})
}
func money(s string) (int64, error) {
	x, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || x > 1e8 || math.Abs(math.Round(x*1e4)-x*1e4) > 0.0001 {
		return 0, fmt.Errorf("请填入有效的非负金额，最多四位小数")
	}
	return int64(math.Round(x * 1e4)), nil
}
func (a *Desktop) budgetSettings(c *u.Context) {
	v := a.w.Client.Meter.Snapshot()
	u.Text(c, "调用与预算").Bold().FontSize(16)
	label(c, fmt.Sprintf("累计 %d 次 · 失败 %d · 在途 %d · 已知 %d tokens · 用量未知 %d · 未定价 %d", v.Calls, v.Failed, v.Pending, v.Tokens, v.UnknownUsage, v.Unpriced))
	label(c, fmt.Sprintf("估算 ¥%.4f · 含连接测试、重试和失败。按请求时的统一估价预扣，实际以服务商账单为准。", float64(v.Spent)/1e4))
	row(c).Wrap().Children(func() {
		label(c, "估价 ¥ / 次")
		u.TextInput(c, &a.price).Width(100)
		label(c, "工作区累计上限 ¥（0 不限）")
		u.TextInput(c, &a.limit).Width(100)
		if u.Button(c, "保存预算").Clicked() {
			price, err := money(a.price)
			if err == nil {
				var limit int64
				limit, err = money(a.limit)
				if err == nil {
					err = a.w.Client.Meter.Configure(price, limit)
				}
			}
			if err != nil {
				a.notice = err.Error()
			} else {
				a.notice = "已保存预算，历史估算不变"
			}
		}
	})
}
