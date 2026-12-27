// Package ui owns native view state. Background work only posts immutable
// results to the main loop, where stale query generations are discarded.
package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	bg        = u.Hex("#131416")
	canvas    = u.Hex("#0e0f11")
	secondary = u.Hex("#c1c3c7")
	panel     = u.Hex("#1a1b1e")
	raised    = u.Hex("#25272b")
	line      = u.Hex("#33353a")
	muted     = u.Hex("#a0a4ab")
	ink       = u.Hex("#f2f3f5")
	accent    = u.Hex("#f3bc79")
	tint      = u.Hex("#393027")
)

const (
	gallery  = "照片库"
	studio   = "创作空间"
	tasks    = "任务中心"
	settings = "设置"
	viewer   = "查看器"
)

type Desktop struct {
	helpOpen    bool
	taskDetails int64
	pagingState
	studioState
	libraryState
	restoreChat bool
	narrow      bool
	sheet       *exportSheet
	submitting  bool
	planID      int64

	sourceJob                     int64
	taskSources                   map[int64]source
	fileFilter                    string
	focusSearch                   bool
	editing, sidebarHidden        bool
	noticeUntil                   time.Time
	briefNotice                   string
	importing                     bool
	returnPage                    string
	settingsTab                   string
	modalTitle                    string
	albumForm                     string
	expandedDates, expandedEvents bool
	expandedEvidence              bool
	resumeAfterSetup              bool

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
	grid                                     photoGrid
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
	detail                                   detailPoint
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
	t.AccentHover = u.Hex("#ffce92")
	t.AccentPressed = u.Hex("#dfa566")
	t.InactiveAccent = accent
	t.Selection = u.Hex("#76522f")
	t.Scrollbar = u.Hex("#505257")
	t.ScrollbarWidth = 4
	t.FocusRingWidth = 1.5
	t.TooltipDelay = 420 * time.Millisecond
	t.Text = ink
	t.TextMuted = muted
	t.Border = line
	t.Focus = accent
	t.Radius = 7
	t.FontSize = 14
	a := &Desktop{w: w, ctx: ctx, theme: &t, page: gallery, pos: -1, pictures: map[string]*picture{}, approvals: map[string]bool{}, trialCount: "试色 1 张", prefs: w.Preferences()}
	a.grid.anchor = -1
	a.thumbSize = a.prefs.ThumbnailSize
	if !slices.Contains(thumbSizes, a.thumbSize) {
		a.thumbSize = "中"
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
func (a *Desktop) ask(msg string, confirm func()) { a.askFor("确认操作", msg, confirm) }
func (a *Desktop) askFor(name, msg string, confirm func()) {
	a.modalTitle, a.confirm, a.accept = name, msg, confirm
}
func (a *Desktop) flash(msg string) {
	a.notice, a.briefNotice = msg, msg
	a.noticeUntil = time.Now().Add(4 * time.Second)
}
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
	if a.importing {
		a.notice = "正在读取照片，请稍后再加入新目录"
		return
	}
	if info, err := os.Stat(path); (err != nil || !info.IsDir()) && !slices.Contains(a.prefs.Folders, path) {
		a.notice = "无法打开照片目录，请检查路径或磁盘连接"
		return
	}
	a.notice = ""
	a.importing = true
	a.wizard = false
	a.browse(cat.Query{Directory: path, RecursiveDirectory: a.recursive})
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
				a.post(func() {
					if a.query.Directory == path && a.page == gallery {
						a.reload()
					}
				})
			}
		})
		if err != nil {
			a.post(func() { a.importing = false; a.reload() })
			return err
		}
		a.post(func() {
			a.importing = false
			a.groupsLoaded = false
			if err := a.rememberFolder(path, recursive); err != nil {
				a.notice = err.Error()
				a.reload()
				return
			}
			summary := fmt.Sprintf("已加入 %d 张", result.Added)
			if result.Updated > 0 {
				summary += fmt.Sprintf("   ·   已更新 %d 张", result.Updated)
			}
			if result.Duplicates > 0 {
				summary += fmt.Sprintf("   ·   已在图库 %d 张", result.Duplicates)
			}
			if result.Damaged+result.Missing > 0 {
				a.notice = fmt.Sprintf("%s   ·   无法读取 %d 张，缺失 %d 张", summary, result.Damaged, result.Missing)
			} else if a.page == gallery && a.query.Directory == path {
				a.flash(summary)
			}
			a.reload()
		})
		return nil
	})
}

// Store the recursive choice with the folder rather than applying the last
// import mode to every folder when the user switches between shoots.
func (a *Desktop) rememberFolder(path string, recursive bool) error {
	p := a.prefs
	p.Guided = true
	if !slices.Contains(p.Folders, path) {
		p.Folders = append(slices.Clone(p.Folders), path)
	}
	if recursive != slices.Contains(p.RecursiveFolders, path) {
		p.RecursiveFolders = slices.Clone(p.RecursiveFolders)
		if recursive {
			p.RecursiveFolders = append(p.RecursiveFolders, path)
		} else {
			p.RecursiveFolders = slices.DeleteFunc(p.RecursiveFolders, func(dir string) bool { return dir == path })
		}
	}
	if err := a.w.Set(p); err != nil {
		return err
	}
	a.prefs = p
	return nil
}

func (a *Desktop) show(q cat.Query) {
	if q.IDs == nil || !slices.Equal(q.IDs, a.query.IDs) {
		a.clearRoster()
	}
	if a.page == viewer {
		a.nav(gallery)
	}
	a.immersive = false
	a.page = gallery
	if q.Directory != "" {
		a.recursive = q.RecursiveDirectory
	}
	a.selection.Clear()
	a.picked = nil
	a.only = false
	a.smartID = 0
	a.searchFocused = false
	a.details, a.editing, a.filters = false, false, false
	a.grid.focus = !a.chat
	a.replaceResults(q)
	a.syncFilters()
}

// Searching and sorting replace the visible results, not the working set.
func (a *Desktop) replaceResults(q cat.Query) {
	a.rememberSelection()
	a.grid.reset()
	a.pos = -1
	a.enterPage = 0
	a.expandedEvidence = false
	a.extraHits = nil
	a.scopeChoice = ""
	a.query = q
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
		q = cat.Query{IDs: ids(a.chosen()), Sort: q.Sort, Limit: pageSize, Offset: q.Offset}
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
					basis[h.Photo.ID] = map[string]string{"filename": "文件名", "manual tags": "人工标签", "model description, tags or evidence": "模型建议或描述 · 待核对", "local fields": "本地字段"}[h.Basis]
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
			if current := a.current(); current.ID != 0 {
				previous := a.pos
				a.pos = slices.IndexFunc(photos, func(p cat.Photo) bool { return p.ID == current.ID })
				if a.pos < 0 && a.page == viewer && len(a.pair) == 0 {
					if len(photos) == 0 && q.Offset == 0 {
						a.nav(gallery)
					} else {
						a.pos = min(previous, len(photos)-1)
					}
					a.full = false
					a.x, a.y = 0, 0
				}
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
				a.query.Offset = max(0, matched-1) / pageSize * pageSize
				if a.page == viewer {
					a.enterPage = -1
				}
				a.queryPending = true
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
	if a.only && a.selection.Len() == 0 {
		return nil
	}
	if a.selection.Len() == 0 {
		return a.photos
	}
	return a.chosen()
}
func (a *Desktop) scopeLabel() string {
	if a.page == viewer && a.current().ID != 0 {
		return "当前照片"
	}
	if a.selection.Len() > 0 {
		return fmt.Sprintf("已选 %d 张", a.selection.Len())
	}
	return a.pageLabel()
}
func (a *Desktop) pageLabel() string {
	if a.matched > len(a.photos) {
		return fmt.Sprintf("本页 %d 张", len(a.photos))
	}
	return fmt.Sprintf("结果 %d 张", len(a.photos))
}
func (a *Desktop) nav(page string) {
	if page == settings {
		if a.page != settings {
			a.returnPage = a.page
			a.config.profile = a.prefs.Profile
			a.config.defaultReview = reviews[0]
			if a.prefs.ManualReview {
				a.config.defaultReview = reviews[1]
			}
		}
		a.page = settings
		a.notice = ""
		a.refreshConnections()
		a.usage()
		return
	}
	if a.page == viewer {
		if a.restoreChat && page == a.previous {
			a.chat = true
		}
		if page == gallery && a.followCurrent && a.selection.Len() == 1 && a.current().ID != 0 {
			a.selectFrame(a.pos, 0)
		}
		a.viewerEdit, a.showCamera, a.followCurrent = false, false, false
	}
	a.restoreChat = false
	a.page = page
	a.returnPage = ""
	a.resumeAfterSetup = false
	a.filters = false
	a.notice = ""
	if page == gallery {
		a.grid.focus = !a.chat
		if a.previous == gallery && a.pos >= 0 {
			a.grid.ScrollIntoView(a.pos)
		}
	}
	a.viewRefs = nil
	a.pair = nil
	a.immersive = false
	if page == tasks || page == studio {
		a.matchStyle = nil
		if page == studio && a.narrow && a.job().State == jobs.Consent {
			a.closeChat()
		}
		a.refreshJobs()
	}

}
func short(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

var mark = u.MustParseSVG([]byte(`<svg width="36" height="36" viewBox="0 0 36 36"><g fill="#f3bc79"><path d="M18 1a17 17 0 0 1 13 6H14zM32 9a17 17 0 0 1 2 15L24 9zM33 26a17 17 0 0 1-13 9l9-15zM17 35A17 17 0 0 1 5 29h17zM4 27A17 17 0 0 1 2 12l10 15zM3 10A17 17 0 0 1 16 1L7 16z"/></g></svg>`))
