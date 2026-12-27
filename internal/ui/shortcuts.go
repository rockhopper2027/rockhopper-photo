package ui

import u "github.com/egoist/mygo/ui"

var iconHelp = glyph("M21 12A9 9 0 1 1 3 12A9 9 0 1 1 21 12M9.5 9A2.5 2.5 0 1 1 13.5 11Q12 12 12 13.5M12 16.5V17")

func (a *Desktop) shortcutDialog(c *u.Context) {
	dialog(c, &a.helpOpen, "键盘快捷键", func() {
		u.Column(c).Gap(2).Children(func() {
			for _, entry := range [][2]string{
				{"打开照片 / 加入目录", "Ctrl + O   /   Ctrl + Shift + O"},
				{"搜索照片 / 创作对话", "Ctrl + F   /   Ctrl + K"},
				{"选择本页 / 所有结果", "Ctrl + A   /   Ctrl + Shift + A"},
				{"查看照片", "Enter   /   空格"},
				{"翻片", "←   →"},
				{"切换选择（图库 / 大图）", "Ctrl + 空格   /   空格"},
				{"修图（大图只修当前照片）", "E"},
				{"必选 / 排除", "P   /   X"},
				{"评分 / 清除评分", "1 – 5   /   0"},
				{"撤销", "Ctrl + Z"},
				{"适应窗口 / 100%", "Z"},
				{"沉浸查看 / 摄影信息", "F   /   I"},
				{"按住查看基准版", "B"},
				{"分割对比 / 双图对比", "C"},
				{"关闭当前面板或返回", "Esc"},
			} {
				row(c).Height(24).Children(func() {
					u.Text(c, entry[0]).FontSize(13).TextColor(secondary)
					spacer(c)
					label(c, entry[1]).TextColor(ink)
				})
			}
		})
		rule(c)
		row(c).Children(func() {
			label(c, "按 F1 查看快捷键")
			spacer(c)
			if u.Button(c, "关闭").Width(76).Clicked() {
				a.helpOpen = false
			}
		})
	})
}
