package ui

import (
	"autophoto/internal/app"
	_ "embed"
	"fmt"
	u "github.com/egoist/mygo/ui"
	"math"
	"strconv"
	"strings"
)

//go:embed welcome.svg
var welcomeArt []byte
var landscape = u.MustParseSVG(welcomeArt)

func (a *Desktop) importStart(c *u.Context, first bool) {
	u.Column(c).Grow(1).Center().Gap(14).Children(func() {
		if first {
			u.Image(c, landscape).Size(348, 179).MarginBottom(12)
			title(c, "从一组照片开始").FontSize(26)
		} else {
			u.Image(c, landscape).Size(264, 136).MarginBottom(6)
			title(c, "把照片拖到这里").FontSize(22)
		}
		u.Text(c, "支持拖入文件夹、ARW、DNG 和 JPEG。原片留在原处。").TextColor(secondary).FontSize(14)
		row(c).Gap(12).MarginTop(12).Children(func() {
			if primary(c, iconFolder, "选择照片目录").Height(42).PaddingX(21).Disabled(a.importing).Tooltip("加入照片目录   Ctrl + Shift + O").Clicked() {
				a.choose("选择照片目录", true, a.importDir)
			}
			if tool(c, iconPhoto, "打开照片", false).Height(42).PaddingX(21).Background(raised).Border(1, line).Disabled(a.importing).Tooltip("打开指定照片   Ctrl + O").Clicked() {
				a.choosePhotos()
			}
		})
		if a.importing {
			label(c, "正在打开照片…")
			return
		}
		row(c).Gap(10).Children(func() {
			u.Checkbox(c, &a.recursive, "包含子目录")
			if first {
				divider(c)
				if quiet(c, "进入照片库", false).Clicked() {
					a.wizard = false
					a.prefs.Guided = true
					if a.setPrefs() {
						a.notice = ""
					}
				}
			}
		})
		label(c, "浏览和初筛在本机完成，无需连接模型。").MarginTop(12)
	})
}

func labeledSelect(c *u.Context, name string, value *string, choices []string) {
	u.Column(c).Gap(8).Grow(1).MinWidth(0).Basis(0).Children(func() {
		label(c, name).FontSize(13)
		u.Select(c, value, choices).Label(name).MinWidth(0)
	})
}
func (a *Desktop) styleSettings(c *u.Context) {
	f := &a.config
	label(c, "保存后，新建修图方案时会默认使用这些偏好。")
	row(c).Gap(16).Children(func() {
		labeledSelect(c, "风格", &f.profile.Style, app.Styles)
		labeledSelect(c, "强度", &f.profile.Strength, app.Strengths)
		labeledSelect(c, "复审方式", &f.defaultReview, reviews)
		labeledSelect(c, "交付尺寸", &f.profile.Delivery, app.DeliveryPresets)
	})
	rule(c)
	u.Text(c, "个人偏好").Bold()
	u.TextInput(c, &f.profile.Notes).Label("个人偏好").Height(38).Placeholder("例如，保留暗部氛围，肤色自然")
	u.Checkbox(c, &f.profile.Learn, "在本地记录采用和拒绝")
	label(c, "偏好及启用的反馈摘要会随修图要求发送。清除偏好保留已有作品和记录。")
	if s := f.profile.Summary(); s != "" {
		label(c, s)
	}
	row(c).Children(func() {
		if primary(c, iconCheck, "保存为默认").Clicked() {
			a.prefs.Profile = f.profile
			a.prefs.ManualReview = f.defaultReview == reviews[1]
			if a.setPrefs() {
				a.style = f.profile
				a.review = f.defaultReview
			}
		}
		if quiet(c, "清除偏好与反馈", false).Clicked() {
			a.askFor("清除偏好与反馈", "确定清除本地风格偏好和反馈？已生成的作品和记录会保留。", func() {
				a.prefs.Profile = app.StyleProfile{Style: app.Styles[0], Strength: app.Strengths[1], Delivery: app.DeliveryPresets[0]}
				a.prefs.ManualReview = false
				if a.setPrefs() {
					f.profile, a.style = a.prefs.Profile, a.prefs.Profile
					a.review, f.defaultReview = reviews[0], reviews[0]
				}
			})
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

	u.Text(c, fmt.Sprintf("共 %d 次请求，已知用量 %d tokens", v.Calls, v.Tokens)).Bold()
	label(c, fmt.Sprintf("失败 %d 次    ·    进行中 %d 次    ·    用量未知 %d 次", v.Failed, v.Pending, v.UnknownUsage))
	if v.Unpriced > 0 {
		u.Text(c, fmt.Sprintf("已定价部分约 ¥%.4f，另有 %d 次未定价。", float64(v.Spent)/1e4, v.Unpriced)).TextColor(accent)
	} else {
		u.Text(c, fmt.Sprintf("累计估算 ¥%.4f", float64(v.Spent)/1e4))
	}
	rule(c)
	u.Text(c, "本地预算").Bold()
	row(c).Gap(18).Children(func() {
		field(c, "每次请求估价（元）", &a.price, "0 表示未定价", false)
		field(c, "累计上限（元）", &a.limit, "0 表示不限", false)
	})
	label(c, "上限为 0 时不限制。估算包含连接测试、重试和失败，按请求时的统一估价预扣。实际费用以服务商账单为准。").LineHeight(1.55)
	row(c).Children(func() {
		if primary(c, iconCheck, "保存预算").Clicked() {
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
				a.flash("已保存预算，历史估算不变")
			}
		}
	})
}
