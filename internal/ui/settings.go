package ui

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"autophoto/internal/adapters/media"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

type form struct {
	profile                                                                   app.StyleProfile
	defaultReview                                                             string
	adding, manualRoles, loaded                                               bool
	engineReport, reason                                                      string
	assigned                                                                  [4]string
	advanced                                                                  bool
	id, name, model, url, key, protocol, timeout, limit, cache, usage, report string
	roles                                                                     [4]bool
	testing                                                                   bool
	installing                                                                context.CancelFunc
}

var roles = []string{jobs.Chat, jobs.Vision, jobs.Planner, jobs.Reviewer}
var roleNames = []string{"对话派单", "识别选片", "修图规划", "成片复审"}

func (a *Desktop) resetForm() {
	f := &a.config
	f.id = ""
	f.report = ""
	f.advanced = false
	f.adding = false
	f.manualRoles = false
	f.name = ""
	f.model = ""
	f.key = ""
	f.url = ""
	f.protocol = "Responses"
	f.timeout = "120"
	f.limit = "1"
	f.cache = fmt.Sprint(a.prefs.CacheMB)
	f.roles = [4]bool{true, true, true, true}
}
func (a *Desktop) refreshConnections() {
	a.work(func() error {
		list, err := a.w.Models.List(a.ctx)
		if err != nil {
			return err
		}
		var assignments [4]string
		for k, role := range roles {
			if setup, err := a.w.Models.Role(a.ctx, role); err == nil {
				assignments[k] = setup.ID
			}
		}
		a.post(func() {
			a.connections = list
			a.config.assigned, a.config.loaded = assignments, true
		})
		return nil
	})
}
func (a *Desktop) missingRole(kind string) string {
	if !a.config.loaded {
		return ""
	}
	for k, role := range roles {
		if a.config.assigned[k] != "" {
			continue
		}
		switch role {
		case jobs.Vision:
			if kind == jobs.Inspect || kind == jobs.Select {
				return roleNames[k]
			}
		case jobs.Planner, jobs.Reviewer:
			if kind == jobs.Edit && (role == jobs.Planner || a.review != reviews[1]) {
				return roleNames[k]
			}
		}
	}
	return ""
}

func (a *Desktop) usage() {
	a.work(func() error {
		size := func(d string) float64 {
			var bytes int64
			_ = filepath.WalkDir(d, func(_ string, de fs.DirEntry, e error) error {
				if e == nil && de.Type().IsRegular() {
					if st, err := de.Info(); err == nil {
						bytes += st.Size()
					}
				}
				return nil
			})
			return float64(bytes) / 1e6
		}
		cache, _ := a.w.Cache.Usage()
		db := filepath.Join(a.w.Root, "library.db")
		summary := fmt.Sprintf("索引 %.2f MB    缓存 %.2f MB    任务 %.2f MB    引擎 %.2f MB", size(db)+size(db+"-wal")+size(db+"-shm"), float64(cache)/1e6, size(filepath.Join(a.w.Root, "works")), size(a.w.Managed()))
		a.post(func() { a.config.usage = summary })
		return nil
	})
}
func (a *Desktop) saveModel() {
	f := &a.config
	timeout, _ := strconv.Atoi(f.timeout)
	limit, _ := strconv.Atoi(f.limit)
	protocol := api.Responses
	if f.protocol != "Responses" {
		protocol = api.Chat
	}
	conn := api.Connection{ID: f.id, Name: f.name, Model: f.model, BaseURL: f.url, Protocol: protocol, Concurrency: limit, Timeout: time.Duration(timeout) * time.Second}
	selected := []string{}
	for k, v := range f.roles {
		if v {
			selected = append(selected, roles[k])
		}
	}
	if !f.manualRoles {
		selected = nil
	}
	conn.Name, conn.Model, conn.BaseURL = strings.TrimSpace(conn.Name), strings.TrimSpace(conn.Model), strings.TrimSpace(conn.BaseURL)
	if conn.Name == "" {
		conn.Name = conn.Model
	}
	if conn.Model == "" || conn.BaseURL == "" {
		f.report = "请填写模型 ID 和服务地址"
		return
	}
	if timeout < 1 || timeout > 600 || limit < 1 || limit > 16 {
		f.report = "超时范围 1–600 秒，并发范围 1–16"
		return
	}
	key := strings.TrimSpace(f.key)
	a.askFor("测试并保存连接", "将向 "+conn.BaseURL+" 发送测试文字、工具和内置色块。测试可能产生费用，不会读取图库。", func() {
		f.testing = true
		f.key = ""
		f.report = "正在测试鉴权、文字、视觉、工具与流式输出…"
		a.work(func() error {
			msg, err := a.w.TestAndSave(a.ctx, conn, key, selected)
			a.post(func() {
				f.testing = false
				if err != nil {
					f.report = err.Error()
					return
				}
				a.refreshConnections()
				a.resetForm()
				f.report = msg
				if a.page == settings && a.returnPage != "" && a.resumeAfterSetup {
					a.returnFromSettings()
					a.flash(msg)
				}
			})
			return nil
		})
	})
}

const (
	connectionSection = "模型连接"
	engineSection     = "显影与交付"
	styleSection      = "风格偏好"
	budgetSection     = "调用与预算"
	storageSection    = "本地数据"
)

func (a *Desktop) settings(c *u.Context) {
	if a.settingsTab == "" {
		a.settingsTab = connectionSection
	}
	u.Row(c).Grow(1).MinHeight(0).AlignItems(u.Stretch).Children(func() {
		u.Column(c).Width(sidebarWidth).Background(panel).Border(1, line).BorderWidth(0, 1, 0, 0).Padding(18, 13).Gap(5).Children(func() {
			title(c, "设置").Margin(0, 10, 16)
			for _, tab := range []struct {
				name string
				icon *u.SVG
			}{{connectionSection, iconSettings}, {engineSection, iconExport}, {styleSection, iconStudio}, {budgetSection, iconTime}, {storageSection, iconFolder}} {
				if sideLink(c, tab.icon, tab.name, a.settingsTab == tab.name, "").Clicked() {
					a.settingsTab = tab.name
					a.notice = ""
				}
			}
			spacer(c)
			if a.returnPage != "" {
				if tool(c, iconBack, "返回"+a.returnPage, false).Justify(u.Start).Clicked() {
					a.returnFromSettings()
				}
			}
		})
		u.Scroll(c.Key(a.settingsTab)).Grow(1).MinWidth(0).Padding(26, 40).Children(func() {
			u.Column(c).MaxWidth(820).Gap(15).Children(func() {
				title(c, a.settingsTab).FontSize(22)
				switch a.settingsTab {
				case connectionSection:
					a.connectionSettings(c)
				case engineSection:
					a.engineSettings(c)
				case styleSection:
					a.styleSettings(c)
				case budgetSection:
					a.budgetSettings(c)
				case storageSection:
					a.storageSettings(c)
				}
			})
		})
	})
}

func field(c *u.Context, name string, value *string, hint string, secret bool) {
	u.Column(c).Gap(8).Grow(1).MinWidth(0).Basis(0).Children(func() {
		u.Text(c, name).FontSize(13).TextColor(secondary)
		input := u.TextInput(c, value).Label(name).Height(38).Placeholder(hint)
		if secret {
			input.Password()
		}
	})
}

func (f *form) editConnection(v api.Connection, advanced bool) {
	f.id, f.name, f.url, f.model = v.ID, v.Name, v.BaseURL, v.Model
	f.timeout = fmt.Sprint(int(v.Timeout.Seconds()))
	f.limit = fmt.Sprint(v.Concurrency)
	f.key, f.report = "", ""
	f.protocol = "Responses"
	if v.Protocol == api.Chat {
		f.protocol = "Chat Completions"
	}
	f.advanced, f.manualRoles = advanced, true
	for k := range roles {
		f.roles[k] = f.assigned[k] == v.ID
	}
}

func (a *Desktop) connectionSettings(c *u.Context) {
	f := &a.config
	if a.resumeAfterSetup && f.reason != "" {
		label(c, f.reason).FontSize(13).TextColor(accent)
	} else {
		label(c, "浏览和本地初筛无需连接。修图、识别和对话使用你指定的模型。").FontSize(13)
	}
	if f.id == "" && !f.adding {
		for _, v := range a.connections {
			row(c.Key(v.ID)).Padding(16).Radius(9).Background(panel).Children(func() {
				u.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					u.Text(c, v.Name).Bold().SingleLine()
					label(c, v.Model+"   ·   "+v.BaseURL).SingleLine()
				})
				var enabled []string
				for k, on := range []bool{v.Capabilities.Text, v.Capabilities.Vision, v.Capabilities.Tools, v.Capabilities.Streaming} {
					if on {
						enabled = append(enabled, []string{"文字", "视觉", "工具", "流式"}[k])
					}
				}
				label(c, strings.Join(enabled, "  "))
				if quiet(c, "编辑", false).Disabled(f.testing).Clicked() {
					f.editConnection(v, true)
				}
				if quiet(c, "删除", false).Disabled(f.testing).Clicked() {
					a.askFor("删除模型连接", "删除「"+v.Name+"」及密钥？关联的未完成授权将失效。", func() {
						a.work(func() error {
							err := a.w.DeleteConnection(a.ctx, v)
							a.post(func() { a.resetForm(); a.refreshConnections() })
							return err
						})
					})
				}
			})
		}
	}
	if len(a.connections) > 0 && f.id == "" && !f.adding {
		if f.report != "" {
			label(c, f.report).LineHeight(1.6)
		}
		if primary(c, iconAdd, "新建连接").AlignSelf(u.Start).Clicked() {
			a.resetForm()
			f.adding, f.manualRoles, f.advanced = true, true, true
			for k := range roles {
				f.roles[k] = f.assigned[k] == ""
			}
		}
		rule(c)
		u.Text(c, "当前分工").Bold().FontSize(16)
		for k, title := range roleNames {
			row(c).Children(func() {
				label(c, title).Width(126).FontSize(13)
				name := "尚未分配"
				for _, v := range a.connections {
					if f.assigned[k] == v.ID {
						name = v.Name
						if v.Model != v.Name {
							name += "    ·    " + v.Model
						}
					}
				}
				u.Text(c, name).SingleLine().Grow(1).MinWidth(0)
			})
		}
		label(c, "编辑连接可更改角色。每个角色只使用一个连接。")
		return
	}
	rule(c)
	row(c).Children(func() {
		name := "新建连接"
		if f.id != "" {
			name = "编辑连接"
		}
		u.Text(c, name).Bold().FontSize(16)
		if (f.id != "" || f.adding) && quiet(c, "取消编辑", false).Disabled(f.testing).Clicked() {
			a.resetForm()
		}
	})
	u.Column(c).Gap(16).Disabled(f.testing).Children(func() {
		row(c).Gap(18).Children(func() {
			field(c, "模型 ID", &f.model, "服务商提供的模型名称", false)
			field(c, "连接名称", &f.name, "可选，默认使用模型 ID", false)
		})
		row(c).Gap(18).Children(func() {
			field(c, "服务地址", &f.url, "https://example.com/v1", false)
			u.Column(c).Gap(8).Width(206).Children(func() {
				u.Text(c, "接口协议").FontSize(13).TextColor(secondary)
				u.Select(c, &f.protocol, []string{"Chat Completions", "Responses"}).Label("接口协议").Height(38)
			})
		})
		hint := "输入服务商提供的密钥"
		if f.id != "" {
			hint = "编辑连接时需重新填写"
		}
		row(c).Children(func() { field(c, "API 密钥", &f.key, hint, true) })
		label(c, "优先使用系统密钥环。不可用时，密钥只保留到退出应用。")
	})
	if tool(c, iconStudio, "高级设置", f.advanced).Disabled(f.testing).AlignSelf(u.Start).Clicked() {
		f.advanced = !f.advanced
	}
	if f.advanced {
		row(c).Gap(10).Wrap().Disabled(f.testing).Children(func() {
			label(c, "超时（秒）")
			u.TextInput(c, &f.timeout).Label("超时（秒）").Width(60)
			label(c, "并发")
			u.TextInput(c, &f.limit).Label("并发").Width(52)
			divider(c)
			for k, r := range roleNames {
				if u.Checkbox(c, &f.roles[k], r).Changed() {
					f.manualRoles = true
				}
			}
		})
	}
	if !f.manualRoles {
		label(c, "自动按测试结果分配对话、识别选片、修图和复审角色。")
	} else {
		var names []string
		for k, on := range f.roles {
			if on {
				names = append(names, roleNames[k])
			}
		}
		if len(names) == 0 {
			label(c, "仅保存连接，暂不分配角色。")
		} else {
			label(c, "分配角色   "+strings.Join(names, "、"))
		}
	}
	row(c).Children(func() {
		if primary(c, iconCheck, "测试并保存").Disabled(f.testing).Clicked() {
			a.saveModel()
		}
		if f.report != "" {
			label(c, f.report).Grow(1).MinWidth(0).LineHeight(1.55)
		}
	})
}

func (a *Desktop) engineSettings(c *u.Context) {
	f := &a.config
	u.Text(c, "本机显影器").Bold()
	loc := a.prefs.Engine
	if loc == "" {
		loc = "按需检测托管或系统 RawTherapee CLI 5.13"
	}
	label(c, loc)
	if f.engineReport != "" {
		u.Text(c, f.engineReport).FontSize(13).TextColor(accent)
	}
	row(c).Wrap().Children(func() {
		if primary(c, iconCheck, "检测引擎").Clicked() {
			f.engineReport = "正在检测…"
			a.work(func() error {
				e, err := a.w.Engine(a.ctx)
				a.post(func() {
					if err == nil {
						f.engineReport = "已就绪   ·   " + e.Path + "   ·   " + e.Version
					} else {
						f.engineReport = "未检测到兼容程序，请指定路径或安装托管引擎。"
					}
				})
				return nil
			})
		}
		if u.Button(c, "指定程序").Clicked() {
			a.choose("选择可信 RawTherapee CLI 可执行文件", false, func(path string) {
				a.ask("将执行所选程序以探测版本。仅继续使用可信显影器。\n"+path, func() {
					prefs := a.prefs
					a.work(func() error {
						e, err := rt.Probe(a.ctx, path)
						if err != nil {
							return err
						}
						prefs.Engine = e.Path
						if err = a.w.Set(prefs); err == nil {
							a.post(func() { a.prefs = prefs })
						}
						return err
					})
				})
			})
		}
		if a.prefs.Engine != "" && quiet(c, "恢复自动检测", false).Clicked() {
			a.prefs.Engine = ""
			f.engineReport = ""
			a.setPrefs()
		}
	})
	rule(c)
	u.Text(c, "托管引擎").Bold()
	label(c, "仅在没有可用的 RawTherapee 时需要安装。卸载不会移除系统程序和已生成的作品。")
	row(c).Wrap().Children(func() {
		if f.installing != nil {
			if u.Button(c, "取消安装").Clicked() {
				f.installing()
			}
		} else if u.Button(c, "安装托管引擎").Clicked() {
			a.install()
		}
		if quiet(c, "卸载托管引擎", false).Disabled(f.installing != nil).Clicked() {
			a.ask("仅移除客户端安装的显影器，保留系统版本和作品。", func() {
				for _, j := range a.jobs {
					if j.State == jobs.Running && (j.Kind == jobs.Base || j.Kind == jobs.Edit) {
						a.notice = "请先暂停正在显影的任务，再卸载托管引擎"
						return
					}
				}
				a.work(func() error { err := rt.Uninstall(a.w.Managed()); a.post(a.usage); return err })
			})
		}
	})
	rule(c)
	u.Text(c, "默认交付目录").Bold()
	row(c).Children(func() {
		if tool(c, iconFolder, "选择交付目录", false).Background(raised).Clicked() {
			a.choose("选择交付目录", true, func(path string) { a.prefs.Destination = path; a.setPrefs() })
		}
		if a.prefs.Destination != "" {
			label(c, a.prefs.Destination).Grow(1).MinWidth(0)
			if quiet(c, "每次询问", false).Clicked() {
				a.prefs.Destination = ""
				a.setPrefs()
			}
		} else {
			label(c, "导出时选择目录")
		}
	})

}
func (a *Desktop) storageSettings(c *u.Context) {
	f := &a.config
	u.Text(c, "工作区").Bold()
	label(c, a.w.Root)
	u.Text(c, f.usage).FontSize(13)
	rule(c)
	u.Text(c, "预览缓存").Bold()
	label(c, "缓存只包含可重建的预览。清理后首次打开照片会重新读取原片。")
	row(c).Children(func() {
		label(c, "缓存上限 MB")
		u.TextInput(c, &f.cache).Width(80)
		if u.Button(c, "保存上限").Clicked() {
			a.prefs.CacheMB, _ = strconv.ParseInt(f.cache, 10, 64)
			a.setPrefs()
		}
		if u.Button(c, "清理缓存").Clicked() {
			a.ask("清除可重建预览，保留原片、任务与交付。", func() {
				a.work(func() error {
					e := a.w.Cache.Clear()
					a.post(func() { a.usage(); a.pictures = map[string]*picture{} })
					return e
				})
			})
		}
	})
	rule(c)
	u.Text(c, "历史记录").Bold()
	label(c, "清除记录不会删除原片、已生成的版本或交付文件。")
	row(c).Wrap().Children(func() {
		if u.Button(c, "清除对话").Clicked() {
			a.ask("移除本地对话和结果引用，保留任务和作品。", func() {
				if a.chatCancel != nil {
					a.chatCancel()
				}
				if e := a.w.DB.Clear("messages"); e != nil {
					a.notice = e.Error()
				}
				a.messages = nil
				a.proposals = nil
			})
		}
		if u.Button(c, "清除识别记录").Clicked() {
			a.ask("清除模型标签和描述，后续使用需要重新授权识别。保留人工整理。", func() { a.work(func() error { e := a.w.Library.ClearRecognitions(a.ctx); a.post(a.reload); return e }) })
		}
	})
}
func (a *Desktop) setPrefs() bool {
	if err := a.w.Set(a.prefs); err != nil {
		a.notice = err.Error()
		a.prefs = a.w.Preferences()
		return false
	}
	a.usage()
	a.flash("已保存设置")
	return true
}
func (a *Desktop) install() {
	pkg, err := rt.RecommendedPackage()
	if err != nil {
		a.notice = err.Error()
		return
	}
	a.choose("选择一张本机 ARW、DNG 或 JPEG 进行试显影", false, func(path string) {
		a.ask(fmt.Sprintf("下载 %.1f MB，安装约 %.1f MB。校验通过后在本机试显影 %s，不上传。\n%s", float64(pkg.DownloadBytes)/1e6, float64(pkg.InstalledBytes)/1e6, filepath.Base(path), pkg.URL), func() {
			ctx, cancel := context.WithCancel(a.ctx)
			a.config.installing = cancel
			a.notice = "正在安装并验证显影器…"
			a.work(func() error {
				defer func() { cancel(); a.post(func() { a.config.installing = nil; a.usage() }) }()
				req, e := smoke(ctx, path)
				if e != nil {
					return e
				}
				engine, e := rt.Install(ctx, a.w.Managed(), req)
				if e != nil {
					return e
				}
				a.post(func() {
					a.prefs.Engine = ""
					a.setPrefs()
					a.notice = "已安装 RawTherapee " + engine.Version + "，可在任务中心继续"
				})
				return nil
			})
		})
	})
}
func smoke(ctx context.Context, path string) (rt.RenderRequest, error) {
	width, height, err := media.SourceDimensions(ctx, path)
	if err != nil {
		return rt.RenderRequest{}, err
	}

	hash, err := rt.Hash(path)
	return rt.RenderRequest{Source: path, SourceSHA256: hash, Protection: rt.Protection{Width: width, Height: height, LockFrame: true, ExactDimensions: !media.IsRAW(path)}}, err
}
