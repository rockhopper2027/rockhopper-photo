// Package ui owns native view state. Background work only posts immutable
// results to the main loop, where stale query generations are discarded.
package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	"autophoto/internal/app"
	"autophoto/internal/app/agent"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"github.com/egoist/mygo"
	u "github.com/egoist/mygo/ui"
)

var (
	bg     = u.Hex("#141516")
	panel  = u.Hex("#1c1e20")
	raised = u.Hex("#26292b")
	line   = u.Hex("#34373a")
	muted  = u.Hex("#a3a8ac")
	ink    = u.Hex("#f3f3ef")
	accent = u.Hex("#ffb178")
	tint   = u.Hex("#41322a")
)

const (
	gallery  = "照片库"
	studio   = "创作空间"
	tasks    = "任务中心"
	settings = "设置"
	viewer   = "查看器"
)

type Desktop struct {
	pagingState
	studioState
	libraryState
	submitting bool
	planID     int64

	sourceJob   int64
	taskSources map[int64]source
	fileFilter  string
	composing   bool

	matched      int
	queryPending bool
	tidy         *time.Timer

	planParent                               int64
	decisions                                map[int64]jobs.Selection
	jobGeneration                            int
	postUpdate                               func(func())
	viewRefs                                 []domain.Ref
	ctx                                      context.Context
	w                                        *app.Workspace
	win                                      *mygo.Window
	wg                                       sync.WaitGroup
	theme                                    *u.Theme
	page, previous, notice                   string
	confirm                                  string
	accept                                   func()
	grid                                     u.GridState
	selection                                u.Selection[int64]
	pos                                      int
	photos                                   []cat.Photo
	albums                                   map[int64]string
	query                                    cat.Query
	back                                     []cat.Query
	words, sort, format, orientation, rating string
	tag, album, filterTag, camera            string
	since, until, flag, edited               string
	total, recognized                        int
	evidence                                 cat.SearchResult
	basis                                    map[int64]string
	only, details, filters                   bool
	generation                               int
	cancelQuery                              context.CancelFunc
	rec                                      cat.Recognition
	recordID                                 int64
	pictures                                 map[string]*picture
	frame                                    uint64
	loading                                  int
	compare, full, immersive                 bool
	x, y                                     float32
	pair                                     []source
	currentJob                               int64
	jobs                                     []jobs.Job
	prefs                                    app.Preferences
	connections                              []api.Connection
	config                                   form
	prompt, partial                          string
	messages                                 []app.Message
	chat, focus, responding                  bool
	approvals                                map[string]bool
	proposals                                []agent.Proposal
	proposed                                 []domain.Ref
	planText                                 string
	scopeChoice                              string
	trialCount                               string
	chatCancel                               context.CancelFunc
}

func New(ctx context.Context, w *app.Workspace) *Desktop {
	t := *u.DarkTheme()
	t.Background = bg
	t.Surface = raised
	t.SurfaceHover = u.Hex("#393c3f")
	t.SurfacePressed = tint
	t.Accent = accent
	t.AccentText = bg
	t.Text = ink
	t.TextMuted = muted
	t.Border = line
	t.Focus = accent
	t.Radius = 6
	t.FontSize = 14
	a := &Desktop{w: w, ctx: ctx, theme: &t, page: gallery, pos: -1, pictures: map[string]*picture{}, approvals: map[string]bool{}, trialCount: "试色 1 张", prefs: w.Preferences()}
	a.grid.Selected = &a.pos
	a.grid.Selection = &a.selection
	a.grid.Key = func(i int) any {
		if i >= 0 && i < len(a.photos) {
			return a.photos[i].ID
		}
		return int64(-1)
	}
	a.grid.Label = func(i int) string {
		if i >= 0 && i < len(a.photos) {
			return a.photos[i].Name
		}
		return ""
	}
	a.initStudio()
	a.resetFilters()
	a.resetForm()
	return a
}
func (a *Desktop) Start(win *mygo.Window, dir string) {
	a.win = win
	a.wizard = !a.prefs.Guided && len(a.prefs.Folders) == 0 && dir == ""
	a.postUpdate = win.Update
	a.w.Jobs.Notify = func() { a.post(func() { a.refreshJobs() }) }
	a.reload()
	a.refreshJobs()
	a.refreshMessages()
	a.refreshConnections()
	if dir != "" {
		a.importDir(dir)
	}
}
func (a *Desktop) Wait() {
	if a.tidy != nil {
		a.tidy.Stop()
	}
	a.wg.Wait()
}
func (a *Desktop) post(fn func()) {
	if a.ctx.Err() == nil && a.postUpdate != nil {
		a.postUpdate(fn)
	}
}
func (a *Desktop) work(fn func() error) {
	a.wg.Go(func() {
		if err := fn(); err != nil && !errors.Is(err, context.Canceled) {
			a.post(func() { a.notice = err.Error() })
		}
	})
}
func (a *Desktop) ask(msg string, confirm func()) { a.confirm = msg; a.accept = confirm }
func (a *Desktop) choose(title string, dir bool, next func(string)) {
	a.work(func() error {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: dir, CreateDirectories: dir, Parent: a.win})
		if err == nil && len(paths) > 0 {
			a.post(func() { next(paths[0]) })
		}
		return err
	})
}
func (a *Desktop) importDir(dir string) {
	path, err := filepath.Abs(dir)
	if err != nil {
		a.notice = err.Error()
		return
	}
	a.notice = "正在本机索引 " + filepath.Base(path)
	if !slices.Contains(a.prefs.Folders, path) {
		a.prefs.Folders = append(a.prefs.Folders, path)
		if err = a.w.Set(a.prefs); err != nil {
			a.notice = err.Error()
			return
		}
	}
	a.show(cat.Query{Directory: path, RecursiveDirectory: a.recursive})
	recursive := a.recursive
	a.work(func() error {
		var last time.Time
		importer := a.w.Library.Import
		if recursive {
			importer = a.w.Library.ImportRecursive
		}
		result, err := importer(a.ctx, path, func(r cat.ImportResult) {
			if time.Since(last) > 400*time.Millisecond {
				last = time.Now()
				a.post(func() { a.notice = fmt.Sprintf("正在索引 · 已加入 %d 张", r.Added); a.reload() })
			}
		})
		if err != nil {
			a.post(a.reload)
			return err
		}
		a.post(func() {
			a.notice = fmt.Sprintf("已加入 %d 张 · 重复 %d · 更新 %d · 不可读取 %d · 缺失 %d", result.Added, result.Duplicates, result.Updated, result.Damaged, result.Missing)
			a.reload()
		})
		return nil
	})
}
func (a *Desktop) show(q cat.Query) {
	a.page = gallery
	a.grid.ScrollTo(0, u.Start)
	a.pos = -1
	a.selection.Clear()
	a.picked = nil
	a.enterPage = 0
	a.only = false
	a.details = false
	a.scopeChoice = ""
	a.query = q
	a.syncFilters()
	a.queryPending = true
	a.photos = nil
	a.evidence = cat.SearchResult{}
	a.reload()
}
func (a *Desktop) reload() {
	if a.cancelQuery != nil {
		a.cancelQuery()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancelQuery = cancel
	a.generation++
	gen := a.generation
	q := a.query
	q.Limit = pageSize
	a.rememberSelection()
	if a.only {
		q.IDs = ids(a.chosen())
	}
	var offscreen []int64
	for id := range a.picked {
		offscreen = append(offscreen, id)
	}
	a.work(func() error {
		defer func() {
			if ctx.Err() == nil {
				a.post(func() {
					if a.generation == gen {
						a.queryPending = false
					}
				})
			}
		}()
		var refreshed []cat.Photo
		var err error
		if len(offscreen) > 0 {
			refreshed, err = a.w.Library.List(ctx, cat.Query{IDs: offscreen, Limit: -1})
			if err != nil {
				return err
			}
		}
		albums, err := a.w.Library.ListAlbums(ctx)
		if err != nil {
			return err
		}
		var photos []cat.Photo
		var evidence cat.SearchResult
		basis := map[int64]string{}
		total, recognized, err := a.w.Library.Count(ctx, q)
		if err != nil {
			return err
		}
		matched := total
		if q.Text != "" || len(q.Terms) > 0 {
			q.MatchesOnly = true
			evidence, err = a.w.Library.Search(ctx, q)
			matched = evidence.Counts[cat.Match]
			for _, h := range evidence.Hits {
				if h.Evidence == cat.Match {
					photos = append(photos, h.Photo)
					basis[h.Photo.ID] = map[string]string{"manual tags": "人工标签", "model description, tags or evidence": "模型建议或描述 · 待核对", "local fields": "本地字段"}[h.Basis]
				}
			}
		} else {
			photos, err = a.w.Library.List(ctx, q)
		}
		if err != nil {
			return err
		}
		a.post(func() {
			if gen != a.generation {
				return
			}
			if q.IDs != nil && q.Sort == "" {
				positions := map[int64]int{}
				for k, id := range q.IDs {
					positions[id] = k
				}
				slices.SortStableFunc(photos, func(x, y cat.Photo) int { return positions[x.ID] - positions[y.ID] })
			}
			if a.current().ID != 0 {
				oldID := a.current().ID
				a.pos = slices.IndexFunc(photos, func(p cat.Photo) bool { return p.ID == oldID })
			}
			for _, p := range refreshed {
				if old, ok := a.picked[p.ID]; ok && old.photo.Revision == p.Revision {
					old.photo = p
					a.picked[p.ID] = old
				}
			}
			a.photos = photos
			if a.page == viewer && a.enterPage != 0 && len(photos) > 0 {
				a.pos = 0
				if a.enterPage < 0 {
					a.pos = len(photos) - 1
				}
				a.full = false
				a.x, a.y = 0, 0
				a.grid.ScrollIntoView(a.pos)
			}
			a.enterPage = 0
			a.matched = matched
			a.queryPending = false
			if a.query.Offset >= matched && a.query.Offset > 0 {
				a.query.Offset = 0
				a.reload()
				return
			}

			a.evidence = evidence
			a.total = total
			a.recognized = recognized
			a.albums = albums
			a.basis = basis
			if a.pos >= len(photos) {
				a.pos = -1
			}
			a.recordID = 0
		})
		return nil
	})
}
func (a *Desktop) current() cat.Photo {
	if a.pos >= 0 && a.pos < len(a.photos) {
		return a.photos[a.pos]
	}
	return cat.Photo{}
}
func (a *Desktop) scope() []cat.Photo {
	if a.page == viewer && a.current().ID != 0 {
		return []cat.Photo{a.current()}
	}
	if a.selection.Len() == 0 || a.scopeChoice == "结果" {
		return a.photos
	}
	return a.chosen()
}
func (a *Desktop) scopeLabel() string {
	if a.page == viewer && a.current().ID != 0 {
		return "当前照片"
	}
	if a.selection.Len() > 0 && a.scopeChoice != "结果" {
		return fmt.Sprintf("已选 %d 张", a.selection.Len())
	}
	if a.matched > len(a.photos) {
		return fmt.Sprintf("本页 %d 张", len(a.photos))
	}
	return fmt.Sprintf("结果 %d 张", len(a.photos))
}
func (a *Desktop) nav(page string) {
	a.page = page
	a.viewRefs = nil
	a.pair = nil
	a.immersive = false
	if page == tasks || page == studio {
		a.refreshJobs()
	}
	if page == settings {
		a.refreshConnections()
		a.usage()
	}
}
func row(c *u.Context) u.Element             { return u.Row(c).Gap(8).AlignItems(u.Center) }
func label(c *u.Context, v string) u.Element { return u.Text(c, v).FontSize(12).TextColor(muted) }
func title(c *u.Context, v string) u.Element { return u.Text(c, v).FontSize(20) }
func spacer(c *u.Context)                    { u.Box(c).Grow(1) }
func quiet(c *u.Context, name string, active bool) u.Element {
	b := u.Button(c, name).Border(0, line).Height(32).PaddingX(12)
	if active {
		b.Background(tint).TextColor(accent)
	} else if !b.Hovered() {
		b.Background(u.RGBA(0, 0, 0, 0)).TextColor(muted)
	}
	return b
}
func (a *Desktop) View(c *u.Context) {
	c.SetTheme(a.theme)
	a.frame++
	if c.Shortcut(u.Ctrl, u.KeyK) {
		a.focus = true
		a.immersive = false
	}
	if c.Shortcut(0, u.KeyEscape) {
		switch {
		case a.confirm != "":
			a.confirm = ""
			a.accept = nil
		case a.immersive:
			a.immersive = false
		case a.page == viewer:
			a.nav(a.previous)
		case a.chat:
			a.chat = false
		default:
			a.selection.Clear()
			if a.only {
				a.only = false
				a.reload()
			}
			a.details = false
		}
	}
	u.Column(c).Fill().Background(bg).Children(func() {
		if !a.immersive {
			row(c).Height(62).PaddingX(20).Gap(12).Background(panel).Children(func() {
				u.Image(c, mark).Size(30, 30)
				u.Text(c, "Auto Photo").Bold().FontSize(18).MarginEnd(32)
				for _, p := range []string{gallery, studio} {
					if quiet(c, p, a.page == p).Clicked() {
						a.nav(p)
					}
				}
				spacer(c)
				if len(a.jobs) > 0 && a.jobs[0].State == jobs.Running {
					label(c, a.jobs[0].Stage).TextColor(accent)
				}
				if a.page == gallery && !a.wizard && a.matched > len(a.photos) && !a.only {
					if quiet(c, fmt.Sprintf("选中全部 %d 张", a.matched), false).Disabled(a.queryPending).Clicked() {
						a.selectResults()
					}
				}
				if quiet(c, tasks, a.page == tasks).Clicked() {
					a.nav(tasks)
				}
				if quiet(c, "设置", a.page == settings).Clicked() {
					a.nav(settings)
				}
				if u.PrimaryButton(c, "＋  加入目录").Height(34).Clicked() {
					a.choose("选择照片目录", true, a.importDir)
				}
			})
		}
		u.Row(c).AlignItems(u.Stretch).Grow(1).MinHeight(0).Children(func() {
			u.Column(c).Grow(1).MinWidth(0).Clip().Children(func() {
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
						a.firstUse(c)
					} else {
						a.library(c)
					}
				}
			})
			if a.chat && !a.immersive {
				a.chatPanel(c)
			}
		})
		if !a.immersive {
			if a.confirm != "" {
				row(c).Padding(12, 20).Background(tint).Children(func() {
					u.Text(c, a.confirm).Grow(1).MinWidth(0).FontSize(13)
					if u.Button(c, "取消").Clicked() {
						a.confirm = ""
						a.accept = nil
					}
					if u.PrimaryButton(c, "确认").Clicked() && a.accept != nil {
						fn := a.accept
						a.accept = nil
						a.confirm = ""
						fn()
					}
				})
			} else if a.notice != "" {
				row(c).Padding(5, 20).Background(raised).Children(func() {
					u.Text(c, a.notice).FontSize(13).Grow(1).MinWidth(0)
					if quiet(c, "关闭", false).Clicked() {
						a.notice = ""
					}
				})
			}
			if a.page == gallery && !a.wizard && len(a.photos) > 0 && !a.chat {
				a.creativeBar(c)
			}
			a.composer(c)
		}
	})
	a.trim()
	if a.win != nil {
		if a.tidy == nil {
			a.tidy = time.AfterFunc(3*time.Second, debug.FreeOSMemory)
		} else {
			a.tidy.Reset(3 * time.Second)
		}
	}
}
func short(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

var mark = u.MustParseSVG([]byte(`<svg width="36" height="36" viewBox="0 0 36 36"><g fill="#ffb178"><path d="M18 1a17 17 0 0 1 13 6H14zM32 9a17 17 0 0 1 2 15L24 9zM33 26a17 17 0 0 1-13 9l9-15zM17 35A17 17 0 0 1 5 29h17zM4 27A17 17 0 0 1 2 12l10 15zM3 10A17 17 0 0 1 16 1L7 16z"/></g></svg>`))
