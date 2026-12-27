package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/app/jobs"
	"fmt"
	u "github.com/egoist/mygo/ui"
	"maps"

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
	a.mergePairs = q.MergePairs
	a.searchAt = time.Time{}
	a.filterError = ""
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
func hasFilters(q cat.Query) bool {
	return q.Format != "" || q.Orientation != "" || q.MinStars > 0 || q.Filename != "" || q.Tag != "" || q.MergePairs ||
		q.Flag != "" || q.Exported != nil || q.Available != nil || q.EditStatus != "" || q.Camera != "" || !q.Since.IsZero() || !q.Until.IsZero()
}

func (a *Desktop) filterSummary(c *u.Context) {
	q := a.query
	if a.only || !hasFilters(q) || len(a.photos) == 0 {
		return
	}
	var parts []string
	for _, value := range []string{q.Format, a.orientation, a.rating, a.flag, a.edited, q.Camera, q.Filename, q.Tag} {
		if value != "" && !strings.HasPrefix(value, "不限") && value != a.scopeTitle() {
			parts = append(parts, value)
		}
	}
	if !q.Since.IsZero() || !q.Until.IsZero() {
		parts = append(parts, a.since+" — "+a.until)
	}
	if q.MergePairs {
		parts = append(parts, "合并 RAW + JPEG")
	}
	if q.Available != nil {
		if *q.Available {
			parts = append(parts, "在线")
		} else {
			parts = append(parts, "离线")
		}
	}
	if len(parts) == 0 {
		return
	}
	row(c).MarginBottom(6).Children(func() {
		text := strings.Join(parts, "   ·   ")
		label(c, text).TextColor(accent).SingleLine().MinWidth(0).Tooltip(text)
		if symbol(c, iconClose, "清除筛选", false).Size(27, 27).Clicked() {
			a.resetScopeFilters()
		}
	})
}

func (a *Desktop) validTerms(terms []string) bool {
	a.filterError = ""
	if len(terms) > 8 {
		a.filterError = "最多输入 8 个搜索词"
		return false
	}
	for _, term := range terms {
		if len([]rune(term)) > 200 {
			a.filterError = "单个搜索词最多 200 个字"
			return false
		}
	}
	return true
}

func (a *Desktop) search() {
	q := a.query
	terms := strings.Fields(a.words)
	if !a.validTerms(terms) || q.Text == "" && slices.Equal(q.Terms, terms) {
		return
	}
	q.Offset, q.Text, q.Terms, q.IncludeNames = 0, "", terms, len(terms) != 0
	a.replaceResults(q)
}

func (a *Desktop) filter() {
	q := a.query
	q.Offset = 0
	if !a.filters || strings.TrimSpace(strings.Join(append([]string{q.Text}, q.Terms...), " ")) != strings.TrimSpace(a.words) {
		q.Text = ""
		q.Terms = strings.Fields(a.words)
		q.IncludeNames = len(q.Terms) > 0
	}
	q.MergePairs = a.mergePairs
	q.Sort = order[max(0, slices.Index(sorts, a.sort))]
	if a.sort == sorts[0] && a.query.Sort == "" {
		q.Sort = ""
	}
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
		if !field.IsZero() && field.Format(time.DateOnly) == date {
			continue
		}
		d, e := time.ParseInLocation(time.DateOnly, date, time.Local)
		if e != nil {
			a.filterError = "日期请使用 YYYY-MM-DD"
			return
		}
		*field = d
	}
	if !q.Until.IsZero() && !q.Since.IsZero() && !q.Until.After(q.Since) {
		a.filterError = "截止日需要晚于起始日"
		return
	}
	if !a.validTerms(q.Terms) {
		return
	}
	a.back = append(a.back, a.query)
	a.show(q)
}
func (a *Desktop) searchEvidence(c *u.Context) {
	if len(a.evidence.Counts) > 0 {
		m := a.evidence.Counts
		row(c).Wrap().Gap(5).Children(func() {
			var parts []string
			for _, part := range []struct {
				kind cat.Evidence
				name string
			}{{cat.NoMatch, "不匹配"}, {cat.Insufficient, "证据不足"}, {cat.Unrecognized, "尚未识别"}, {cat.Failed, "识别失败"}} {
				if n := m[part.kind]; n > 0 {
					parts = append(parts, fmt.Sprintf("%s %d 张", part.name, n))
				}
			}
			if len(parts) > 0 {
				label(c, strings.Join(parts, "    ·    "))
			}
			if m[cat.Insufficient]+m[cat.Unrecognized]+m[cat.Failed] > 0 && quiet(c, "补充结果", a.expandedEvidence).Height(27).Clicked() {
				a.expandedEvidence = !a.expandedEvidence
			}
		})
		if !a.expandedEvidence {
			return
		}
		row(c).Wrap().Children(func() {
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
					words := strings.TrimSpace(strings.Join(append([]string{q.Text}, q.Terms...), " "))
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
		row(c).Wrap().Children(func() {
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
				q := a.query
				if change.Removed != nil {
					a.groupsLoaded = false
				}
				if change.Removed != nil || change.RemoveFromAlbum && q.AlbumID == change.AlbumID ||
					!a.only && (change.Stars != nil && *change.Stars < q.MinStars ||
						change.Flag != nil && q.Flag != "" && *change.Flag != q.Flag ||
						change.EditStatus != nil && q.EditStatus != "" && *change.EditStatus != q.EditStatus) {
					a.selectionEpoch++
					for _, id := range list {
						a.selection.Remove(id)
					}
				}
				if a.only && a.selection.Len() == 0 {
					a.toggleOnly()
				} else {
					a.reload()
				}
				a.undoRoster = false
				a.lastMark = 0
				a.flash("已整理   ·   Ctrl + Z 撤销")
			})
			return nil
		})
	}
	if len(ps) > 1 || change.Removed != nil || a.offPageSelection() > 0 {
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
	a.focusSelected()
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
	u.Scroll(c.Key("inspector")).Width(inspectorWidth).Background(panel).Padding(18).Gap(12).Children(func() {
		row(c).Children(func() {
			title(c, "整理与信息").FontSize(16)
			spacer(c)
			if symbol(c, iconClose, "关闭信息", false).Clicked() {
				a.details = false
			}
		})
		if a.selection.Len() == 0 {
			label(c, "选择一张照片查看拍摄信息。按住 Ctrl 或 Shift 可批量整理。").LineHeight(1.6)
			if u.Button(c, fmt.Sprintf("选择本页 %d 张", len(a.photos))).Disabled(len(a.photos) == 0 || a.queryPending).Clicked() {
				for _, p := range a.photos {
					a.selection.Add(p.ID)
				}
				a.pos = 0
			}
			return
		}
		label(c, a.scopeLabel()).TextColor(accent)
		if p.ID > 0 {
			u.Text(c, p.Name).Bold().SingleLine().Tooltip(p.Name)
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
			label(c, fmt.Sprintf("%d × %d    %s", p.Width, p.Height, p.Camera))
			if !p.TakenAt.IsZero() {
				label(c, p.TakenAt.Local().Format(time.DateTime))
			}
			if len(p.Tags) > 0 {
				label(c, strings.Join(p.Tags, " · "))
			}
			a.cameraInfo(c, p)
			if !p.TakenAt.IsZero() && quiet(c, "查看同日照片", false).Clicked() {
				d := p.TakenAt.Local()
				start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
				a.browse(cat.Query{Since: start, Until: start.AddDate(0, 0, 1)})
			}
			if p.Error != "" {
				label(c, p.Error)
			}
			if !p.Available && u.Button(c, "重新定位").Clicked() {
				a.choose("重新定位原片", false, func(path string) {
					a.work(func() error { _, e := a.w.Library.Relocate(a.ctx, p.ID, path); a.post(a.reload); return e })
				})
			}
		}
		rule(c)
		row(c).Gap(4).Children(func() {
			label(c, "评分").MarginEnd(10)
			starButtons(c, p.Stars, func(n int) { a.change(cat.Change{Stars: &n}, fmt.Sprintf("改为 %d 星", n)) })
		})
		if a.rosterID != 0 {
			if tool(c, iconBack, "在选片中修改标记", false).Clicked() {
				a.focusPhoto(p.ID)
				a.currentJob = a.rosterID
				a.nav(studio)
			}
		} else {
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
		rule(c)
		u.TextInput(c, &a.tag).Label("标签").Placeholder("标签，多个用逗号隔开")
		tags := strings.FieldsFunc(a.tag, func(r rune) bool { return r == ',' || r == '，' })
		row(c).Disabled(len(tags) == 0).Children(func() {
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
