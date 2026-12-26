package ui

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"time"

	"autophoto/internal/adapters/media"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

type form struct {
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
	a.work(func() error { list, e := a.w.Models.List(a.ctx); a.post(func() { a.connections = list }); return e })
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
	if a.wizard {
		selected = nil
	}
	key := f.key
	a.ask("将向 "+conn.BaseURL+" 发送测试文字、工具和内置色块。可能产生费用，不读取图库。", func() {
		f.testing = true
		f.key = ""
		f.report = "正在测试鉴权、文字、视觉、工具与流式输出…"
		a.work(func() error {
			msg, err := a.w.TestAndSave(a.ctx, conn, key, selected)
			a.post(func() {
				f.testing = false
				f.report = msg
				if err == nil {
					a.refreshConnections()
					if a.wizard {
						a.nav(gallery)
					}
					a.resetForm()
				}
			})
			return err
		})
	})
}
func (a *Desktop) settings(c *u.Context) {
	f := &a.config
	u.Scroll(c).Grow(1).MinHeight(0).Padding(24, 32).Gap(16).Children(func() {
		title(c, "设置")
		if a.wizard {
			label(c, "首次使用 · 测试后自动分配已通过的角色。返回照片库可继续试色。")
		}
		u.Column(c).Padding(18).Background(panel).Gap(12).Radius(10).Children(func() {
			u.Text(c, "模型连接").Bold().FontSize(16)
			label(c, "默认本地使用。密钥优先保存在系统密钥环，不可用时仅保留在当前会话。")
			for _, v := range a.connections {
				row(c.Key(v.ID)).Children(func() {
					u.Text(c, v.Name+"   ·   "+v.Model).Bold().Grow(1).MinWidth(0).SingleLine()
					cp := v.Capabilities
					var capabilities string
					for i, b := range []bool{cp.Text, cp.Vision, cp.Tools, cp.Streaming} {
						if b {
							capabilities += []string{"文字 ", "视觉 ", "工具 ", "流式 "}[i]
						}
					}
					label(c, capabilities)
					if !cp.Vision {
						label(c, "视觉未通过或未验证")
					}
					if !cp.Tools {
						label(c, "无派单能力")
					}
					if u.Button(c, "编辑").Disabled(f.testing).Clicked() {
						f.id = v.ID
						f.name = v.Name
						f.url = v.BaseURL
						f.model = v.Model
						f.timeout = fmt.Sprint(int(v.Timeout.Seconds()))
						f.limit = fmt.Sprint(v.Concurrency)
						f.key = ""
						f.protocol = "Responses"
						if v.Protocol == api.Chat {
							f.protocol = "Chat Completions"
						}
						for k, r := range roles {
							assigned, _ := a.w.Models.Role(a.ctx, r)
							f.roles[k] = assigned.ID == v.ID
						}
					}
					if u.Button(c, "删除").Clicked() {
						a.ask("删除连接及密钥？关联的未完成授权将失效。", func() {
							a.work(func() error {
								err := a.w.DeleteConnection(a.ctx, v)
								a.post(func() { a.resetForm(); a.refreshConnections() })
								return err
							})
						})
					}
				})
			}
			row(c).Children(func() {
				u.TextInput(c, &f.name).Placeholder("连接名称").Grow(1)
				u.Select(c, &f.protocol, []string{"Chat Completions", "Responses"}).Width(195)
				u.TextInput(c, &f.model).Placeholder("模型 ID").Grow(1)
			})
			row(c).Children(func() {
				u.TextInput(c, &f.url).Placeholder("服务根地址（含版本前缀）").Grow(1)
				u.TextInput(c, &f.key).Password().Placeholder("API 密钥（编辑需重填）").Grow(1)
			})
			row(c).Children(func() {
				label(c, "超时（秒）")
				u.TextInput(c, &f.timeout).Width(62)
				label(c, "并发")
				u.TextInput(c, &f.limit).Width(48)
				if a.wizard {
					label(c, "根据实测能力自动分配角色")
					return
				}
				for k, r := range roleNames {
					u.Checkbox(c, &f.roles[k], r)
				}
			})
			row(c).Children(func() {
				if u.PrimaryButton(c, "测试并保存").Disabled(f.testing).Clicked() {
					a.saveModel()
				}
				if u.Button(c, "新连接").Disabled(f.testing).Clicked() {
					a.resetForm()
				}
				if f.report != "" {
					label(c, f.report).Grow(1)
				}
			})
		})
		u.Column(c).Padding(18).Background(panel).Gap(10).Radius(10).Children(func() {
			u.Text(c, "显影与交付").Bold().FontSize(16)
			loc := a.prefs.Engine
			if loc == "" {
				loc = "按需检测托管或系统 RawTherapee CLI 5.13"
			}
			label(c, loc)
			row(c).Children(func() {
				if u.Button(c, "检测引擎").Clicked() {
					a.work(func() error {
						e, err := a.w.Engine(a.ctx)
						if err == nil {
							a.post(func() { a.notice = e.Path + " · " + e.Version })
						}
						return err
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
				if u.Button(c, "自动检测").Clicked() {
					a.prefs.Engine = ""
					a.setPrefs()
				}
				if f.installing != nil {
					if u.Button(c, "取消安装").Clicked() {
						f.installing()
					}
				} else if u.Button(c, "安装托管引擎").Clicked() {
					a.install()
				}
				if u.Button(c, "卸载托管引擎").Disabled(f.installing != nil).Clicked() {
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
			row(c).Children(func() {
				if u.Button(c, "选择交付目录").Clicked() {
					a.choose("选择交付目录", true, func(path string) { a.prefs.Destination = path; a.setPrefs() })
				}
				label(c, a.prefs.Destination).Grow(1)
			})
		})
		u.Column(c).Padding(18).Background(panel).Gap(12).Radius(10).Children(func() {
			a.styleSettings(c)
			a.budgetSettings(c)
			u.Text(c, "本地数据").Bold().FontSize(16)
			label(c, f.usage)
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
			label(c, a.w.Root)
		})
	})
}
func (a *Desktop) setPrefs() {
	if err := a.w.Set(a.prefs); err != nil {
		a.notice = err.Error()
		a.prefs = a.w.Preferences()
		return
	}
	a.usage()
	a.notice = "已保存设置"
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
