package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

func testUpdates(t *testing.T, a *Desktop) func(func() bool) {
	updates := make(chan func(), 512)
	a.postUpdate = func(fn func()) {
		select {
		case updates <- fn:
		case <-a.ctx.Done():
		}
	}
	return func(ok func() bool) {
		t.Helper()
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for !ok() {
			select {
			case f := <-updates:
				f()
			case <-timer.C:
				t.Fatal("timeout", a.notice)
			}
		}
	}
}
func TestFiveHundredPhotoSelection(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	dir := t.TempDir()
	src := filepath.Join(dir, "000.jpg")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for n := 1; n < 500; n++ {
		if err = os.Link(src, filepath.Join(dir, fmt.Sprintf("%03d.jpg", n))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	a.show(cat.Query{Sort: "name"})
	wait(func() bool { return !a.queryPending })
	if len(a.photos) != 240 || a.matched != 500 {
		t.Fatal(a.matched)
	}
	a.pos = 239
	a.openCurrent()
	first := a.current().ID
	a.selection.Add(first)
	a.turn(1)
	wait(func() bool { return !a.queryPending })
	if a.current().Name != "240.jpg" {
		t.Fatal(a.current())
	}
	tt := u.NewTester(a.View, 1320, 830)
	a.autoNext = true
	second := a.current().ID
	tt.Key(0, u.KeyP)
	if a.current().Name != "241.jpg" || a.photos[0].Flag != "必选" {
		t.Fatal(a.pos, a.photos[0])
	}
	tt.Key(0, u.Key4)
	tt.Key(0, u.KeyX)
	if a.photos[1].Stars != 4 || a.photos[2].Flag != "排除" {
		t.Fatal(a.photos[:3])
	}
	tt.Key(u.Ctrl, u.KeyK)
	tt.Type("test")
	tt.Key(0, u.KeyP)
	if a.pos != 3 {
		t.Fatal("typing marked a frame")
	}
	a.selection.Add(second)
	a.nav(gallery)
	a.turnPage(480)
	wait(func() bool { return !a.queryPending })
	third := a.photos[19].ID
	a.selection.Add(third)
	want := []int64{first, second, third}
	if !slices.Equal(ids(a.scope()), want) || a.scope()[1].Flag != "必选" {
		t.Fatal(a.scope())
	}
	a.only = true
	a.reload()
	wait(func() bool { return a.matched == 3 && len(a.photos) == 3 })
	if !slices.Equal(ids(a.photos), want) {
		t.Fatal(a.photos)
	}
	a.only = false
	a.reload()
	wait(func() bool { return a.matched == 500 })
	a.selectResults()
	wait(func() bool { return a.selection.Len() == 500 })
	if len(a.scope()) != 500 {
		t.Fatal("all results")
	}
	a.scopeChoice = "结果"
	if len(a.chatPhotos()) != 240 || len(a.scope()) != 500 {
		t.Fatal("chat page choice changed the gallery selection")
	}
	a.show(cat.Query{MinStars: 4})
	wait(func() bool { return !a.queryPending })
	if a.selection.Len() != 0 || len(a.photos) != 1 {
		t.Fatal("scope carried into new filter")
	}
}

func TestStudioComparisonAndFilmstrip(t *testing.T) {
	a := fixture(t)
	a.page = studio
	j := jobs.Job{ID: 2, Kind: jobs.Edit, Style: "自然还原", State: jobs.Ready, ReviewMode: jobs.ReviewAI, Prompt: "轻提暗部，保留海面反光和细节。"}
	for n := 1; n <= 5; n++ {
		i := jobs.Item{Ref: domain.Ref{ID: int64(n), Revision: "photo"}, VersionNumber: 2, State: jobs.Reviewed, Review: "构图保持一致，亮部有层次。", Plan: rt.Plan{Intent: "提亮暗部，保护高光。"}}
		i.Output = rt.Candidate{Path: "after", SHA256: "new"}
		i.Baseline = rt.Candidate{Path: "before", SHA256: "old"}
		i.AdoptedSHA256 = "new"
		j.Items = append(j.Items, i)
	}
	a.currentJob = j.ID
	old := j
	old.ID = 1
	old.Items = slices.Clone(j.Items)
	old.Items[0].VersionNumber = 1
	a.jobs = []jobs.Job{j, old}
	for k, name := range []string{"before:old:", "after:new:"} {
		img := image.NewRGBA(image.Rect(0, 0, 60, 40))
		for y := 0; y < 40; y++ {
			for x := 0; x < 60; x++ {
				img.SetRGBA(x, y, color.RGBA{uint8(55 + 140*k), 60, 100, 255})
			}
		}
		for _, kind := range []media.Kind{media.Quick, media.Thumbnail} {
			a.pictures[name+string(kind)] = &picture{bitmap: u.NewBitmap(img), width: 60, height: 40, stop: func() {}}
		}
	}
	tt := u.NewTester(a.View, 1320, 840)
	if err := tt.Click("分割对比"); err != nil || !a.wipe {
		t.Fatal(err, tt.Texts())
	}
	tt.Frame()
	tt.Press(505, 400)
	tt.Move(610, 400)
	tt.Release(610, 400)
	if a.split <= .55 {
		t.Fatal("split drag", a.split)
	}
	tt.KeyDown(u.KeyB)
	tt.Frame()
	if px := tt.Image().RGBAAt(730, 420); px.R != 55 {
		t.Fatal("hold failed", px)
	}
	tt.KeyUp(u.KeyB)
	if path := os.Getenv("AUTOPHOTO_TEST_SCREEN"); path != "" {
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e = png.Encode(f, tt.Image()); e != nil {
			t.Fatal(e)
		}
	}
	tt.Key(0, u.KeyRight)
	if a.photoID != 2 {
		t.Fatal(a.photoID)
	}
	tt.Key(0, u.KeyLeft)
	if err := tt.Click("比较"); err != nil || a.compareVersion != 1 {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.Click("加入交付清单"); err != nil || len(a.tray) != 1 {
		t.Fatal(err, tt.Texts())
	}
	clickUI(t, tt, "调整与复审记录")
	if !tt.HasText(j.Items[0].Review) || !tt.HasText(j.Items[0].Plan.Intent) {
		t.Fatal("review inaccessible after adoption", tt.Texts())
	}
	clickUI(t, tt, "应用到组照")
	if a.page != gallery || !tt.HasText("应用到已选") {
		t.Fatal("missing target picker", tt.Texts())
	}
	tt.Key(0, u.KeyHome)
	tt.Key(u.Shift, u.KeyRight)
	clickUI(t, tt, "应用到已选")
	if !strings.Contains(a.confirm, "另 1 张") {
		t.Fatal("reference included among targets", a.confirm)
	}
	clickUI(t, tt, "取消")
	clickUI(t, tt, "返回作品")
	if a.page != studio || a.photoID != 1 || a.currentJob != 2 {
		t.Fatal("lost source version", a.page, a.photoID, a.currentJob)
	}
}

func TestFirstUseStylesAndReference(t *testing.T) {
	a := fixture(t)
	a.wizard = true
	tt := u.NewTester(a.View, 1180, 760)
	if err := tt.Click("进入照片库"); err != nil || !a.prefs.Guided {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("调用与预算"); err != nil || !tt.HasText("保存预算") {
		t.Fatal(err, tt.Texts())
	}
	for _, bad := range []string{"-1", "NaN", "Inf", "0.00001"} {
		if _, err := money(bad); err == nil {
			t.Fatal(bad)
		}
	}
	if price, err := money("0.0399"); err != nil || price != 399 {
		t.Fatal(price, err)
	}
	style := a.style
	style.Learn = true
	next := style.Feedback("test", "电影氛围", true).Feedback("test", "电影氛围", false)
	if style.Summary() != "" || next.Summary() != "电影氛围采用0次、拒绝1次" {
		t.Fatal(next.Summary())
	}
	dir := t.TempDir()
	src, err := os.ReadFile("../adapters/rawtherapee/testdata/candidate.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "private.jpg"), src, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.w.Library.Import(a.ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	ps, err := a.w.Library.List(a.ctx, cat.Query{})
	if err != nil || len(ps) != 1 {
		t.Fatal(err)
	}
	ref := a.w.Refs(ps)[0]
	desc, err := a.w.ReferenceStyle(a.ctx, ref)
	if err != nil || strings.Contains(desc, "private") || !strings.Contains(desc, "RGB") || a.w.Client.Meter.Snapshot().Calls != 0 {
		t.Fatal(desc, err)
	}
	if text := next.Instruction("保留高光", desc); !strings.HasSuffix(text, "保留高光") || !strings.Contains(text, desc) {
		t.Fatal(text)
	}
	ref.Revision = "stale"
	if _, err = a.w.ReferenceStyle(a.ctx, ref); err == nil {
		t.Fatal("used stale reference")
	}
}

func TestThreeDirectionsAreDistinctUnsentProposals(t *testing.T) {
	a := fixture(t)
	wait := testUpdates(t, a)
	conn := modelapi.Connection{ID: "local", Name: "local", Model: "test", Protocol: modelapi.Chat, Version: 1, BaseURL: "https://model.invalid", Capabilities: modelapi.Capabilities{Vision: true}}
	if err := a.w.Models.Save(a.ctx, conn); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{jobs.Planner, jobs.Reviewer} {
		if err := a.w.Models.SetRole(a.ctx, role, conn.ID, conn.Version); err != nil {
			t.Fatal(err)
		}
	}
	a.pos = 3
	a.selection.Add(a.photos[3].ID)
	a.selection.Add(a.photos[2].ID)
	a.style.Style = "电影氛围"
	a.style.Strength = "鲜明"
	tt := u.NewTester(a.View, 1320, 840)
	a.connections = []modelapi.Connection{conn}
	if err := tt.Click("修图"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.Click("三种试色"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	if err := tt.Click("确认"); err != nil {
		t.Fatal(err, tt.Texts())
	}
	wait(func() bool { return len(a.jobs) == 3 && !a.submitting })
	tt.Frame()
	seen := map[string]bool{}
	for _, j := range a.jobs {
		if j.State != jobs.Consent || j.Trials != 1 || len(j.Items) != 2 || j.Items[0].ID != 4 || !strings.Contains(j.Prompt, "鲜明") || seen[j.Style] {
			t.Fatal(j.Style, j.Summary(), j.Refs())
		}
		seen[j.Style] = true
	}
	if !seen["电影氛围"] || a.w.Client.Meter.Snapshot().Calls != 0 {
		t.Fatal("wrong style or unexpected request")
	}
}
