package ui

import (
	"runtime/debug"
	"strings"
	"time"

	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

func (a *Desktop) View(c *u.Context) {
	c.SetTheme(a.theme)
	a.frame++
	w, _ := c.Size()
	a.narrow = w < 1200
	a.typing = c.FocusTakesText()
	if a.confirm == "" && a.albumForm == "" && a.sheet == nil && !a.helpOpen && !a.filters {
		a.shortcuts(c)
	}
	if a.focus {
		a.chat = true
		a.immersive = false
		a.viewerEdit = false
	}
	if a.notice != "" && a.notice == a.briefNotice {
		if left := time.Until(a.noticeUntil); left > 0 {
			c.After(left)
		} else {
			a.notice, a.briefNotice = "", ""
		}
	}
	root := u.Column(c).Fill().Background(bg)
	if a.page == gallery && a.confirm == "" && a.albumForm == "" && a.sheet == nil && !a.helpOpen && !a.filters {
		if paths := root.DroppedFiles(); len(paths) > 0 && !a.importing {
			a.dropPhotos(paths)
		}
		if root.FileDragOver() {
			root.Border(2, accent)
		}
	}
	root.Children(func() {
		if !a.immersive && a.page != viewer {
			a.topBar(c)
			rule(c)
		}
		u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Children(func() {
			u.Column(c.Key(a.page)).Grow(1).MinWidth(0).Clip().Children(func() {
				switch a.page {
				case viewer:
					a.viewPhoto(c)
				case settings:
					a.settings(c)
				case tasks:
					a.taskPage(c)
				case studio:
					a.studioPage(c)
				default:
					if a.wizard {
						a.importStart(c, true)
					} else {
						a.library(c)
					}
				}
			})
			if a.chat && !a.immersive && a.page != settings && !a.wizard {
				a.chatPanel(c)
			}
		})
		if !a.immersive && a.notice != "" {
			if a.notice != a.briefNotice {
				a.noticeBar(c)
			} else if a.page != gallery || a.wizard || len(a.photos) == 0 {
				row(c).Absolute().Left(0).Right(0).Bottom(66).Justify(u.Center).Children(func() {
					row(c).Padding(10, 16).Radius(9).Background(raised).Border(1, line).MaxWidth(min(w-80, 580)).Children(func() {
						u.Icon(c, iconCheck).FontSize(16).TextColor(accent)
						u.Text(c, a.notice).FontSize(13).MinWidth(0).LineHeight(1.5)
					})
				})
			}
		}
	})
	if a.helpOpen {
		a.shortcutDialog(c)
	}
	if a.sheet != nil {
		a.exportDialog(c)
	}
	if a.albumForm != "" {
		a.albumDialog(c)
	}
	if a.confirm != "" {
		open := true
		dialog(c, &open, a.modalTitle, func() {
			u.Scroll(c).MaxHeight(330).Shrink(1).Children(func() {
				u.Text(c, a.confirm).TextColor(secondary).LineHeight(1.55)
			})
			row(c).MarginTop(8).Children(func() {
				spacer(c)
				if u.Button(c, "取消").Width(88).Clicked() {
					open = false
				}
				if primary(c, nil, "确认").Width(88).Clicked() && a.accept != nil {
					fn := a.accept
					a.accept, a.confirm = nil, ""
					fn()
				}
			})
		})
		if !open {
			a.accept, a.confirm = nil, ""
		}
	}
	a.trim()
	if a.win != nil {
		if a.tidy == nil {
			a.tidy = time.AfterFunc(3*time.Second, debug.FreeOSMemory)
		} else {
			a.tidy.Reset(3 * time.Second)
		}
	}
}

func dialog(c *u.Context, open *bool, name string, body func()) {
	u.DialogBase(c, open, func(shade, box u.Element) {
		shade.Background(u.RGBA(0, 0, 0, .56))
		box.Width(472).MaxHeight(550).Background(panel).Border(1, line).Padding(24).Radius(14).Gap(16).Label(name)
		title(c, name).FontSize(18)
		body()
	})
}

func (a *Desktop) shortcuts(c *u.Context) {
	if c.Shortcut(0, u.KeyF1) {
		a.helpOpen = true
		return
	}
	if c.Shortcut(u.Ctrl, u.KeyK) && !a.wizard && a.page != settings {
		a.focus = true
	}
	if c.Shortcut(u.Ctrl, u.KeyO) && !a.importing {
		a.choosePhotos()
	}
	if c.Shortcut(u.Ctrl|u.Shift, u.KeyO) && !a.importing {
		a.choose("选择照片目录", true, a.importDir)
	}
	if c.Shortcut(u.Ctrl, u.KeyComma) {
		a.nav(settings)
	}
	if !c.Shortcut(0, u.KeyEscape) {
		return
	}
	switch {
	case a.immersive:
		a.immersive = false
	case a.page == settings && a.returnPage != "":
		a.returnFromSettings()
	case a.chat && a.page != settings:
		a.closeChat()
	case a.page == viewer && a.viewerEdit:
		a.viewerEdit = false
	case a.page == viewer && a.showCamera:
		a.showCamera = false
	case a.page == viewer:
		a.nav(a.previous)
	case a.page == gallery && !a.only && a.searchFocused && (a.words != "" || len(a.query.Terms) > 0 || a.query.Text != ""):
		a.clearSearch()
	case a.page == gallery && a.editing:
		a.editing = false
	case a.page == gallery && a.details:
		a.details = false
	case a.page == gallery && a.only:
		a.toggleOnly()
	case a.page == gallery && a.matchStyle != nil:
		a.returnToReference()
	case a.page == gallery && a.selection.Len() > 0:
		a.clearSelection()
	case a.page == gallery && (a.words != "" || len(a.query.Terms) > 0 || a.query.Text != ""):
		a.clearSearch()
	case a.page == studio || a.page == tasks:
		a.nav(gallery)
	default:
		a.notice = ""
	}
}

func (a *Desktop) topBar(c *u.Context) {
	row(c).Height(56).PaddingX(22).Gap(6).Background(panel).Children(func() {
		row(c).Gap(10).Width(184).Children(func() {
			u.Image(c, mark).Size(26, 26)
			u.Text(c, "Auto Photo").FontSize(17).Bold()
		})
		if !a.wizard || a.page != gallery {
			for _, p := range []struct {
				name string
				icon *u.SVG
			}{{gallery, iconLibrary}, {studio, iconStudio}, {tasks, iconTasks}} {
				active := a.page == p.name
				btn := tool(c.Key(p.name), p.icon, p.name, false).Height(36).PaddingX(14)
				if active {
					btn.TextColor(accent).Children(func() {
						u.Box(c).Absolute().Left(12).Right(12).Bottom(-10).Height(2).Background(accent)
					})
				}
				if btn.Clicked() && !active {
					a.nav(p.name)
				}
			}
		}
		spacer(c)
		if !a.narrow && a.page != studio && len(a.jobs) > 0 && a.jobs[0].State == jobs.Running {
			label(c, short(a.jobs[0].Stage, 18)).SingleLine().MinWidth(0)
		}
		if !a.wizard && a.page != settings {
			a.chatButton(c)
			divider(c)
		}
		if !a.wizard && symbol(c, iconHelp, "键盘快捷键", false).Tooltip("键盘快捷键   F1").Clicked() {
			a.helpOpen = true
		}
		if symbol(c, iconSettings, "设置", a.page == settings).Tooltip("设置   Ctrl + ,").Clicked() {
			a.nav(settings)
		}
		if !a.wizard && a.page == gallery && !a.emptyLibrary() {
			row(c).Gap(0).MarginStart(8).Background(raised).Radius(7).Border(1, line).Disabled(a.importing).Children(func() {
				if tool(c, iconAdd, "加入目录", false).Tooltip("加入照片目录   Ctrl + Shift + O").Clicked() {
					a.choose("选择照片目录", true, a.importDir)
				}
				u.Box(c).Width(1).Height(16).Background(line)
				symbol(c, iconDown, "更多导入方式", false).Width(30).PopoverMenuButton(func(m *u.Menu) {
					if m.Item("打开照片").Chosen() {
						a.choosePhotos()
					}
					if m.Item("包含子目录").Checked(a.recursive).Chosen() {
						a.recursive = !a.recursive
					}
				})
			})
		}
	})
}

func (a *Desktop) chatButton(c *u.Context) {
	btn := flatButton(c, "对话", a.chat).Tooltip("创作对话   Ctrl + K").KeyShortcuts(u.Ctrl, u.KeyK)
	btn.Children(func() {
		u.Icon(c, iconChat).FontSize(17)
		u.Text(c, "对话")
		label(c, "Ctrl K").FontSize(11).Padding(2, 5).Radius(4).Border(1, line)
	})
	if btn.Clicked() {
		if a.chat {
			a.closeChat()
		} else {
			a.viewerEdit = false
			a.chat = true
			a.focus = true
		}
	}
}
func (a *Desktop) closeChat() {
	a.chat, a.typing, a.focus = false, false, false
	a.scopeChoice = ""
}

func (a *Desktop) noticeBar(c *u.Context) {
	row(c).Padding(6, 20).Background(raised).Children(func() {
		u.Icon(c, iconInfo).FontSize(17).TextColor(accent)
		u.Text(c, a.notice).FontSize(13).Grow(1).MinWidth(0)
		if a.page != settings && (strings.Contains(a.notice, "设置") || strings.Contains(a.notice, "模型连接") || strings.Contains(a.notice, "密钥") || strings.Contains(a.notice, "显影器")) {
			if quiet(c, "去设置", true).Clicked() {
				message := a.notice
				a.configure(strings.Contains(message, "显影器"))
				if strings.Contains(message, "密钥") {
					f := &a.config
					f.reason = "请编辑对应的模型连接，重新填写密钥并测试。"
					if len(a.connections) == 1 && f.id == "" && !f.adding && !f.testing {
						f.editConnection(a.connections[0], false)
						f.reason = "请重新填写密钥并测试。已保留模型分工和当前工作。"
					}
				}
			}
		}
		if symbol(c, iconClose, "关闭提示", false).Clicked() {
			a.notice = ""
		}
	})
}
func (a *Desktop) configure(engine bool) {
	prev := a.page
	a.nav(settings)
	a.settingsTab = "模型连接"
	a.config.reason = ""
	if engine {
		a.settingsTab = "显影与交付"
	}
	a.returnPage = prev
	a.resumeAfterSetup = true
}
func (a *Desktop) returnFromSettings() {
	prev := a.returnPage
	if prev == "" {
		prev = gallery
	}
	a.page = prev
	a.resumeAfterSetup = false
	a.returnPage, a.notice = "", ""
}
