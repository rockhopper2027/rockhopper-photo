package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/adapters/modelapi"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	"context"
	"fmt"
	u "github.com/egoist/mygo/ui"
	"testing"
)

func fixture(t *testing.T) *Desktop {
	t.Helper()
	store, e := sqlite.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	lib, e := cat.New(store.DB)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	w := &app.Workspace{Root: store.Root, Library: lib, Models: modelapi.Store{DB: store.DB}, DB: store}
	if e = w.Init(ctx); e != nil {
		t.Fatal(e)
	}
	a := New(ctx, w)
	t.Cleanup(func() { cancel(); a.Wait(); store.Close() })
	for i := range 15 {
		a.photos = append(a.photos, cat.Photo{ID: int64(i + 1), Name: fmt.Sprintf("P%02d.jpg", i+1), Format: "JPEG", Revision: fmt.Sprint(i + 1), Available: true})
	}
	a.total = len(a.photos)
	a.matched = a.total
	return a
}
func TestGalleryKeys(t *testing.T) {
	a := fixture(t)
	tt := u.NewTester(a.View, 1320, 860)
	at, ok := tt.Find("P01.jpg")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(at.X+10, at.Y+3)
	if a.current().ID != 1 || a.selection.Len() != 1 {
		t.Fatalf("first click %d/%d", a.pos, a.selection.Len())
	}
	at, ok = tt.Find("P03.jpg")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAtWith(u.Shift, at.X+10, at.Y+3)
	if a.selection.Len() != 3 {
		t.Fatal("range", a.selection.Len())
	}
	tt.Key(0, u.KeyEnter)
	if a.page != viewer {
		t.Fatal("open", a.page)
	}
	tt.Key(0, u.KeyRight)
	if a.current().ID != 4 {
		t.Fatal("next", a.current().ID)
	}
	tt.Key(0, u.KeyF)
	if !a.immersive || tt.HasText("发送 ↑") || tt.HasText("加入目录") {
		t.Fatal("immersive", tt.Texts())
	}
	tt.Key(0, u.KeyEscape)
	tt.Key(0, u.KeyEscape)
	if a.page != gallery {
		t.Fatal("return", a.page)
	}
	tt.Key(u.Ctrl, u.KeyK)
	tt.Type("调整天空")
	if a.prompt != "调整天空" {
		t.Fatalf("composer focus: %q", a.prompt)
	}
}
func TestWorkspaceViews(t *testing.T) {
	a := fixture(t)
	a.jobs = []jobs.Job{{ID: 1, Kind: jobs.Edit, State: jobs.Consent, Items: []jobs.Item{{Ref: domain.Ref{ID: 1, Protect: true}, State: jobs.Queued}}}}
	a.currentJob = 1
	tt := u.NewTester(a.View, 1040, 680)
	for _, name := range []string{studio, "对话", "返回操作", settings, tasks, gallery, "整理与信息", "筛选"} {
		if err := tt.Click(name); err != nil {
			t.Fatalf("%s: %v, %v", name, err, tt.Texts())
		}
		if name == studio && !tt.HasText("授权并开始") {
			t.Fatal(tt.Texts())
		}
		if name == settings && !tt.HasText("测试并保存") {
			t.Fatal(tt.Texts())
		}
	}
}

func TestHighDPINativeViews(t *testing.T) {
	a := fixture(t)
	tt := u.NewTester(a.View, 1320, 860)
	tt.SetScale(2)
	if _, ok := tt.Find("P01.jpg"); !ok {
		t.Fatal("missing gallery")
	}
	a.pos = 0
	a.openCurrent()
	tt.Frame()
	if err := tt.Click("100%  Z"); err != nil || !a.full {
		t.Fatal("zoom", err)
	}
	tt.Key(0, u.KeyF)
	if !a.immersive || tt.HasText("发送 ↑") {
		t.Fatal("immersive at 2x")
	}
	tt.Key(0, u.KeyEscape)
	tt.Key(0, u.KeyEscape)
	if a.page != gallery {
		t.Fatal("exit viewer")
	}
}

func TestOfflineEntryDoesNotReadReplacement(t *testing.T) {
	a := fixture(t)
	p := a.photos[0]
	p.Available = false
	for _, kind := range []media.Kind{media.Thumbnail, media.Quick, media.Full} {
		pic := a.load(original(p), kind)
		if pic.bitmap != nil || pic.status != "原片离线，请重新定位" || len(a.pictures) != 0 {
			t.Fatal("obsolete entry attempted to read a reused path")
		}
	}
}
