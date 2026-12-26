package jobs_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

// Run the compiled test binary with AUTO_PHOTO_MAGPIE_TEST=1 and the key on
// stdin. The authorized public-domain sample is copied; outputs are retained.
func TestMagpieAcceptance(t *testing.T) {
	if os.Getenv("AUTO_PHOTO_MAGPIE_TEST") != "1" {
		t.Skip("opt-in Magpie acceptance")
	}
	keyBytes, err := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if err != nil || len(keyBytes) == 0 {
		t.Fatal("missing key on stdin")
	}
	key := strings.TrimSpace(string(keyBytes))
	source := os.Getenv("AUTOPHOTO_TEST_ARW")
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	before := sha256.Sum256(raw)
	if fmt.Sprintf("%x", before) != "250784580ea527442c09004417bb0eead484f2bf3ee8f9121a776ac65bb50d0f" {
		t.Fatal("expected CC0 Sony A7 III test fixture")
	}
	root := "/tmp/auto-photo-acceptance"
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	root, err = os.MkdirTemp(root, "magpie-")
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(root, "input")
	if err = os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(input, "sample.ARW"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	engine, err := rt.Detect(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(filepath.Join(root, "db"))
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
	protocol := api.Responses
	if os.Getenv("AUTO_PHOTO_MAGPIE_PROTOCOL") == "chat" {
		protocol = api.Chat
	}
	conn := api.Connection{ID: "magpie", Version: 1, BaseURL: "http://127.0.0.1:3425/v1", Protocol: protocol, Model: "codex/gpt-6.2-sol", Timeout: 120 * time.Second, Capabilities: api.Capabilities{Vision: true}}
	svc := &jobs.Service{Journal: db, Library: lib, Root: root, Client: api.NewClient(), Engine: func(context.Context) (rt.Engine, error) { return engine, nil }, Resolve: func(context.Context, string) (api.Connection, string, error) { return conn, key, nil }}
	inspect, err := svc.Create(ctx, jobs.Inspect, "描述画面主体、场景和光线", []domain.Ref{ref}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Run(ctx, inspect.ID, "授权", "", 0); err != nil {
		t.Fatal(err)
	}
	inspect, err = svc.Get(inspect.ID)
	if err != nil || inspect.State != jobs.Done {
		t.Fatalf("recognition state=%s reason=%s err=%v", inspect.State, inspect.Reason, err)
	}
	edit, err := svc.Create(ctx, jobs.Edit, "自然、轻柔地调整，保留原构图与高光细节", []domain.Ref{ref}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Run(ctx, edit.ID, "授权", "", 0); err != nil {
		t.Fatal(err)
	}
	edit, err = svc.Get(edit.ID)
	if err != nil {
		t.Fatal(err)
	}
	if edit.State == jobs.Manual {
		t.Log("模型审美结果待复核；按授权明确接受复核项，硬质量检查仍须通过")
		if err = svc.Run(ctx, edit.ID, "接受复核", "", 0); err != nil {
			t.Fatal(err)
		}
		edit, err = svc.Get(edit.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if edit.State != jobs.Ready {
		t.Fatalf("edit state=%s reason=%s item=%s", edit.State, edit.Reason, edit.Items[0].Reason)
	}
	output := filepath.Join(root, "output")
	if err = os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	if err = svc.Run(ctx, edit.ID, "导出", output, 0); err != nil {
		t.Fatal(err)
	}
	edit, err = svc.Get(edit.ID)
	if err != nil || edit.State != jobs.Done || edit.Items[0].State != jobs.Delivered {
		t.Fatalf("delivery state=%s error=%v", edit.State, err)
	}
	if _, err = os.Stat(edit.Items[0].Receipt.Path); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(source)
	if err != nil || sha256.Sum256(after) != before {
		t.Fatal("source changed")
	}
	t.Logf("acceptance artifacts: %s", root)
}
