package ui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

var thumbSizes = []string{"小", "中", "大"}

func (a *Desktop) clearRoster() {
	a.openedFiles, a.rosterFinal, a.undoRoster = false, false, false
	a.rosterID, a.rosterTitle, a.rosterLabels, a.rosterRefs = 0, "", nil, nil
}
func (a *Desktop) browse(q cat.Query) {
	a.clearRoster()
	a.back = nil
	a.notice = ""
	a.show(q)
}
func (a *Desktop) clearSearch() {
	a.words = ""
	a.searchAt = time.Time{}
	a.search()
	a.grid.focus = true
}

func (a *Desktop) scopeTitle() string {
	q := a.query
	if a.smartID != 0 && !a.only {
		for _, album := range a.smartAlbums {
			if album.ID == a.smartID {
				return album.Name
			}
		}
	}
	switch {
	case a.only:
		return "仅看已选"
	case q.Directory != "":
		return filepath.Base(q.Directory)
	case q.AlbumID != 0:
		return a.albums[q.AlbumID]
	case q.IDs != nil && a.rosterTitle != "":
		return a.rosterTitle
	case a.openedFiles && q.IDs != nil:
		return "打开的照片"
	case q.IDs != nil:
		return "指定范围"
	case q.MinStars == 4:
		return "四星及以上"
	case q.Flag != "":
		return q.Flag
	case q.Exported != nil && *q.Exported:
		return "已交付"
	case !q.Since.IsZero() && q.Until.Equal(q.Since.AddDate(0, 0, 1)):
		return q.Since.Format("2006-01-02")
	default:
		return "全部照片"
	}
}

func (a *Desktop) library(c *u.Context) {
	width, _ := c.Size()
	if a.chat {
		width -= 334
	}
	showPanel := (a.details || a.editing) && !a.chat
	if showPanel {
		width -= inspectorWidth
	}
	side := !a.sidebarHidden && width >= 840
	if side {
		width -= sidebarWidth
	}
	if a.confirm == "" && a.albumForm == "" && !a.helpOpen && !a.filters {
		if c.Shortcut(u.Ctrl, u.KeyF) || !c.FocusTakesText() && c.Shortcut(0, u.KeySlash) {
			if a.only {
				a.toggleOnly()
			}
			a.grid.focus = false
			a.focusSearch = true
		}
		if !c.FocusTakesText() {
			if c.Shortcut(u.Ctrl, u.KeyZ) && !c.ShortcutRepeated() {
				a.undoFrame()
			}
			if !a.queryPending && !a.only && a.matched > 0 && c.Shortcut(u.Ctrl|u.Shift, u.KeyA) {
				a.selectResults()
			}
			if c.Shortcut(0, u.KeyI) {
				a.toggleInfo()
			}
			if c.Shortcut(0, u.KeyE) && !c.ShortcutRepeated() && len(a.photos) > 0 && !a.queryPending && a.matchStyle == nil {
				a.toggleEdit()
			}
		}
	}
	u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Children(func() {
		if side {
			a.sidebar(c)
		}
		u.Column(c.Key("browser")).Grow(1).MinWidth(0).Clip().Children(func() {
			u.Column(c).Padding(0, 22).Gap(4).Grow(1).MinHeight(0).Children(func() {
				if a.emptyLibrary() {
					a.importStart(c, false)
					return
				}
				a.libraryBar(c, width-44)
				if a.matchStyle != nil {
					a.styleTargets(c)
				}
				if a.filterError != "" && !a.filters {
					label(c, a.filterError).TextColor(accent)
				}
				if a.queryPending || a.importing && len(a.photos) == 0 {
					u.Column(c).Grow(1).Center().Children(func() {
						if a.importing {
							label(c, "正在读取照片…")
						} else {
							label(c, "正在查找照片…")
						}
					})
					return
				}
				a.filterSummary(c)
				a.searchEvidence(c)
				if len(a.photos) == 0 {
					a.empty(c)
					return
				}
				a.photoGrid(c, width-44)
			})
			if !a.queryPending && (len(a.photos) > 0 || a.selection.Len() > 0) {
				rule(c)
				a.libraryActions(c, width)
			}
		})
		if showPanel {
			if a.details {
				a.inspector(c)
			} else if a.editing {
				a.creativePanel(c)
			}
		}
	})
	if a.filters {
		a.filterDialog(c)
	}
}

func (a *Desktop) toggleInfo() {
	a.closeChat()
	a.details = !a.details
	a.editing = false
}

func (a *Desktop) toggleEdit() {
	a.editing = !a.editing || a.chat
	a.closeChat()
	a.details = false
}

func (a *Desktop) searchBox(c *u.Context, width float32) {
	field := row(c.Key("search")).Gap(4).Padding(0, 8).Height(34).Background(raised).Radius(7).MinWidth(116).Width(min(294, width*.3)).Shrink(0)
	field.Children(func() {
		find := symbol(c, iconSearch, "查找", false).Padding(0).Size(22, 26).Tooltip("查找   Ctrl + F")
		input := u.TextInput(c.Key("find"), &a.words).Label("搜索照片").PaddingX(3).Grow(1).MinWidth(0).Border(0, line).Height(30).FontSize(13).Placeholder("文件名、标签、描述")
		if a.focusSearch || find.Clicked() {
			input.Focus().SetTextSelection(0, len(a.words))
			a.focusSearch = false
			a.grid.focus = false
		}
		a.searchFocused = input.Focused()
		if a.searchFocused {
			field.Border(1, accent)
		}
		if a.words != "" || len(a.query.Terms) > 0 || a.query.Text != "" {
			if symbol(c, iconClose, "清空搜索", false).Size(23, 24).Clicked() {
				a.clearSearch()
				return
			}
		} else if width >= 825 {
			label(c, "Ctrl F").FontSize(11)
		}
		if input.Changed() {
			a.searchAt = c.Now().Add(200 * time.Millisecond)
			a.filterError = ""
		}
		if input.Submitted() {
			a.searchAt = time.Time{}
			a.search()
			a.grid.focus = a.filterError == "" && (a.queryPending || len(a.photos) > 0)
		} else if !a.searchAt.IsZero() {
			if left := a.searchAt.Sub(c.Now()); left > 0 {
				c.After(left)
			} else {
				a.searchAt = time.Time{}
				a.search()
			}
		}
	})
}

func (a *Desktop) libraryBar(c *u.Context, width float32) {
	small := width < 725
	row(c).Gap(6).Height(60).Children(func() {
		if a.sidebarHidden {
			if symbol(c, iconSide, "展开侧栏", false).Clicked() {
				a.sidebarHidden = false
			}
		} else if !small && symbol(c, iconSide, "收起侧栏", false).Clicked() {
			a.sidebarHidden = true
		}
		if !a.only && len(a.back) > 0 && symbol(c, iconBack, "上一步", false).Clicked() {
			k := len(a.back) - 1
			a.show(a.back[k])
			a.back = a.back[:k]
		}
		name := a.scopeTitle()
		title(c, name).FontSize(18).SingleLine().MinWidth(0).Shrink(1).Tooltip(name)
		if !a.queryPending {
			count := fmt.Sprintf("%d 张", a.matched)
			if len(a.evidence.Counts) > 0 {
				count = "匹配 " + count
			}
			label(c, count).SingleLine().Shrink(0).MarginStart(3)
		}
		spacer(c)
		if !a.only {
			a.searchBox(c, width)
			active := a.filters || hasFilters(a.query)
			var filter u.Element
			if small {
				filter = symbol(c, iconFilter, "筛选", active)
			} else {
				filter = tool(c, iconFilter, "筛选", active)
			}
			if filter.Clicked() {
				a.filters = true
			}
		} else if tool(c, iconBack, "返回全部结果", false).Tooltip("保留选择   Esc").Clicked() {
			a.toggleOnly()
		}
		if u.Select(c, &a.sort, sorts).Label("排序").MinWidth(0).Width(112).Height(34).Changed() {
			q := a.query
			q.Sort = order[max(0, slices.Index(sorts, a.sort))]
			q.Offset, a.returnOffset, a.returnTop = 0, 0, 0
			a.replaceResults(q)
			a.grid.focus = true
		}
		symbol(c, iconLibrary, "缩略图大小", false).PopoverMenuButton(func(m *u.Menu) {
			for _, size := range thumbSizes {
				if m.Item("缩略图 · " + size).Checked(a.thumbSize == size).Chosen() {
					prefs := a.prefs
					prefs.ThumbnailSize = size
					if err := a.w.Set(prefs); err != nil {
						a.notice = err.Error()
						return
					}
					a.prefs = prefs
					a.thumbSize = size
					if a.pos >= 0 {
						a.grid.ScrollIntoView(a.pos)
					}
				}
			}
		})
		if symbol(c, iconInfo, "整理与信息", a.details && !a.chat).Tooltip("整理与信息   I").Clicked() {
			a.toggleInfo()
		}
	})
	if a.rosterID != 0 {
		row(c).Children(func() {
			if tool(c, iconBack, "返回选片", false).Clicked() {
				a.currentJob = a.rosterID
				a.nav(studio)
			}
			label(c, "P 必选    X 排除    ·    仅更新本次选片")
		})
	}
}

func (a *Desktop) libraryActions(c *u.Context, width float32) {
	paged := a.matched > pageSize
	tight := paged && width < 810
	row(c).Padding(0, 18).Height(52).Gap(5).Children(func() {
		if paged {
			if symbol(c, iconLeft, "上一页", false).Disabled(a.query.Offset == 0).Clicked() {
				a.turnPage(a.query.Offset - pageSize)
			}
			label(c, fmt.Sprintf("%d / %d", a.query.Offset/pageSize+1, (a.matched+pageSize-1)/pageSize)).SingleLine().Shrink(0)
			if symbol(c, iconRight, "下一页", false).Disabled(a.query.Offset+pageSize >= a.matched).Clicked() {
				a.turnPage(a.query.Offset + pageSize)
			}
		}
		off := a.offPageSelection()
		if a.selection.Len() > 0 {
			name := fmt.Sprintf("已选 %d 张", a.selection.Len())
			hint := "仅看已选"
			if a.only {
				hint = "返回全部结果，保留选择   Esc"
			}
			if quiet(c.Key("review-selection"), name, true).Tooltip(hint).Clicked() {
				a.toggleOnly()
			}
			if symbol(c.Key("clear-selection"), iconClose, "清除选择", false).Width(26).Clicked() {
				a.clearSelection()
			}
			if off > 0 {
				label(c, fmt.Sprintf("含本页外 %d 张", off)).TextColor(accent).SingleLine().Shrink(0).Tooltip("点击已选数量，核对完整名单")
			}
			if a.selection.Len() == 2 {
				compare := tool
				if tight {
					compare = symbol
				}
				if compare(c.Key("compare"), iconCompare, "双图对比", false).Clicked() {
					ps := a.chosen()
					if len(ps) == 2 {
						a.openPair([]source{original(ps[0]), original(ps[1])})
						a.viewRefs = a.actionRefs(ps)
					}
				}
			}
		} else {
			if a.matched <= pageSize && (a.notice == "" || a.notice != a.briefNotice) {
				hint := "双击查看     勾选多张     Shift 连选"
				if width < 800 || len(a.photos) == 1 {
					hint = "双击查看大图"
				}
				label(c, hint).SingleLine().MinWidth(0)
			}
		}
		canSelectAll := paged && !a.only && (a.selection.Len() != a.matched || len(a.query.Terms) > 0 || a.query.Text != "")
		allInMenu := tight && a.selection.Len() > 0 && a.matchStyle == nil
		if canSelectAll && !allInMenu {
			if quiet(c.Key("all"), fmt.Sprintf("全选 %d 张", a.matched), false).Tooltip("将所有匹配照片加入选择   Ctrl + Shift + A").Clicked() {
				a.selectResults()
			}
		}
		if a.notice != "" && a.notice == a.briefNotice {
			label(c, a.notice).TextColor(secondary).SingleLine().MinWidth(0).Tooltip(a.notice)
		}
		spacer(c)
		if a.matchStyle != nil {
			if a.notice == "" && a.selection.Len() > 0 {
				label(c, "代表图和排除项不计入组照").SingleLine().MinWidth(0)
			}
			return
		}
		if len(a.photos) == 0 {
			return
		}
		if width < 975 && paged || width < 805 && (a.selection.Len() == 2 || off > 0) {
			symbol(c.Key("more"), iconMore, "更多操作", false).PopoverMenuButton(func(m *u.Menu) {
				if canSelectAll && allInMenu && m.Item(fmt.Sprintf("全选 %d 张", a.matched)).Chosen() {
					a.selectResults()
				}
				if m.Item("识别").Chosen() {
					a.propose(jobs.Inspect, "", a.actionRefs(a.scope()), 0)
				}
				if m.Item("AI 选片").Chosen() {
					a.propose(jobs.Select, "", a.actionRefs(a.scope()), 0)
				}
			})
		} else {
			for _, action := range []struct{ name, kind, hint string }{
				{jobs.Inspect, jobs.Inspect, "识别画面并建议标签"},
				{"AI 选片", jobs.Select, "按场景分组，每组推荐一张"},
			} {
				tip := action.hint + "   ·   " + a.scopeLabel()
				if a.missingRole(action.kind) != "" {
					tip += "   ·   需先连接模型"
				}
				if quiet(c.Key(action.kind), action.name, false).Tooltip(tip).Disabled(a.submitting || a.queryPending).Clicked() {
					a.propose(action.kind, "", a.actionRefs(a.scope()), 0)
				}
			}
		}
		divider(c)
		if tool(c.Key("cull"), iconPicked, jobs.LocalSelect, false).Disabled(a.submitting || a.queryPending).Tooltip("在本机检查相似画面、清晰度和曝光 · " + a.scopeLabel()).Clicked() {
			a.propose(jobs.LocalSelect, "", a.actionRefs(a.scope()), 0)
		}
		if a.editing && !a.chat {
			if tool(c.Key("edit"), iconStudio, "修图", true).Tooltip("收起修图   E").Clicked() {
				a.toggleEdit()
			}
		} else if primary(c.Key("edit"), iconStudio, "修图").MarginStart(4).Tooltip(a.scopeLabel() + "   ·   修图   E").Clicked() {
			a.toggleEdit()
		}
	})
}

func (a *Desktop) filterDialog(c *u.Context) {
	open := true
	dialog(c, &open, "筛选照片", func() {
		row(c).Children(func() {
			u.Select(c, &a.format, []string{"全部格式", "ARW", "DNG", "JPEG"}).Label("照片格式").MinWidth(0).Grow(1)
			u.Select(c, &a.orientation, orient).Label("画幅").MinWidth(0).Grow(1)
			u.Select(c, &a.rating, []string{"不限星级", "1 星以上", "2 星以上", "3 星以上", "4 星以上", "5 星以上"}).Label("最低星级").MinWidth(0).Grow(1)
		})
		row(c).Children(func() {
			u.Select(c, &a.flag, []string{"不限选片", "必选", "排除", "备选"}).Label("选片标记").Grow(1)
			u.Select(c, &a.edited, []string{"不限状态", "保护画幅", "已导出", "未导出"}).Label("交付状态").Grow(1)
		})
		label(c, "拍摄日期   ·   YYYY-MM-DD")
		row(c).Children(func() {
			u.TextInput(c, &a.since).Placeholder("起始日").Grow(1)
			u.TextInput(c, &a.until).Placeholder("截止日（不含）").Grow(1)
		})
		u.TextInput(c, &a.fileFilter).Placeholder("文件名包含…")
		row(c).Children(func() {
			u.TextInput(c, &a.camera).Placeholder("相机型号").Grow(1)
			u.TextInput(c, &a.filterTag).Placeholder("标签").Grow(1)
		})
		u.Checkbox(c, &a.mergePairs, "合并同名 RAW 和 JPEG")
		if a.filterError != "" {
			label(c, a.filterError).TextColor(accent)
		}
		row(c).Children(func() {
			if quiet(c, "重置", false).Clicked() {
				a.resetScopeFilters()
				open = false
			}
			spacer(c)
			if u.Button(c, "取消").Clicked() {
				open = false
			}
			if primary(c, nil, "应用筛选").Clicked() {
				a.filter()
				open = a.filters
			}
		})
	})
	if !open && a.filters {
		a.filters = false
		a.syncFilters()
	}
}
func (a *Desktop) resetScopeFilters() {
	q := a.query
	a.show(cat.Query{Directory: q.Directory, RecursiveDirectory: q.RecursiveDirectory, AlbumID: q.AlbumID, IDs: q.IDs, Sort: q.Sort,
		Text: q.Text, Terms: q.Terms, IncludeNames: q.IncludeNames})
}

func (a *Desktop) emptyLibrary() bool {
	q := a.query
	return !a.importing && !a.queryPending && !a.only && len(a.photos) == 0 && len(a.prefs.Folders) == 0 &&
		q.IDs == nil && q.AlbumID == 0 && q.Directory == "" && q.Text == "" && len(q.Terms) == 0 && !hasFilters(q) && strings.TrimSpace(a.words) == ""
}

func (a *Desktop) empty(c *u.Context) {
	u.Column(c).Grow(1).Center().Gap(12).Children(func() {
		u.Icon(c, iconSearch).FontSize(30).TextColor(muted)
		title(c, "没有找到照片").FontSize(18)
		if a.only {
			if u.Button(c, "退出仅看已选").Clicked() {
				a.toggleOnly()
			}
		} else if a.query.Text != "" || len(a.query.Terms) > 0 {
			label(c, "试试更短的文件名或关键词。")
			if u.Button(c, "清除搜索").Clicked() {
				a.clearSearch()
			}
		} else if hasFilters(a.query) {
			if u.Button(c, "清除筛选").Clicked() {
				a.resetScopeFilters()
			}
		} else if a.query.Directory != "" {
			label(c, "检查目录里是否有 ARW、DNG 或 JPEG。")
			if u.Button(c, "包含子目录并重新读取").Clicked() {
				a.recursive = true
				a.importDir(a.query.Directory)
			}
		} else if a.query.AlbumID != 0 {
			label(c, "在图库中选择照片，打开「整理与信息」加入相册。")
		}
		if quiet(c, "显示全部照片", false).Clicked() {
			a.browse(cat.Query{})
		}
	})
}
