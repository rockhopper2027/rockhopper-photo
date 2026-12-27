package ui

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

func desktopJPEG(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	data, err := os.ReadFile("../adapters/rawtherapee/testdata/candidate.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func clickUI(t *testing.T, ui *u.Tester, label string) {
	t.Helper()
	if err := ui.Click(label); err != nil {
		t.Fatal(label, err, ui.Texts())
	}
}
func TestFirstDropOpensExactlyTheSelectedFiles(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	a.wizard = true
	a.photos = nil
	a.matched = 0
	tt := u.NewTester(a.View, 1040, 680)
	dir := t.TempDir()
	path := desktopJPEG(t, dir, "chosen.jpg")
	desktopJPEG(t, dir, "not-chosen.jpg")
	if !tt.HasText("打开照片") || !tt.HasText("选择照片目录") || tt.HasText("修图要求") {
		t.Fatal(tt.Texts())
	}
	if !tt.DropFiles(475, 281, path) {
		t.Fatal("drop not accepted")
	}
	wait(func() bool { return !a.importing && !a.queryPending && len(a.photos) == 1 })
	tt.Frame()
	if a.wizard || !a.prefs.Guided || len(a.prefs.Folders) != 0 || a.photos[0].Name != "chosen.jpg" || !tt.HasText("打开的照片") {
		t.Fatal(a.prefs, a.photos, tt.Texts())
	}
	if count, _, err := a.w.Library.Count(a.ctx, cat.Query{}); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if a.w.Client.Meter.Snapshot().Calls != 0 {
		t.Fatal("drop triggered API traffic")
	}
}
func TestFolderImportAndPreferences(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	a.wizard = true
	a.photos = nil
	tt := u.NewTester(a.View, 1040, 680)
	dir := t.TempDir()
	sub := filepath.Join(dir, "day two")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	desktopJPEG(t, dir, "one.jpg")
	desktopJPEG(t, sub, "two.jpg")
	clickUI(t, tt, "包含子目录")
	if !tt.DropFiles(470, 312, dir) {
		t.Fatal("drop folder")
	}
	wait(func() bool { return !a.importing && !a.queryPending && len(a.photos) == 2 })
	tt.Frame()
	if a.wizard || !a.query.RecursiveDirectory || !tt.HasText("two.jpg") {
		t.Fatal(tt.Texts())
	}
	clickUI(t, tt, "缩略图大小")
	clickUI(t, tt, "缩略图 · 大")
	clickUI(t, tt, "设置")
	clickUI(t, tt, "风格偏好")
	a.config.defaultReview = reviews[1]
	a.config.profile.Notes = "暖中带冷"
	clickUI(t, tt, "保存为默认")
	a2 := New(a.ctx, a.w)
	if !slices.Contains(a2.prefs.RecursiveFolders, dir) || a2.thumbSize != "大" || a2.review != reviews[1] || a2.style.Notes != "暖中带冷" {
		t.Fatal(a2.prefs, a2.thumbSize, a2.review)
	}
	if err := a.rememberFolder(dir, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(a2.prefs.RecursiveFolders, dir) || len(a.w.Preferences().RecursiveFolders) > 0 {
		t.Fatal("folder state aliased")
	}
}
func TestLocalSearchAndEventBoundaries(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	desktopJPEG(t, dir, "city1.jpg")
	desktopJPEG(t, dir, "city2.jpg")
	desktopJPEG(t, dir, "city3.jpg")
	desktopJPEG(t, dir, "coast.jpg")
	if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Directory: dir})
	wait(func() bool { return !a.queryPending })
	tt := u.NewTester(a.View, 1040, 680)
	search := func(s string, count int) {
		t.Helper()
		tt.Key(u.Ctrl, u.KeyF)
		tt.Type(s)
		tt.Key(0, u.KeyEnter)
		wait(func() bool { return !a.queryPending })
		tt.Frame()
		if a.matched != count || a.words != s || a.query.Directory != dir || a.page != gallery {
			t.Fatal(s, a.query, a.matched, a.page, tt.Texts())
		}
	}
	search("city", 3)
	search("city2.jpg", 1)
	if a.basis[a.photos[0].ID] != "文件名" {
		t.Fatal(a.basis)
	}
	search("none", 0)
	clickUI(t, tt, "清除搜索")
	wait(func() bool { return !a.queryPending })
	if a.matched != 4 || a.query.Directory != dir {
		t.Fatal(a.query)
	}
	start := time.Date(2024, 10, 2, 18, 14, 32, 0, time.Local)
	a.query.Since = start
	a.query.Until = start.Add(time.Minute)
	a.syncFilters()
	a.words = "city"
	a.filter()
	wait(func() bool { return !a.queryPending })
	if !a.query.Since.Equal(start) || !a.query.Until.Equal(start.Add(time.Minute)) || a.filterError != "" {
		t.Fatal(a.query, a.filterError)
	}
}
func TestLiveSearchKeepsFocusAndBatch(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	for _, name := range []string{"a.jpg", "city1.jpg", "city2.jpg"} {
		desktopJPEG(t, dir, name)
	}
	if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Directory: dir, Sort: "name"})
	wait(func() bool { return !a.queryPending })
	tt := u.NewTester(a.View, 1040, 680)
	tt.Key(0, u.KeyRight)
	tt.Key(u.Ctrl, u.KeyF)
	tt.Type("city")
	tt.Advance(250 * time.Millisecond)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.matched != 2 || !tt.HasText("city2.jpg") {
		t.Fatal("typing did not search", tt.Texts())
	}
	if !tt.HasText("含本页外 1 张") {
		t.Fatal("hidden edit target not disclosed", tt.Texts())
	}
	tt.Type("2")
	tt.Advance(250 * time.Millisecond)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.matched != 1 || !tt.HasText("city2.jpg") || tt.HasText("city1.jpg") {
		t.Fatal("lost focus as matches changed", tt.Texts())
	}
	tt.Key(0, u.KeyEnter)
	tt.Key(u.Ctrl, u.KeySpace)
	clickUI(t, tt, "仅看已选")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.matched != 2 || !tt.HasText("a.jpg") || !tt.HasText("city2.jpg") || tt.HasText("city1.jpg") {
		t.Fatal("review must include earlier selection", tt.Texts())
	}
	tt.Key(0, u.KeyEscape)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	clickUI(t, tt, "清空搜索")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.matched != 3 || len(a.scope()) != 2 || a.query.Directory != dir || tt.HasText("上一步") {
		t.Fatal("search leaked into navigation history", tt.Texts())
	}
	tt.Key(u.Ctrl, u.KeyF)
	tt.Type("absent")
	tt.Advance(250 * time.Millisecond)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.matched != 0 || !tt.HasText("含本页外 2 张") {
		t.Fatal("no way to inspect hidden selection", tt.Texts())
	}
	clickUI(t, tt, "已选 2 张")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if !tt.HasText("a.jpg") || !tt.HasText("city2.jpg") {
		t.Fatal("could not review selection from empty results", tt.Texts())
	}
	tt.Key(u.Ctrl, u.KeyF)
	tt.Type("city")
	tt.Key(0, u.KeyEnter)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	tt.Key(u.Ctrl|u.Shift, u.KeyA)
	wait(func() bool { return a.selection.Len() == 3 })
	tt.Frame()
	if !tt.HasText("含本页外 1 张") || a.only || a.matched != 2 {
		t.Fatal("selecting results lost the earlier batch", tt.Texts())
	}
}

func TestPhotoRowAspectAndKeyboardNavigation(t *testing.T) {
	var photos []cat.Photo
	for n := 0; n < pageSize; n++ {
		photos = append(photos, cat.Photo{Width: []int{300, 450, 0, 245, 1900, 200}[n%6], Height: 300})
	}
	for _, width := range []float32{330, 611, 760, 920, 1068, 1680, 2976} {
		for _, target := range []float32{126, 182, 254} {
			rows := layoutPhotos(photos, width, target)
			next := 0
			for _, row := range rows {
				if row.height <= 0 || row.start != next || row.end <= row.start || row.end > len(photos) {
					t.Fatal(row)
				}
				var used float32
				for i := row.start; i < row.end; i++ {
					if i > row.start {
						used += photoGap
					}
					used += aspect(photos[i]) * row.height
				}
				if used > width+.01 || (row.end < len(photos) && math.Abs(float64(used-width)) > .01) {
					t.Fatal(row, used, width)
				}
				next = row.end
			}
			if next != len(photos) {
				t.Fatal("lost photos")
			}
			if down := vertical(photos, rows, 0, 1); down < rows[1].start || down >= rows[1].end {
				t.Fatal(down, rows[:2])
			}
		}
	}
	a := fixture(t)
	ui := u.NewTester(a.View, 1040, 680)
	ui.Key(0, u.KeyRight)
	ui.Key(u.Shift, u.KeyRight)
	if a.selection.Len() != 2 || a.current().ID != 2 {
		t.Fatal(a.current(), a.selection.Len())
	}
	ui.Key(0, u.KeySpace)
	if a.page != viewer {
		t.Fatal("space did not open photo")
	}
	ui.Key(0, u.KeyEscape)
	if a.selection.Len() != 2 {
		t.Fatal("lost selection")
	}
	ui.Key(0, u.KeyEscape)
	if a.selection.Len() != 0 || a.pos != -1 {
		t.Fatal("did not clear")
	}
}
func TestInspectingABatchDoesNotReplaceIt(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	for _, name := range []string{"frame1.jpg", "frame2.jpg", "frame3.jpg", "frame4.jpg"} {
		desktopJPEG(t, dir, name)
	}
	if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Sort: "name"})
	wait(func() bool { return !a.queryPending })
	tt := u.NewTester(a.View, 1040, 680)
	tt.Key(0, u.KeyRight)
	tt.Key(u.Shift, u.KeyRight)
	tt.Key(u.Shift, u.KeyRight)
	batch := ids(a.chosen())
	if len(batch) != 3 {
		t.Fatal(batch)
	}
	target, ok := tt.Find("frame2.jpg")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(target.X+target.W/2, target.Y+target.H/2)
	tt.ClickAt(target.X+target.W/2, target.Y+target.H/2)
	if a.page != viewer || a.current().Name != "frame2.jpg" || !slices.Equal(ids(a.chosen()), batch) {
		t.Fatal("inspecting a frame changed its batch", a.page, a.current(), ids(a.chosen()))
	}
	tt.Key(0, u.KeyE)
	if !tt.HasText("当前照片   ·   frame2.jpg") || len(a.scope()) != 1 || a.scope()[0].ID != batch[1] {
		t.Fatal("viewer would edit the wrong set", a.scope(), tt.Texts())
	}
	clickUI(t, tt, "设置模型连接")
	tt.Key(0, u.KeyEscape)
	if !tt.HasText("修图要求") || a.page != viewer {
		t.Fatal("lost photo on setup return", tt.Texts())
	}
	tt.Key(0, u.KeyEscape)
	tt.Key(0, u.KeyEscape)
	clickUI(t, tt, "已选 3 张")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	tt.Key(0, u.KeyRight)
	tt.Key(0, u.KeyRight)
	if !a.only || a.matched != 3 || !slices.Equal(ids(a.scope()), batch) {
		t.Fatal("moving changed the batch", ids(a.scope()))
	}
	tt.Key(u.Ctrl, u.KeySpace)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if !a.only || a.matched != 2 || tt.HasText("frame2.jpg") {
		t.Fatal("unselected frame still shown", tt.Texts())
	}
	tt.Key(0, u.KeyEscape)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.only || a.matched != 4 || !slices.Equal(ids(a.chosen()), []int64{batch[0], batch[2]}) {
		t.Fatal("escape discarded selection", a.only, a.matched, ids(a.chosen()))
	}
	clickUI(t, tt, "清除选择")
	if a.selection.Len() != 0 || a.pos != -1 {
		t.Fatal("explicit clear did not clear")
	}
	tt.Key(u.Ctrl, u.KeySpace)
	clickUI(t, tt, "已选 1 张")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	tt.Key(u.Ctrl, u.KeySpace)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.only || a.selection.Len() != 0 || a.matched != 4 || !tt.HasText("frame4.jpg") {
		t.Fatal("unchecking the last frame should restore the gallery", tt.Texts())
	}
}

func TestFilteredCullAndUndoFeedback(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	desktopJPEG(t, dir, "one.jpg")
	desktopJPEG(t, dir, "two.jpg")
	if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Sort: "name"})
	wait(func() bool { return !a.queryPending })
	tt := u.NewTester(a.View, 1040, 680)
	tt.Key(u.Ctrl, u.KeyZ)
	if !tt.HasText("没有可撤销的整理操作") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, u.KeyEnter)
	clickUI(t, tt, "自动前进")
	tt.Key(0, u.KeyP)
	if a.current().Name != "two.jpg" {
		t.Fatal("auto-advance failed")
	}
	tt.Key(u.Ctrl, u.KeyZ)
	wait(func() bool { return a.current().Name == "one.jpg" && a.current().Flag == "" })
	tt.Frame()
	tt.Key(0, u.Key5)
	tt.Key(0, u.KeyEscape)
	clickUI(t, tt, "四星及以上")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	tt.Key(0, u.KeyEnter)
	tt.Key(0, u.Key0)
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	if a.page != gallery || a.matched != 0 || a.selection.Len() != 0 || tt.HasText("one.jpg") {
		t.Fatal("rating left stale match", tt.Texts())
	}
}

func TestStudioRosterAndLocalProtection(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		desktopJPEG(t, dir, name)
	}
	if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Sort: "name"})
	wait(func() bool { return !a.queryPending })
	tt := u.NewTester(a.View, 1040, 680)
	clickUI(t, tt, "本地初筛")
	wait(func() bool { return a.job().State == jobs.Done && !a.submitting })
	tt.Frame()
	j := a.job()
	tt.Key(0, u.KeyP)
	clickUI(t, tt, "保护画幅")
	tt.Key(0, u.KeyRight)
	tt.Key(0, u.KeyX)
	tt.Key(u.Ctrl, u.KeyZ)
	if a.photoID != j.Items[1].ID || a.choices(j.ID).Ref(j.Items[1]).Pick == "排除" {
		t.Fatal(a.photoID)
	}
	clickUI(t, tt, "查看入选 1 张")
	wait(func() bool { return !a.queryPending && len(a.photos) == 1 })
	tt.Frame()
	if !tt.HasText("a.jpg") || tt.HasText("b.jpg") || a.rosterLabels[j.Items[0].ID] != "必选" {
		t.Fatal(tt.Texts())
	}
	refs := a.actionRefs(a.scope())
	if len(refs) != 1 || !refs[0].Protect || refs[0].Pick != "必选" || refs[0].ID != j.Items[0].ID {
		t.Fatal(refs)
	}
	clickUI(t, tt, "返回选片")
	tt.Key(0, u.KeyP)
	wait(func() bool { return !a.queryPending })
	if a.matched != 2 || len(a.query.IDs) != 2 {
		t.Fatal("stale roster", a.matched, a.query)
	}
	tt.Frame()
	clickUI(t, tt, "全部 3 张")
	wait(func() bool { return !a.queryPending })
	tt.Frame()
	tt.Key(0, u.KeyHome)
	tt.Key(0, u.KeyX)
	if a.rosterLabels[j.Items[0].ID] != "排除" {
		t.Fatal("flag did not follow task")
	}
	tt.Key(u.Ctrl, u.KeyZ)
	if a.rosterLabels[j.Items[0].ID] != "必选" {
		t.Fatal("wrong undo target")
	}
	photo, err := a.w.Library.Get(a.ctx, j.Items[0].ID)
	if err != nil || photo.Flag != "" {
		t.Fatal("decision escaped task", photo, err)
	}
	if a.w.Client.Meter.Snapshot().Calls != 0 {
		t.Fatal("offline selection contacted model")
	}
}
func TestStudioUsesEmbeddedPixelsAndRefitsWithChat(t *testing.T) {
	a := fixture(t)
	j := jobs.Job{ID: 9, Kind: jobs.Base, State: jobs.Done, Items: []jobs.Item{{Ref: domain.Ref{ID: 1, Revision: "abc"}}}}
	a.jobs = []jobs.Job{j}
	a.currentJob, a.sourceJob = j.ID, j.ID
	a.page = studio
	src := source{path: "/test/camera.ARW", rev: "abc", name: "相机内嵌预览"}
	a.taskSources = map[int64]source{1: src}
	for _, kind := range []media.Kind{media.Quick, embeddedPixels} {
		r := uint8(89)
		width := 900
		if kind == embeddedPixels {
			r = 167
			width = 1800
		}
		img := image.NewRGBA(image.Rect(0, 0, width, width/2))
		for k := 0; k < len(img.Pix); k += 4 {
			img.Pix[k], img.Pix[k+3] = r, 255
		}
		a.pictures[src.path+":"+src.rev+":"+string(kind)] = &picture{kind: kind, bitmap: u.NewBitmap(img), width: width, height: width / 2, used: a.frame, stop: func() {}}
	}
	// Keep the full-resolution fixture alive until the first Z.
	p := a.pictures[src.path+":"+src.rev+":"+string(embeddedPixels)]
	tt := u.NewTester(a.View, 1320, 860)
	a.pictures[src.path+":"+src.rev+":"+string(embeddedPixels)] = p
	tt.Key(0, u.KeyZ)
	px := func(x, y int) color.RGBA { return tt.Image().RGBAAt(x, y) }
	if !a.large || px(510, 401).R != 167 {
		t.Fatal("zoom toggled without changing pixels", a.large, px(510, 401))
	}
	tt.Key(0, u.KeyZ)
	if a.large || px(510, 401).R != 89 || px(910, 401).R != 89 {
		t.Fatal(a.large, px(510, 401))
	}
	clickUI(t, tt, "对话")
	if px(520, 401).R != 89 || px(525, 231).R == 89 {
		t.Fatal("canvas clipped after resize", px(525, 231))
	}
	clickUI(t, tt, "收起")
	if px(910, 401).R != 89 {
		t.Fatal("canvas kept old width")
	}
}
func TestComparisonRightPaneZoomAlignsOnFirstDecodedFrame(t *testing.T) {
	a := fixture(t)
	a.openPair([]source{{path: "left.jpg"}, {path: "right.jpg"}})
	img := image.NewRGBA(image.Rect(0, 0, 1600, 800))
	for y := range 800 {
		for x := range 1600 {
			col := color.RGBA{B: 190, A: 255}
			if x < 600 {
				col = color.RGBA{R: 180, A: 255}
			}
			img.SetRGBA(x, y, col)
		}
	}
	bitmap := u.NewBitmap(img)
	put := func(path string, kind media.Kind) {
		a.pictures[path+"::"+string(kind)] = &picture{bitmap: bitmap, kind: kind, width: 1600, height: 800, stop: func() {}}
	}
	for _, src := range a.pair {
		put(src.path, media.Quick)
	}
	tt := u.NewTester(a.View, 1040, 680)
	// Double-click in the red part of the right pane. The left decode
	// finishes first; no further pointer event should be needed to align it.
	tt.ClickAt(660, 320)
	tt.ClickAt(660, 320)
	put("left.jpg", media.Full)
	tt.Frame()
	put("right.jpg", media.Full)
	tt.Frame()
	for _, x := range []int{260, 780} {
		if px := tt.Image().RGBAAt(x, 320); px.R != 180 {
			t.Fatalf("pane at x=%d not centered on clicked detail: %v", x, px)
		}
	}
}

func TestExportPathRechecksBeforePublishing(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	path := desktopJPEG(t, dir, "source.jpg")
	ids, _, err := a.w.Library.ImportFiles(a.ctx, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	j := jobs.Job{ID: 44, State: jobs.Ready, Kind: jobs.Edit, Items: []jobs.Item{{Ref: domain.Ref{ID: ids[0]}, State: jobs.Reviewed, Bytes: 512}}}
	a.export(j)
	s := a.sheet
	s.path = dir
	a.checkExport(s)
	s.path = path
	a.checkExport(s)
	wait(func() bool { return s.cancel == nil })
	if s.checked != "" || s.problem == "" {
		t.Fatal("stale directory accepted", s)
	}
	s.path = dir
	a.checkExport(s)
	wait(func() bool { return s.cancel == nil })
	if s.checked != dir || !strings.Contains(s.summary, "重名 0") || !strings.Contains(s.summary, "source-") {
		t.Fatal(s)
	}
	s.job.Delivery.MaxEdge, s.job.Delivery.JPEGQuality = 1280, 88
	s.job.Items[0].Output.Width, s.job.Items[0].Output.Height = 6016, 4016
	a.checkExport(s)
	wait(func() bool { return s.cancel == nil })
	if !strings.Contains(s.summary, "按原尺寸预留") || deliverySize(s.job, s.job.Items[0]) != "1280 × 854" {
		t.Fatal("reduced delivery confused with full-size working copy", s.summary, deliverySize(s.job, s.job.Items[0]))
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("preflight published files")
	}
}
