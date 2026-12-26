package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/app/jobs"
	"fmt"
	u "github.com/egoist/mygo/ui"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *Desktop) resetFilters() { a.query = cat.Query{}; a.syncFilters() }

var sorts = []string{"最新拍摄", "最早拍摄", "文件名", "星级优先", "相机", "格式"}
var order = []string{"taken_desc", "taken", "name", "stars_desc", "camera", "format"}
var orient = []string{"不限画幅", "横图", "竖图", "方形"}
var directions = []string{"", "landscape", "portrait", "square"}

func (a *Desktop) syncFilters() {
	q := a.query
	a.words = strings.Join(append([]string{q.Text}, q.Terms...), " ")
	a.words = strings.TrimSpace(a.words)
	a.format = q.Format
	if a.format == "" {
		a.format = "全部格式"
	}
	a.orientation = orient[max(0, slices.Index(directions, q.Orientation))]
	a.sort = sorts[max(0, slices.Index(order, q.Sort))]
	a.rating = fmt.Sprint(q.MinStars, " 星以上")
	if q.MinStars == 0 {
		a.rating = "不限星级"
	}
	a.since = ""
	a.until = ""
	if !q.Since.IsZero() {
		a.since = q.Since.Format(time.DateOnly)
	}
	if !q.Until.IsZero() {
		a.until = q.Until.Format(time.DateOnly)
	}
	a.fileFilter = q.Filename
	a.filterTag = q.Tag
	a.camera = q.Camera
	a.flag = q.Flag
	if a.flag == "" {
		a.flag = "不限选片"
	}
	a.edited = "不限状态"
	if q.Exported != nil {
		a.edited = "未导出"
		if *q.Exported {
			a.edited = "已导出"
		}
	} else if q.EditStatus != "" {
		a.edited = q.EditStatus
	}
}
func (a *Desktop) filter() {
	q := a.query
	q.Offset = 0
	q.Text = ""
	q.Terms = strings.Fields(a.words)
	q.Sort = order[max(0, slices.Index(sorts, a.sort))]
	q.Format = a.format
	if q.Format == "全部格式" {
		q.Format = ""
	}
	q.Orientation = directions[max(0, slices.Index(orient, a.orientation))]
	q.MinStars, _ = strconv.Atoi(a.rating[:1])
	q.Filename = a.fileFilter
	q.Tag = a.filterTag
	q.Camera = a.camera
	q.Flag = a.flag
	if q.Flag == "不限选片" {
		q.Flag = ""
	}
	q.Exported = nil
	q.EditStatus = ""
	if a.edited == "已导出" || a.edited == "未导出" {
		v := a.edited == "已导出"
		q.Exported = &v
	} else if a.edited == "保护画幅" {
		q.EditStatus = a.edited
	}
	for field, date := range map[*time.Time]string{&q.Since: a.since, &q.Until: a.until} {
		if date == "" {
			*field = time.Time{}
			continue
		}
		d, e := time.ParseInLocation(time.DateOnly, date, time.Local)
		if e != nil {
			a.notice = "日期请使用 YYYY-MM-DD"
			return
		}
		*field = d
	}
	a.back = append(a.back, a.query)
	a.show(q)
}
func (a *Desktop) library(c *u.Context) {
	u.Row(c).AlignItems(u.Stretch).Grow(1).Children(func() {
		if !a.chat || !a.details {
			u.Scroll(c).Width(198).Padding(16, 12).Gap(6).Background(panel).Children(func() {
				label(c, "  图库").MarginBottom(5)
				if quiet(c, "全部照片", a.query.Directory == "" && a.query.AlbumID == 0 && a.query.IDs == nil).Justify(u.Start).Clicked() {
					a.show(cat.Query{})
				}
				if quiet(c, "仅看已选  "+fmt.Sprint(a.selection.Len()), a.only).Justify(u.Start).Disabled(a.selection.Len() == 0 && !a.only).Clicked() {
					a.rememberSelection()
					a.only = !a.only
					a.query.Offset = 0
					a.pos = -1
					a.reload()
				}
				if quiet(c, "四星及以上", a.query.MinStars == 4).Justify(u.Start).Clicked() {
					a.show(cat.Query{MinStars: 4})
				}
				if quiet(c, "已交付", a.query.Exported != nil && *a.query.Exported).Justify(u.Start).Clicked() {
					yes := true
					a.show(cat.Query{Exported: &yes})
				}
				row(c).MarginTop(18).Children(func() {
					label(c, "  拍摄目录 / 事件")
					spacer(c)
					if quiet(c, "＋", false).Clicked() {
						a.choose("加入目录", true, a.importDir)
					}
				})
				for _, d := range a.prefs.Folders {
					if quiet(c.Key(d), "▱  "+short(filepath.Base(d), 14), a.query.Directory == d).Justify(u.Start).Clicked() {
						a.show(cat.Query{Directory: d, RecursiveDirectory: a.recursive})
					}
				}
				if a.query.Directory != "" && quiet(c, "刷新此目录", false).Clicked() {
					a.importDir(a.query.Directory)
				}
				if quiet(c, "递归导入子目录", a.recursive).Clicked() {
					a.recursive = !a.recursive
				}
				a.loadGroups()
				label(c, "  拍摄日期").MarginTop(16)
				for _, group := range a.dates {
					group := group
					if quiet(c.Key("date"+group.Label), fmt.Sprintf("%s · %d", group.Label, group.Count), false).Justify(u.Start).Clicked() {
						a.show(group.Query)
					}
				}
				label(c, "  最近拍摄事件").MarginTop(16)
				for index, group := range a.events {
					group := group
					if quiet(c.Key(fmt.Sprintf("event%d", index)), fmt.Sprintf("%s · %d", short(group.Label, 17), group.Count), false).Justify(u.Start).Clicked() {
						a.show(group.Query)
					}
				}
				label(c, "  智能相册").MarginTop(20)
				a.loadSmartAlbums()
				for _, album := range a.smartAlbums {
					album := album
					row(c.Key("smart" + fmt.Sprint(album.ID))).Children(func() {
						if quiet(c, short(album.Name, 12), false).Grow(1).MinWidth(0).Clicked() {
							a.show(album.Query)
						}
						if quiet(c, "×", false).Clicked() {
							a.ask("移除智能相册「"+album.Name+"」？不会移除照片。", func() {
								if err := a.w.Library.DeleteSmartAlbum(a.ctx, album.ID); err != nil {
									a.notice = err.Error()
									return
								}
								a.smartLoaded = false
							})
						}
					})
				}
				u.TextInput(c, &a.smartName).Placeholder("智能相册名称")
				if u.Button(c, "保存当前查询").Clicked() {
					a.saveSmartAlbum()
				}
				label(c, "  虚拟相册").MarginTop(20)
				for _, id := range slices.Sorted(maps.Keys(a.albums)) {
					if quiet(c.Key(id), short(a.albums[id], 14), a.query.AlbumID == id).Justify(u.Start).Clicked() {
						a.show(cat.Query{AlbumID: id})
					}
				}
				if quiet(c, "＋ 新建相册", false).Justify(u.Start).Clicked() {
					a.details = true
					a.album = "新相册"
				}
				label(c, "  本地操作").MarginTop(22)
				if quiet(c, "撤销上次整理", false).Justify(u.Start).Clicked() {
					a.work(func() error { err := a.w.Library.Undo(a.ctx); a.post(a.reload); return err })
				}
			})
		}
		u.Column(c).Grow(1).MinWidth(0).Padding(18, 20).Gap(12).Children(func() {
			name := "全部照片"
			if a.query.Directory != "" {
				name = filepath.Base(a.query.Directory)
			} else if a.query.AlbumID != 0 {
				name = a.albums[a.query.AlbumID]
			} else if a.query.IDs != nil {
				name = "指定范围"
			}
			row(c).Children(func() {
				title(c, short(name, 22)).SingleLine()
				label(c, fmt.Sprintf("%d 张  ·  已选 %d  ·  已识别 %d/%d", a.matched, a.selection.Len(), a.recognized, a.total)).SingleLine()
				spacer(c)
				if a.matched > 240 {
					if quiet(c, "‹", false).Disabled(a.query.Offset == 0).Clicked() {
						a.turnPage(max(0, a.query.Offset-240))
					}
					label(c, fmt.Sprintf("%d/%d", a.query.Offset/240+1, (a.matched+239)/240))
					if quiet(c, "›", false).Disabled(a.query.Offset+240 >= a.matched).Clicked() {
						a.turnPage(a.query.Offset + 240)
					}
				}
				if len(a.back) > 0 && quiet(c, "上一步", false).Clicked() {
					k := len(a.back) - 1
					a.show(a.back[k])
					a.back = a.back[:k]
				}
				if quiet(c, "整理与信息", a.details).Clicked() {
					a.details = !a.details
				}
			})
			row(c).Children(func() {
				if quiet(c, "合并 RAW + JPEG", a.query.MergePairs).Clicked() {
					q := a.query
					q.MergePairs = !q.MergePairs
					q.Offset = 0
					a.show(q)
				}
				label(c, "缩略图")
				if a.thumbSize == "" {
					a.thumbSize = "中"
				}
				u.Select(c, &a.thumbSize, []string{"小", "中", "大"}).Width(80)
				if p := a.current(); !p.TakenAt.IsZero() && quiet(c, "拍摄日", false).Clicked() {
					d := p.TakenAt.Local()
					start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
					a.show(cat.Query{Since: start, Until: start.AddDate(0, 0, 1)})
				}
			})
			row(c).Children(func() {
				search := u.TextInput(c, &a.words).Grow(1).MinWidth(80).Placeholder("搜索本地标签和描述，空格组合条件")
				a.composing = search.Focused()
				if u.Button(c, "查找").Clicked() || search.Submitted() {
					a.filter()
				}
				if quiet(c, "筛选", a.filters).Clicked() {
					a.filters = !a.filters
				}
				if u.Select(c, &a.sort, sorts).Width(112).Changed() {
					a.filter()
				}
			})
			if a.filters {
				u.Column(c).Padding(10).Background(panel).Gap(8).Radius(8).Children(func() {
					row(c).Children(func() {
						u.Select(c, &a.format, []string{"全部格式", "ARW", "DNG", "JPEG"}).Grow(1)
						u.Select(c, &a.orientation, orient).Grow(1)
						u.Select(c, &a.rating, []string{"不限星级", "1 星以上", "2 星以上", "3 星以上", "4 星以上", "5 星以上"}).Grow(1)
					})
					row(c).Children(func() {
						u.TextInput(c, &a.since).Placeholder("起始日期").Grow(1)
						u.TextInput(c, &a.until).Placeholder("截止日（不含）").Grow(1)
						u.TextInput(c, &a.camera).Placeholder("相机").Grow(1)
						u.TextInput(c, &a.fileFilter).Placeholder("文件名").Grow(1)
						u.TextInput(c, &a.filterTag).Placeholder("标签").Grow(1)
					})
					row(c).Children(func() {
						u.Select(c, &a.flag, []string{"不限选片", "必选", "排除", "备选"}).Grow(1)
						u.Select(c, &a.edited, []string{"不限状态", "保护画幅", "已导出", "未导出"}).Grow(1)
						if u.Button(c, "重置").Clicked() {
							a.show(cat.Query{})
						}
						if u.PrimaryButton(c, "应用").Clicked() {
							a.filter()
						}
					})
				})
			}
			if len(a.evidence.Counts) > 0 {
				m := a.evidence.Counts
				label(c, fmt.Sprintf("明确匹配 %d   ·   不匹配 %d   ·   证据不足 %d   ·   未识别 %d   ·   失败 %d", m[cat.Match], m[cat.NoMatch], m[cat.Insufficient], m[cat.Unrecognized], m[cat.Failed]))
				row(c).Children(func() {
					for _, kind := range []cat.Evidence{cat.Insufficient, cat.Unrecognized, cat.Failed} {
						if m[kind] > 0 && quiet(c, map[cat.Evidence]string{cat.Insufficient: "可能相关", cat.Unrecognized: "尚未识别", cat.Failed: "识别失败"}[kind], a.extraGeneration == a.generation && a.extraKind == kind).Clicked() {
							a.loadExtraHits(kind, 0)
						}
					}
					for _, e := range []cat.Evidence{cat.Insufficient, cat.Unrecognized, cat.Failed} {
						if m[e] > 0 && u.Button(c, map[cat.Evidence]string{cat.Insufficient: "定向复查", cat.Unrecognized: "补充识别", cat.Failed: "重试识别"}[e]).Clicked() {
							q := a.query
							q.Limit = -1
							q.Offset = 0
							words := a.words
							a.work(func() error {
								r, err := a.w.Library.Search(a.ctx, q)
								if err != nil {
									return err
								}
								var ps []cat.Photo
								for _, h := range r.Hits {
									if h.Evidence == e {
										ps = append(ps, h.Photo)
									}
								}
								a.post(func() { a.propose(jobs.Inspect, "判断："+words, a.w.Refs(ps), 0) })
								return nil
							})
						}
					}
				})
			}
			if len(a.extraHits) > 0 && a.extraGeneration == a.generation {
				row(c).Children(func() {
					label(c, "补充结果 · 不自动加入任务")
					if u.Button(c, "上组").Disabled(a.extraOffset == 0).Clicked() {
						a.loadExtraHits(a.extraKind, a.extraOffset-12)
					}
					if u.Button(c, "下组").Disabled(a.extraOffset+12 >= a.evidence.Counts[a.extraKind]).Clicked() {
						a.loadExtraHits(a.extraKind, a.extraOffset+12)
					}
				})
				u.Scroll(c).Height(150).Children(func() {
					for _, h := range a.extraHits {
						h := h
						row(c.Key(h.Photo.ID)).Height(48).Children(func() {
							pic := a.load(original(h.Photo), media.Thumbnail)
							if pic.bitmap != nil {
								u.Image(c, pic.bitmap).Size(42, 42).Fit(u.Contain)
							}
							reason := map[cat.Evidence]string{cat.Insufficient: "证据不足，可能相关", cat.Unrecognized: "尚未识别", cat.Failed: "识别失败"}[h.Evidence]
							if h.Evidence == cat.Insufficient {
								reason = h.Basis
							}
							label(c, h.Photo.Name+" · "+reason).SingleLine().Grow(1).MinWidth(0)
							if u.Button(c, "查看").Clicked() {
								a.openPair([]source{original(h.Photo)})
								a.viewRefs = a.w.Refs([]cat.Photo{h.Photo})
							}
						})
					}
				})
				if quiet(c, "关闭补充结果", false).Clicked() {
					a.extraHits = nil
				}
			}
			if a.queryPending {
				label(c, "正在查询本地索引…")
				return
			}
			if len(a.photos) == 0 {
				if len(a.evidence.Counts) > 0 {
					label(c, "暂无明确匹配，可查看上方补充结果。")
					return
				}
				a.empty(c)
				return
			}
			cellSize := float32(178)
			if a.thumbSize == "小" {
				cellSize = 128
			} else if a.thumbSize == "大" {
				cellSize = 240
			}
			g := u.GridView(c, &a.grid, len(a.photos), cellSize, cellSize+1, func(k int) {
				p := a.photos[k]
				sel := a.selection.Has(p.ID)
				cell := u.Column(c).Fill().Radius(7).Padding(5).Gap(4).Background(panel)
				if sel {
					cell.Border(2, accent).Background(tint)
				}
				cell.Children(func() {
					pic := a.load(original(p), media.Thumbnail)
					if pic.bitmap != nil {
						u.Image(c, pic.bitmap).Fit(u.Contain).Grow(1).MinHeight(0).Radius(4)
					} else {
						u.Column(c).Grow(1).Center().Children(func() { label(c, pic.status) })
					}
					row(c).Gap(4).Children(func() {
						if sel {
							u.Text(c, "✓").TextColor(accent)
						}
						u.Text(c, p.Name).FontSize(12).SingleLine().Grow(1).MinWidth(0)
						if p.Stars > 0 {
							label(c, fmt.Sprintf("★%d", p.Stars)).TextColor(accent)
						}
					})
					s := p.Format + "   " + p.Flag + " " + p.EditStatus
					if p.Exported {
						s += " 已交付"
					}
					if !p.Available {
						s = "原片离线"
					}
					if p.Error != "" {
						s = "无法预览 · " + p.Error
					}
					if b := a.basis[p.ID]; b != "" {
						s = b
					}
					label(c, s).SingleLine()
				})
			}).Gap(10).Grow(1).MinHeight(0)
			if g.Changed() {
				a.scopeChoice = ""
			}
			if g.Submitted() || (!a.composing && !a.typing && c.Shortcut(0, u.KeySpace)) {
				a.openCurrent()
			}
			row(c).Children(func() {
				if a.selection.Len() > 0 {
					if quiet(c, "清除选择", false).Clicked() {
						a.selection.Clear()
						a.only = false
						a.reload()
					}
					if a.selection.Len() == 2 && u.Button(c, "双图对比").Clicked() {
						ps := a.scope()
						if len(ps) == 2 {
							a.openPair([]source{original(ps[0]), original(ps[1])})
							a.viewRefs = a.w.Refs(ps)
						}
					}
				} else {
					label(c, "双击查看   ·   Ctrl 多选   ·   Shift 连选").SingleLine().MinWidth(0)
				}
				spacer(c)
				for _, kind := range []string{jobs.Inspect, jobs.LocalSelect, jobs.Select, jobs.Edit} {
					if u.Button(c, kind).Clicked() {
						a.propose(kind, a.prompt, a.w.Refs(a.scope()), 0)
					}
				}
			})
		})
		if a.details {
			a.inspector(c)
		}
	})
}

var landscape = u.MustParseSVG([]byte(`<svg viewBox="0 0 246 150" width="246" height="150"><rect x="40" y="14" width="166" height="120" rx="11" fill="#282a2c" stroke="#494c50" stroke-width="2"/><rect x="24" y="29" width="198" height="111" rx="10" fill="#33383b" stroke="#676c70" stroke-width="2"/><circle cx="167" cy="63" r="18" fill="#ffb178"/><path d="M25 107L78 53L141 118L173 91L221 120V130Q221 139 210 139H35Q25 139 25 130Z" fill="#596162"/><path d="M25 119L62 94L99 107L133 79L221 126V131Q221 139 210 139H36Q25 139 25 130Z" fill="#8f9994"/><path d="M25 119L70 110L142 127L207 112L221 120V131Q221 139 210 139H36Q25 139 25 130Z" fill="#444d4c"/></svg>`))

func (a *Desktop) empty(c *u.Context) {
	u.Column(c).Grow(1).Center().Gap(14).Children(func() {
		if len(a.prefs.Folders) > 0 || a.query.IDs != nil {
			title(c, "当前范围没有照片")
			if u.Button(c, "显示全部照片").Clicked() {
				a.show(cat.Query{})
			}
			return
		}
		u.Image(c, landscape).Size(224, 140)
		title(c, "从一次拍摄开始")
		u.Text(c, "加入本地目录，浏览和整理 ARW、DNG 与 JPEG。").TextColor(muted)
		if u.PrimaryButton(c, "选择照片目录").Height(40).Width(168).Clicked() {
			a.choose("选择照片目录", true, a.importDir)
		}
		label(c, "可选递归导入  ·  原片留在原处  ·  不会自动上传")
	})
}
func ids(ps []cat.Photo) []int64 {
	out := make([]int64, len(ps))
	for k, p := range ps {
		out[k] = p.ID
	}
	return out
}
func (a *Desktop) change(change cat.Change, desc string) { a.organize(a.scope(), change, desc) }
func (a *Desktop) organize(ps []cat.Photo, change cat.Change, desc string) {
	list := ids(ps)
	if len(ps) == 0 {
		a.notice = "请先选择照片"
		return
	}
	fn := func() {
		a.work(func() error {
			if err := a.w.Library.Organize(a.ctx, list, change); err != nil {
				return err
			}
			a.post(func() {
				if change.Removed != nil {
					a.selection.Clear()
				}
				a.reload()
				a.notice = "已整理，可在左侧撤销"
			})
			return nil
		})
	}
	if len(ps) > 1 || change.Removed != nil {
		a.ask(fmt.Sprintf("%s · 影响 %d 张，包括 %s", desc, len(ps), ps[0].Name), fn)
	} else {
		fn()
	}
}
func (a *Desktop) makeAlbum(ps []cat.Photo, name string) {
	if strings.TrimSpace(name) == "" {
		a.notice = "请输入相册名"
		return
	}
	a.ask(fmt.Sprintf("创建相册「%s」并加入 %d 张照片", name, len(ps)), func() {
		a.work(func() error {
			e := a.w.Library.CreateCollection(a.ctx, name, ids(ps))
			a.post(a.reload)
			return e
		})
	})
}
func (a *Desktop) inspector(c *u.Context) {
	p := a.current()
	if p.ID != a.recordID {
		a.recordID = p.ID
		a.rec = cat.Recognition{}
		if p.ID > 0 {
			a.work(func() error {
				r, _ := a.w.Library.Latest(a.ctx, p.ID)
				a.post(func() {
					if a.recordID == p.ID {
						a.rec = r
					}
				})
				return nil
			})
		}
	}
	u.Scroll(c).Width(258).Background(panel).Padding(14).Gap(10).Children(func() {
		u.Text(c, "整理  ·  "+a.scopeLabel()).Bold()
		if p.ID > 0 {
			label(c, p.Name)
			for _, job := range a.jobs {
				if job.Kind != jobs.Edit || job.DeliveryOnly {
					continue
				}
				for _, item := range job.Items {
					if item.ID == p.ID && item.Revision == p.Revision && item.Output.SHA256 != "" {
						n := item.VersionNumber
						if n == 0 {
							n = a.version(job)
						}
						if u.Button(c.Key(job.ID), fmt.Sprintf("查看第 %d 版 · %s", n, job.State)).Clicked() {
							a.focusPhoto(p.ID)
							a.currentJob = job.ID
							a.nav(studio)
						}
					}
				}
			}
			date := "未知"
			if !p.TakenAt.IsZero() {
				date = p.TakenAt.Local().Format(time.DateTime)
			}
			label(c, fmt.Sprintf("%d × %d   %s\n%s\n%s", p.Width, p.Height, p.Camera, date, strings.Join(p.Tags, " · ")))
			if p.Error != "" {
				label(c, p.Error)
			}
			if !p.Available && u.Button(c, "重新定位").Clicked() {
				a.choose("重新定位原片", false, func(path string) {
					a.work(func() error { _, e := a.w.Library.Relocate(a.ctx, p.ID, path); a.post(a.reload); return e })
				})
			}
		}
		row(c).Gap(4).Children(func() {
			for n := range 6 {
				if quiet(c, fmt.Sprint(n), p.ID > 0 && p.Stars == n).PaddingX(0).Width(32).Clicked() {
					a.change(cat.Change{Stars: &n}, fmt.Sprintf("改为 %d 星", n))
				}
			}
		})
		row(c).Gap(4).Children(func() {
			for _, flag := range []string{"必选", "备选", "排除"} {
				if quiet(c, flag, p.Flag == flag).Clicked() {
					v := flag
					if p.Flag == flag {
						v = ""
					}
					a.change(cat.Change{Flag: &v}, "选片标记 "+v)
				}
			}
		})
		if quiet(c, "保护画幅 · 禁止裁剪与点修", p.EditStatus != "").Clicked() {
			v := "保护画幅"
			if p.EditStatus != "" {
				v = ""
			}
			a.change(cat.Change{EditStatus: &v}, "改动画幅保护")
		}
		if r := a.rec; r.PhotoID != 0 {
			label(c, r.Model+" · "+r.CreatedAt.Local().Format("01-02 15:04")+" · "+short(r.Revision, 9))
			u.Text(c, r.Description).FontSize(13)
			label(c, "AI 建议 · "+strings.Join(r.Tags, " / "))
			if len(r.Uncertain) > 0 {
				label(c, "不确定 · "+strings.Join(r.Uncertain, " / "))
			}
			if u.Button(c, "逐张接受建议标签").Clicked() {
				list := ids(a.scope())
				a.ask(fmt.Sprintf("为 %d 张照片分别保留各自的建议标签。当前示例 %s · %s。无建议的照片将跳过。", len(list), p.Name, strings.Join(r.Tags, "、")), func() {
					a.work(func() error { err := a.w.Library.AcceptSuggestions(a.ctx, list); a.post(a.reload); return err })
				})
			}
		}
		u.TextInput(c, &a.tag).Placeholder("标签，多个用逗号隔开")
		tags := strings.FieldsFunc(a.tag, func(r rune) bool { return r == ',' || r == '，' })
		row(c).Children(func() {
			if u.Button(c, "添加").Clicked() {
				a.change(cat.Change{AddTags: tags}, "添加 "+a.tag)
			}
			if u.Button(c, "拒绝").Clicked() {
				a.change(cat.Change{RemoveTags: tags}, "拒绝 "+a.tag)
			}
			if u.Button(c, "改名").Clicked() {
				if len(tags) == 2 {
					a.change(cat.Change{RemoveTags: tags[:1], AddTags: tags[1:]}, "替换 "+a.tag)
				} else {
					a.notice = "输入 原标签,新标签"
				}
			}
		})
		u.TextInput(c, &a.album).Placeholder("相册名称")
		if u.Button(c, "新建并加入相册").Clicked() {
			a.makeAlbum(a.scope(), a.album)
		}
		for _, id := range slices.Sorted(maps.Keys(a.albums)) {
			if u.Button(c.Key(id), "加入 "+a.albums[id]).Clicked() {
				a.change(cat.Change{AlbumID: id}, "加入 "+a.albums[id])
			}
		}
		if a.query.AlbumID != 0 && u.Button(c, "从相册移除").Clicked() {
			a.change(cat.Change{AlbumID: a.query.AlbumID, RemoveFromAlbum: true}, "从相册移除")
		}
		if quiet(c, "从图库移除", false).Clicked() {
			v := true
			a.change(cat.Change{Removed: &v}, "仅移除索引，不删除原片")
		}
	})
}
