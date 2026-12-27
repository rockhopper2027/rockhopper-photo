package ui

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	cat "autophoto/internal/adapters/catalog"
	u "github.com/egoist/mygo/ui"
)

const sidebarWidth = 208
const inspectorWidth = 288

func sideLink(c *u.Context, icon *u.SVG, name string, active bool, count string) u.Element {
	return flatButton(c, name, active).Justify(u.Start).Height(36).Gap(10).PaddingX(10).Children(func() {
		if icon != nil {
			u.Icon(c, icon).FontSize(17)
		}
		u.Text(c, name).SingleLine().MinWidth(0).Grow(1).FontSize(14)
		if count != "" {
			label(c, count)
		}
	})
}
func (a *Desktop) sidebar(c *u.Context) {
	q := a.query
	base := !a.only && a.smartID == 0
	global := base && q.Directory == "" && q.AlbumID == 0 && q.IDs == nil && q.Since.IsZero() && q.Until.IsZero()
	title := a.scopeTitle()
	u.Column(c.Key("sidebar")).Width(sidebarWidth).Background(panel).Border(1, line).BorderWidth(0, 1, 0, 0).Children(func() {
		u.Scroll(c).Grow(1).MinHeight(0).Padding(18, 13).Gap(3).Children(func() {
			label(c, "图库").Margin(0, 10, 7)
			if sideLink(c, iconLibrary, "全部照片", global && title == "全部照片", "").Clicked() {
				a.browse(cat.Query{})
			}
			if sideLink(c, iconPicked, "仅看已选", a.only, fmt.Sprint(a.selection.Len())).Disabled(a.selection.Len() == 0 && !a.only).Clicked() {
				a.toggleOnly()
			}
			if sideLink(c, iconStar, "四星及以上", global && title == "四星及以上", "").Clicked() {
				a.browse(cat.Query{MinStars: 4})
			}
			if sideLink(c, iconFlag, "必选", global && title == "必选", "").Clicked() {
				a.browse(cat.Query{Flag: "必选"})
			}
			if sideLink(c, iconExport, "已交付", global && title == "已交付", "").Clicked() {
				yes := true
				a.browse(cat.Query{Exported: &yes})
			}
			if a.emptyLibrary() && len(a.albums) == 0 && len(a.smartAlbums) == 0 {
				return
			}
			row(c).Height(30).MarginTop(20).PaddingX(9).Children(func() {
				label(c, "文件夹")
				spacer(c)
				if q.Directory != "" && symbol(c, iconRefresh, "刷新此目录", false).Size(28, 28).Disabled(a.importing).Clicked() {
					a.importDir(q.Directory)
				}
				symbol(c, iconMore, "导入选项", false).Size(28, 28).PopoverMenuButton(func(m *u.Menu) {
					if m.Item("包含子目录").Checked(a.recursive).Disabled(a.importing).Chosen() {
						a.recursive = !a.recursive
						if q.Directory != "" {
							a.importDir(q.Directory)
						}
					}
					if m.Item("打开照片").Disabled(a.importing).Chosen() {
						a.choosePhotos()
					}
					if m.Item("选择照片目录").Disabled(a.importing).Chosen() {
						a.choose("选择照片目录", true, a.importDir)
					}
				})
			})
			for _, dir := range a.prefs.Folders {
				if sideLink(c.Key(dir), iconFolder, filepath.Base(dir), base && q.Directory == dir && q.Since.IsZero(), "").Tooltip(dir).Clicked() {
					a.browse(cat.Query{Directory: dir, RecursiveDirectory: slices.Contains(a.prefs.RecursiveFolders, dir)})
				}
			}
			if len(a.prefs.Folders) == 0 && sideLink(c, iconAdd, "选择目录", false, "").Clicked() {
				a.choose("选择照片目录", true, a.importDir)
			}
			a.loadGroups()
			if len(a.dates) > 0 || len(a.events) > 0 {
				label(c, "拍摄时间").Margin(20, 10, 7)
				a.groupLinks(c, iconDate, "按日期", a.dates, &a.expandedDates)
				a.groupLinks(c, iconTime, "最近事件", a.events, &a.expandedEvents)
			}
			a.loadSmartAlbums()
			row(c).Height(30).MarginTop(20).PaddingX(9).Children(func() {
				label(c, "相册")
				spacer(c)
				if symbol(c, iconAdd, "新建相册", false).Size(28, 28).Clicked() {
					a.albumForm = "新建相册"
					a.album = ""
				}
			})
			for _, id := range slices.Sorted(maps.Keys(a.albums)) {
				if sideLink(c.Key(id), iconPhoto, a.albums[id], base && q.AlbumID == id, "").Clicked() {
					a.browse(cat.Query{AlbumID: id})
				}
			}
			for _, album := range a.smartAlbums {
				row(c.Key(fmt.Sprint("smart", album.ID))).Gap(2).Children(func() {
					if sideLink(c, iconLayers, album.Name, !a.only && a.smartID == album.ID, "").Grow(1).MinWidth(0).Tooltip(album.Name).Clicked() {
						a.browse(album.Query)
						a.smartID = album.ID
					}
					if symbol(c, iconClose, "移除智能相册", false).Size(26, 26).Clicked() {
						a.askFor("移除智能相册", "移除「"+album.Name+"」？照片仍保留在图库中。", func() {
							if err := a.w.Library.DeleteSmartAlbum(a.ctx, album.ID); err != nil {
								a.notice = err.Error()
								return
							}
							a.smartLoaded = false
							if album.ID == a.smartID {
								a.smartID = 0
							}
						})
					}
				})
			}
			if !a.only && sideLink(c, iconLayers, "保存为智能相册", false, "").Tooltip("保存当前查询，自动收录符合条件的照片").Clicked() {
				a.albumForm = "保存为智能相册"
				a.smartName = ""
			}
		})
		if a.emptyLibrary() {
			return
		}
		rule(c)
		row(c).Height(52).PaddingX(16).Gap(4).Children(func() {
			if symbol(c, iconUndo, "撤销上次整理", false).Tooltip("撤销整理   Ctrl + Z").Clicked() {
				a.undoFrame()
			}
			spacer(c)
			if a.importing {
				label(c, "正在索引…").TextColor(accent)
			} else if a.total > 0 {
				label(c, fmt.Sprintf("已识别 %d / %d", a.recognized, a.total)).Tooltip("当前范围内已有本地识别记录的照片")
			}
		})
	})
}
func (a *Desktop) groupLinks(c *u.Context, icon *u.SVG, name string, groups []cat.OrganizationGroup, expanded *bool) {
	if len(groups) == 0 {
		return
	}
	button := flatButton(c, name, false).Height(36).Justify(u.Start).Gap(10).PaddingX(10)
	button.Children(func() {
		u.Icon(c, icon).FontSize(17)
		u.Text(c, name).Grow(1)
		arrow := iconRight
		if *expanded {
			arrow = iconDown
		}
		u.Icon(c, arrow).FontSize(14)
	})
	if button.Clicked() {
		*expanded = !*expanded
	}
	if !*expanded {
		return
	}
	for n, g := range groups {
		if sideLink(c.Key(fmt.Sprint(name, n)), nil, g.Label, a.query.Since.Equal(g.Query.Since) && a.query.Until.Equal(g.Query.Until), fmt.Sprint(g.Count)).MarginStart(14).Height(31).Tooltip(g.Label).Clicked() {
			a.browse(g.Query)
		}
	}
}
func (a *Desktop) albumDialog(c *u.Context) {
	open := true
	smart := a.albumForm == "保存为智能相册"
	dialog(c, &open, a.albumForm, func() {
		name := &a.album
		if smart {
			name = &a.smartName
			label(c, "保留当前筛选条件，图库更新后自动匹配。")
		} else {
			label(c, fmt.Sprintf("将已选的 %d 张照片加入新相册。", a.selection.Len()))
		}
		input := u.TextInput(c, name).AutoFocus().Placeholder("相册名称").Height(38)
		row(c).Children(func() {
			spacer(c)
			if u.Button(c, "取消").Clicked() {
				open = false
			}
			blank := strings.TrimSpace(*name) == ""
			if primary(c, nil, "保存").Disabled(blank).Clicked() || (input.Submitted() && !blank) {
				if smart {
					a.saveSmartAlbum()
				} else {
					n, list := strings.TrimSpace(*name), ids(a.chosen())
					a.work(func() error {
						var err error
						if len(list) == 0 {
							_, err = a.w.Library.CreateAlbum(a.ctx, n)
						} else {
							err = a.w.Library.CreateCollection(a.ctx, n, list)
						}
						if err != nil {
							return err
						}
						a.post(func() { a.reload(); a.flash("已创建相册「" + n + "」") })
						return nil
					})
				}
				open = false
			}
		})
	})
	if !open {
		a.albumForm = ""
	}
}
