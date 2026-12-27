package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/jobs"
	u "github.com/egoist/mygo/ui"
)

// A local fixture speaks the chosen wire protocol. Every other component,
// including the actual MyGo view, SQLite and RawTherapee, runs as shipped.
type studioModel struct {
	protocol      api.Protocol
	turns, photos atomic.Int32
}

func (m *studioModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	var text string
	type function struct{ name, args string }
	var calls []function
	if bytes.Contains(data, []byte("data:image/jpeg;base64,")) {
		m.photos.Add(1)
		switch {
		case bytes.Contains(data, []byte("可检索短标签")):
			text = `{"description":"山坡的行人","tags":["徒步"],"uncertain":[],"evidence":{"人":"match"}}`
		case bytes.Contains(data, []byte("相似帧分组")):
			text = `[{"id":1,"group":"远景","rank":"首选","reason":"空间关系清楚"},{"id":2,"group":"远景","rank":"备选","reason":"动作完整"},{"id":3,"group":"近景","rank":"首选","reason":"前景清晰"}]`
		case bytes.Contains(data, []byte("核对用户要求")):
			text = `{"verdict":"pass","reason":"构图和色调符合要求"}`
			if bytes.Contains(data, []byte("consistency_reason")) {
				text = `{"verdict":"pass","reason":"构图和色调符合要求","consistency":"pass","consistency_reason":"反差一致"}`
			}
		default:
			text = `{"intent":"保留高光与构图","exposure":0.15}`
		}
	} else {
		switch m.turns.Add(1) {
		case 1:
			calls = []function{{"search_photos", `{"terms":["徒步"]}`}}
		case 2:
			calls = []function{
				{"classify_photos", `{"instruction":"按景别分类"}`},
				{"select_photos", `{"instruction":"分远近景，各挑一张"}`},
				{"create_edit_plan", `{"instruction":"清晨暖色，保留构图"}`},
				{"export_photos", `{"instruction":"确认后交付"}`},
			}
		case 4:
			calls = []function{{"create_edit_plan", `{"instruction":"再冷一点，保留高光"}`}}
		default:
			text = "计划已建立，请核对后继续。"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	var out []any
	for k, f := range calls {
		id := fmt.Sprintf("op_%d_%d", m.turns.Load(), k)
		if m.protocol == api.Chat {
			out = append(out, map[string]any{"id": id, "type": "function", "function": map[string]any{"name": f.name, "arguments": f.args}})
		} else {
			out = append(out, map[string]string{"type": "function_call", "call_id": id, "name": f.name, "arguments": f.args})
		}
	}
	if m.protocol == api.Chat {
		reason := "stop"
		if len(out) > 0 {
			reason = "tool_calls"
		}
		enc.Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": reason, "message": map[string]any{"content": text, "tool_calls": out}}}})
	} else {
		if text != "" {
			out = append(out, map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}})
		}
		enc.Encode(map[string]any{"status": "completed", "output": out})
	}
}

func TestNativeJourney(t *testing.T) {
	file := os.Getenv("AUTOPHOTO_TEST_ARW")
	if file == "" {
		t.Skip("requires authorized ARW and local engine")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(protocol), func(t *testing.T) {
			model := &studioModel{protocol: protocol}
			srv := httptest.NewServer(model)
			defer srv.Close()
			a := fixture(t)
			a.photos = nil
			a.prefs.Destination = t.TempDir()
			if err := a.w.Set(a.prefs); err != nil {
				t.Fatal(err)
			}
			c := api.Connection{ID: "fixture", Name: "local", Model: "mock", BaseURL: srv.URL, Version: 1, Protocol: protocol, Capabilities: api.Capabilities{Text: true, Tools: true, Vision: true}}
			if err := a.w.Models.Save(a.ctx, c); err != nil {
				t.Fatal(err)
			}
			for _, role := range roles {
				if err := a.w.Models.SetRole(a.ctx, role, c.ID, c.Version); err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			for k := range 4 {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("frame%d.ARW", k)), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.w.Library.Import(a.ctx, dir, nil); err != nil {
				t.Fatal(err)
			}
			ps, err := a.w.Library.List(a.ctx, cat.Query{Sort: "name"})
			if err != nil || len(ps) != 4 {
				t.Fatal(err)
			}
			if err = a.w.Library.Organize(a.ctx, ids(ps[:3]), cat.Change{AddTags: []string{"徒步"}}); err != nil {
				t.Fatal(err)
			}
			updates := make(chan func(), 1024)
			a.postUpdate = func(fn func()) {
				select {
				case updates <- fn:
				case <-a.ctx.Done():
				}
			}
			a.w.Jobs.Notify = func() { a.post(a.refreshJobs) }
			a.reload()
			tt := u.NewTester(a.View, 1520, 1040)
			wait := func(label string, ok func() bool) {
				t.Helper()
				deadline := time.NewTimer(70 * time.Second)
				defer deadline.Stop()
				for !ok() {
					select {
					case fn := <-updates:
						fn()
						tt.Frame()
					case <-deadline.C:
						t.Fatalf("wait %s: %s / %s, %s, %v", label, a.page, a.job().Summary(), a.notice, tt.Texts())
					}
				}
				tt.Frame()
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatalf("click %q: %v (%s), texts %q", label, err, a.notice, tt.Texts())
				}
			}
			submit := func(input string) { t.Helper(); tt.Key(u.Ctrl, u.KeyK); tt.Type(input); tt.Key(0, u.KeyEnter) }
			jobState := func(kind, state string) {
				t.Helper()
				wait(kind+state, func() bool { j := a.job(); return !a.submitting && j.Kind == kind && j.State == state })
			}
			wait("import", func() bool { return len(a.photos) == 4 })
			submit("找到徒步照片，按景别分组挑片，试色后导出")
			if a.confirm == "" || model.turns.Load() != 0 {
				t.Fatalf("text consent missing: %q %q", a.prompt, tt.Texts())
			}
			click("确认")
			wait("plan", func() bool { return !a.responding && len(a.proposals) == 4 && len(a.photos) == 3 && !a.queryPending })
			click("3   试色与修图")
			if len(a.jobs) != 0 || !strings.Contains(a.notice, "先完成") {
				t.Fatal("selection prerequisite bypassed")
			}
			click("1   分类")
			jobState(jobs.Inspect, jobs.Consent)
			click(gallery)
			click("全部照片")
			wait("different grid", func() bool { return len(a.photos) == 4 })
			click(tasks)
			if model.photos.Load() != 0 {
				t.Fatal("preview before consent")
			}
			click("授权并开始")
			jobState(jobs.Inspect, jobs.Done)
			if len(a.job().Items) != 3 || model.photos.Load() != 3 {
				t.Fatal("scope changed")
			}
			click("2   分组选片")
			jobState(jobs.Select, jobs.Consent)
			click("授权并开始")
			jobState(jobs.Select, jobs.Done)
			selection := a.job()
			if selection.Items[1].Rank != "备选" {
				t.Fatal("missing alternate")
			}
			// Select the second frame from the frozen results, then replace by chat.
			click("全部 3 张")
			wait("original list", func() bool { return len(a.photos) == 3 })
			at, ok := tt.Find("frame1.ARW")
			if !ok {
				t.Fatal(tt.Texts())
			}
			tt.ClickAt(at.X+2, at.Y+2)
			click(studio)
			submit("第一组换成我勾的这张。四根登山杖都要保留，不要裁剪。")
			if a.confirm == "" {
				t.Fatalf("replacement confirmation missing: %s, %v", a.notice, tt.Texts())
			}
			click("确认")
			click("3   试色与修图")
			jobState(jobs.Edit, jobs.Consent)
			j := a.job()
			if len(j.Items) != 2 || j.Items[0].ID != ps[1].ID || j.Items[1].ID != ps[2].ID || !j.Items[0].Protect || !strings.Contains(j.Prompt, "四根登山杖") {
				t.Fatalf("wrong scope: %v %s", j.Refs(), j.Prompt)
			}
			click("授权并开始")
			jobState(jobs.Edit, jobs.Trial)
			first := a.job()
			if first.Items[1].Baseline.Path != "" {
				t.Fatal("rendered batch too early")
			}
			click("打开对比")
			if a.page != viewer || len(a.pair) != 2 {
				t.Fatal("trial comparison missing")
			}
			tt.Key(0, u.KeyEscape)
			if a.page != studio || !a.chat {
				t.Fatalf("comparison did not restore studio context: %s chat %t", a.page, a.chat)
			}
			submit("再冷一点")
			wait("revision", func() bool { return !a.responding && len(a.proposals) == 1 })
			click("1   试色与修图")
			wait("second version", func() bool { return a.job().Parent == first.ID && a.job().State == jobs.Consent })
			click("授权并开始")
			jobState(jobs.Edit, jobs.Trial)
			if len(a.job().Items) != 2 || a.job().Items[1].Baseline.Path != "" || !strings.Contains(a.job().Prompt, "四根登山杖") {
				t.Fatal("lost batch or rendered early")
			}
			submit("用第二版处理另一张，导出到我选的目录。")
			click("确认")
			click("收起")
			// Explicit preservation is not satisfied by a generic model pass.
			jobState(jobs.Edit, jobs.Manual)
			if publishCount(a.job()) != 0 {
				t.Fatal("preservation check bypassed")
			}
			for k := range 2 {
				if k > 0 {
					tt.Key(0, u.KeyRight)
				}
				click("我已检查此张")
				click("确认")
				wait("review", func() bool { return a.job().Items[k].State == jobs.Reviewed })
				if !a.job().CanPublish(a.job().Items[k]) {
					click("采用此张")
				}
				wait("adoption", func() bool { return a.job().CanPublish(a.job().Items[k]) })
			}
			jobState(jobs.Edit, jobs.Ready)
			click("导出 2 张")
			wait("preflight", func() bool { return a.sheet != nil && a.sheet.summary != "" })
			if !strings.Contains(a.sheet.summary, "重名 0") || !strings.Contains(a.sheet.summary, "frame1") {
				t.Fatal(a.sheet.summary)
			}
			click("确认导出")
			jobState(jobs.Edit, jobs.Done)
			for _, i := range a.job().Items {
				digest, e := rt.Hash(i.Receipt.Path)
				if e != nil || digest != i.Output.SHA256 {
					t.Fatal(i.State, e)
				}
			}
			click("对话")
			click("查看成片 · 照片 2")
			if a.page != viewer || len(a.pair) != 1 || a.pair[0].path != a.job().Items[0].Receipt.Path {
				t.Fatal("delivery not linked")
			}
		})
	}
}
