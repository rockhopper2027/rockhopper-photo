package jobs_test

import (
	"context"
	"crypto/sha256"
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

	"autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

// AUTOPHOTO_TEST_ARW must point to an authorized test sample; it is copied to
// a temporary directory before import. Run with -tags sqlite_fts5.
func TestRealWorkflowProtocols(t *testing.T) {
	source := os.Getenv("AUTOPHOTO_TEST_ARW")
	if source == "" {
		t.Skip("set AUTOPHOTO_TEST_ARW to an authorized local ARW sample")
	}
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(original)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	engine, err := rt.Detect(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(protocol), func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(input, "sample.ARW"), original, 0600); err != nil {
				t.Fatal(err)
			}
			db, err := sqlite.Open(filepath.Join(dir, "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			lib, err := catalog.New(db.DB)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = lib.Import(ctx, input, nil); err != nil {
				t.Fatal(err)
			}
			photos, err := lib.List(ctx, catalog.Query{Limit: 10})
			if err != nil || len(photos) != 1 {
				t.Fatalf("import: %d %v", len(photos), err)
			}
			p := photos[0]
			ref := domain.Ref{ID: p.ID, Revision: p.Revision, Protect: true}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
				s := string(b)
				answer := `{"intent":"自然显影"}`
				if strings.Contains(s, "核对用户要求") {
					answer = `{"verdict":"pass","reason":"符合要求"}`
				} else if strings.Contains(s, "可检索短标签") {
					answer = `{"description":"测试照片","tags":["测试"],"uncertain":[],"evidence":{"人":"insufficient"}}`
				}
				w.Header().Set("Content-Type", "application/json")
				if protocol == api.Chat {
					json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": answer}}}})
				} else {
					json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": answer}}}}})
				}
			}))
			defer server.Close()
			conn := api.Connection{ID: "local", Version: 1, BaseURL: server.URL, Protocol: protocol, Model: "test", Capabilities: api.Capabilities{Vision: true}}
			svc := &jobs.Service{Journal: db, Library: lib, Root: dir, Client: api.NewClient(), Engine: func(context.Context) (rt.Engine, error) { return engine, nil }, Resolve: func(context.Context, string) (api.Connection, string, error) { return conn, "", nil }}
			guard, err := svc.Create(ctx, jobs.Inspect, "授权边界", []domain.Ref{ref}, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			conn.Version++
			if err = svc.Run(ctx, guard.ID, "授权", "", 0); err == nil || calls.Load() != 0 {
				t.Fatal("changed connection was sent without renewed consent")
			}
			conn.Version--
			guard, err = svc.Get(guard.ID)
			if err != nil {
				t.Fatal(err)
			}
			guard.State = jobs.Running
			guard.InFlight = true
			if err = db.Put("jobs", guard.ID, guard); err != nil {
				t.Fatal(err)
			}
			if err = svc.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			guard, err = svc.Get(guard.ID)
			if err != nil || guard.State != jobs.Paused || !strings.Contains(guard.Reason, "结果未知") || calls.Load() != 0 {
				t.Fatalf("interrupted recovery: %+v %v", guard, err)
			}
			if err = svc.Stop(guard.ID, "撤销授权"); err != nil {
				t.Fatal(err)
			}
			if err = svc.Run(ctx, guard.ID, "继续", "", 0); err == nil || calls.Load() != 0 {
				t.Fatal("revoked authorization continued")
			}
			inspect, err := svc.Create(ctx, jobs.Inspect, "测试识别", []domain.Ref{ref}, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 0 {
				t.Fatal("request before consent")
			}
			if err = svc.Run(ctx, inspect.ID, "授权", "", 0); err != nil {
				t.Fatal(err)
			}
			inspect, err = svc.Get(inspect.ID)
			if err != nil || inspect.State != jobs.Done {
				t.Fatalf("inspect: %+v %v", inspect, err)
			}
			before := calls.Load()
			reused, err := svc.Create(ctx, jobs.Inspect, "测试识别", []domain.Ref{ref}, 0, 0)
			if err != nil || !reused.Items[0].Reused || calls.Load() != before {
				t.Fatalf("recognition reuse: %+v %v", reused, err)
			}
			edit, err := svc.Create(ctx, jobs.Edit, "保留构图", []domain.Ref{ref}, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err = svc.Run(ctx, edit.ID, "授权", "", 0); err != nil {
				t.Fatal(err)
			}
			edit, err = svc.Get(edit.ID)
			if err != nil || edit.State != jobs.Ready {
				t.Fatalf("edit state %s reason %s item %+v err %v", edit.State, edit.Reason, edit.Items, err)
			}
			if !edit.Items[0].Protect || edit.Items[0].Plan.Crop != nil {
				t.Fatal("frame protection lost")
			}
			target := filepath.Join(dir, "export")
			if err = os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			if err = svc.Run(ctx, edit.ID, "导出", target, 0); err != nil {
				t.Fatal(err)
			}
			edit, err = svc.Get(edit.ID)
			if err != nil || edit.State != jobs.Done || edit.Items[0].State != jobs.Delivered {
				t.Fatalf("delivery: %+v %v", edit, err)
			}
			if _, err = os.Stat(edit.Items[0].Receipt.Path); err != nil {
				t.Fatal(err)
			}
			if err = svc.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			again, err := svc.Get(edit.ID)
			if err != nil || again.Items[0].Receipt.Path != edit.Items[0].Receipt.Path {
				t.Fatal("recovery changed receipt")
			}
		})
	}
	after, err := os.ReadFile(source)
	if err != nil || sha256.Sum256(after) != sum {
		t.Fatal(fmt.Sprintf("source changed: %v", err))
	}
}
