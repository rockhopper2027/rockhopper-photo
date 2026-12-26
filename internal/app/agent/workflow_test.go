package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

// Exercises the same snapshot and services as the UI, with explicit transitions
// in place of mouse clicks. Only the remote model is simulated.
func TestSearchToDelivery(t *testing.T) {
	path := os.Getenv("AUTOPHOTO_TEST_ARW")
	if path == "" {
		t.Skip("requires an authorized ARW")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, protocol := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(protocol), func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			input := t.TempDir()
			if e := os.WriteFile(filepath.Join(input, "original.ARW"), raw, 0600); e != nil {
				t.Fatal(e)
			}
			db, e := sqlite.Open(root)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			lib, e := cat.New(db.DB)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = lib.Import(ctx, input, nil); e != nil {
				t.Fatal(e)
			}
			ps, e := lib.List(ctx, cat.Query{})
			if e != nil || len(ps) != 1 {
				t.Fatal(e)
			}
			p := ps[0]
			if e = lib.Organize(ctx, []int64{p.ID}, cat.Change{AddTags: []string{"树林"}}); e != nil {
				t.Fatal(e)
			}
			var calls, images atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				text := string(b)
				if strings.Contains(text, "original.ARW") || strings.Contains(text, input) {
					t.Error("local source identity leaked")
				}
				if strings.Contains(text, "data:image/jpeg;base64,") {
					images.Add(1)
					switch {
					case strings.Contains(text, "可检索短标签"):
						reply(w, protocol, `{"description":"树林","tags":["树林"],"uncertain":[],"evidence":{"人":"insufficient"}}`)
					case strings.Contains(text, "相似帧分组"):
						reply(w, protocol, `[{"id":1,"group":"远景","rank":"首选","reason":"层次清晰"}]`)
					case strings.Contains(text, "核对用户要求"):
						reply(w, protocol, `{"verdict":"pass","reason":"与基准的画幅一致"}`)
					default:
						reply(w, protocol, `{"intent":"保留清晨层次","exposure":0.15}`)
					}
					return
				}
				switch calls.Add(1) {
				case 1:
					reply(w, protocol, "", scriptedCall{"search_photos", `{"terms":["树林"]}`, "one"})
				case 2:
					if !strings.Contains(text, "match") {
						t.Error("missing search summary")
					}
					reply(w, protocol, "", scriptedCall{"classify_photos", `{"instruction":"按场景分类"}`, "two"}, scriptedCall{"select_photos", `{"instruction":"分组挑片"}`, "three"}, scriptedCall{"create_edit_plan", `{"instruction":"试色一张，保持构图"}`, "four"}, scriptedCall{"export_photos", `{"instruction":"等待用户确认后导出"}`, "five"})
				default:
					reply(w, protocol, "等待用户确认")
				}
			}))
			defer server.Close()
			c := api.Connection{ID: "model", BaseURL: server.URL, Model: "demo", Protocol: protocol, Version: 1, Capabilities: api.Capabilities{Tools: true, Vision: true}}
			turn := Turn{Scope: []int64{p.ID}, Resolve: func(context.Context) (api.Connection, string, error) { return c, "", nil }, Client: api.NewClient(), Search: lib.Search, ID: c.ID, Version: c.Version}
			answer, e := turn.Ask(ctx, "找到树林，分组挑片，保持构图试色，确认后导出", nil)
			if e != nil || len(answer.Steps) != 4 || answer.Search == nil || len(answer.Search.Hits) != 1 || images.Load() != 0 {
				t.Fatalf("plan %+v err=%v", answer, e)
			}
			frozen := answer.Search.Hits[0].Photo
			refs := []domain.Ref{{ID: frozen.ID, Revision: frozen.Revision}}
			svc := jobs.Service{Root: root, Library: lib, Journal: db, Client: turn.Client, Resolve: func(context.Context, string) (api.Connection, string, error) { return c, "", nil }, Engine: func(ctx context.Context) (rt.Engine, error) { return rt.Detect(ctx, "", "") }}
			var current jobs.Job
			for n, kind := range []string{jobs.Inspect, jobs.Select, jobs.Edit} {
				current, e = svc.CreateOnce(ctx, kind, answer.Steps[n].Instruction, refs, 0, 1, answer.Steps[n].Name)
				if e != nil {
					t.Fatal(e)
				}
				if current.State != jobs.Consent || images.Load() != int32(n) {
					t.Fatal("premature execution")
				}
				if e = svc.Run(ctx, current.ID, "授权", "", 0); e != nil {
					t.Fatal(e)
				}
				current, e = svc.Get(current.ID)
				if e != nil {
					t.Fatal(e)
				}
				if kind == jobs.Select && current.Items[0].Rank != "首选" {
					t.Fatal("selection lost")
				}
			}
			if current.State != jobs.Trial || !current.Items[0].Protect || images.Load() != 3 {
				t.Fatal("trial not gated", current.State)
			}
			if e = svc.Run(ctx, current.ID, "采用", "", 0); e != nil {
				t.Fatal(e)
			}
			if e = svc.Run(ctx, current.ID, "导出", t.TempDir(), 0); e != nil {
				t.Fatal(e)
			}
			current, e = svc.Get(current.ID)
			if e != nil || current.State != jobs.Done || images.Load() != 4 {
				t.Fatal("final state", current.State, e)
			}
			sum, e := rt.Hash(current.Items[0].Receipt.Path)
			if e != nil || sum != current.Items[0].Output.SHA256 {
				t.Fatal("bad delivery", e)
			}
		})
	}
}
