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
	"os/exec"
	"path/filepath"
	"strconv"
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

func batchService(t *testing.T, root, url string) (*jobs.Service, *sqlite.Store, *catalog.Catalog) {
	t.Helper()
	db, e := sqlite.Open(filepath.Join(root, "db"))
	if e != nil {
		t.Fatal(e)
	}
	lib, e := catalog.New(db.DB)
	if e != nil {
		db.Close()
		t.Fatal(e)
	}
	eng, e := rt.Detect(context.Background(), "", "")
	if e != nil {
		db.Close()
		t.Fatal(e)
	}
	c := api.Connection{ID: "test", Version: 1, BaseURL: url, Protocol: api.Chat, Model: "test", Capabilities: api.Capabilities{Vision: true}}
	svc := &jobs.Service{Journal: db, Library: lib, Root: root, Client: api.NewClient(), Engine: func(context.Context) (rt.Engine, error) { return eng, nil }, Resolve: func(context.Context, string) (api.Connection, string, error) { return c, "", nil }}
	return svc, db, lib
}

// A real process exit occurs after the in-flight checkpoint for the second
// review but before its HTTP dispatch. No secret or personal image is used.
func TestBatchCrashHelper(t *testing.T) {
	root := os.Getenv("AUTO_PHOTO_BATCH_CHILD")
	if root == "" {
		t.Skip("subprocess only")
	}
	id, e := strconv.ParseInt(os.Getenv("AUTO_PHOTO_BATCH_ID"), 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	svc, db, _ := batchService(t, root, os.Getenv("AUTO_PHOTO_BATCH_URL"))
	defer db.Close()
	svc.Notify = func() {
		j, e := svc.Get(id)
		if e == nil && j.InFlight && j.Calls == 4 {
			os.Exit(77)
		}
	}
	if e = svc.Run(context.Background(), id, "采用", "", 0); e != nil {
		t.Fatal(e)
	}
	t.Fatal("expected process exit")
}
func TestBatchRecoveryWithRealEngine(t *testing.T) {
	source := os.Getenv("AUTOPHOTO_TEST_ARW")
	if source == "" {
		t.Skip("set AUTOPHOTO_TEST_ARW to a permitted ARW sample")
	}
	raw, e := os.ReadFile(source)
	if e != nil {
		t.Fatal(e)
	}
	original := sha256.Sum256(raw)
	root := t.TempDir()
	input := filepath.Join(root, "input")
	if e = os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"one.ARW", "two.ARW"} {
		if e = os.WriteFile(filepath.Join(input, name), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	var plans, reviews atomic.Int32
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
		answer := `{"intent":"自然显影","exposure":0.1}`
		if strings.Contains(string(b), "核对用户要求") {
			reviews.Add(1)
			if fail.CompareAndSwap(true, false) {
				w.Header().Set("Retry-After", "31")
				w.WriteHeader(429)
				fmt.Fprint(w, `{"error":{"code":"rate_limit_exceeded"}}`)
				return
			}
			answer = `{"verdict":"pass","reason":"细节保留"}`
		} else {
			plans.Add(1)
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"content": answer}}}})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	svc, db, lib := batchService(t, root, server.URL)
	if _, e = lib.Import(ctx, input, nil); e != nil {
		t.Fatal(e)
	}
	photos, e := lib.List(ctx, catalog.Query{Limit: 10})
	if e != nil || len(photos) != 2 {
		t.Fatalf("import %d: %v", len(photos), e)
	}
	refs := []domain.Ref{}
	for _, p := range photos {
		refs = append(refs, domain.Ref{ID: p.ID, Revision: p.Revision, Protect: true})
	}
	first, e := svc.Create(ctx, jobs.Edit, "第一版保留构图", refs, 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, first.ID, "授权", "", 0); e != nil {
		t.Fatal(e)
	}
	first, e = svc.Get(first.ID)
	if e != nil || first.State != jobs.Trial || first.Items[1].Baseline.Path != "" || reviews.Load() != 0 {
		t.Fatalf("first trial state=%s reviews=%d error=%v", first.State, reviews.Load(), e)
	}
	second, e := svc.Create(ctx, jobs.Edit, "第二版保留构图", refs, first.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, second.ID, "授权", "", 0); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.State != jobs.Trial || second.Items[1].Baseline.Path != "" || reviews.Load() != 0 || !second.Items[0].Protect {
		t.Fatalf("second trial state=%s reviews=%d error=%v", second.State, reviews.Load(), e)
	}
	firstHash, e := rt.Hash(first.Items[0].Output.Path)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestBatchCrashHelper$", "-test.timeout=5m")
	child.Env = append(os.Environ(), "AUTO_PHOTO_BATCH_CHILD="+root, "AUTO_PHOTO_BATCH_ID="+strconv.FormatInt(second.ID, 10), "AUTO_PHOTO_BATCH_URL="+server.URL)
	out, e := child.CombinedOutput()
	exit, ok := e.(*exec.ExitError)
	if !ok || exit.ExitCode() != 77 {
		t.Fatalf("child did not crash at checkpoint: %v %s", e, out)
	}
	svc, db, lib = batchService(t, root, server.URL)
	defer db.Close()
	if e = svc.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.State != jobs.Paused || !second.InFlight || !strings.Contains(second.Reason, "结果未知") || reviews.Load() != 1 {
		t.Fatalf("recovery state=%s reason=%s reviews=%d err=%v", second.State, second.Reason, reviews.Load(), e)
	}
	firstReview := second.Items[0].Review
	firstOutput := second.Items[0].Output.SHA256
	fail.Store(true)
	if e = svc.Run(ctx, second.ID, "继续", "", 0); e == nil {
		t.Fatal("expected rate limit pause")
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.State != jobs.Paused || reviews.Load() != 2 {
		t.Fatalf("limit state=%s reviews=%d error=%v", second.State, reviews.Load(), e)
	}
	if e = svc.Run(ctx, second.ID, "继续", "", 0); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.State != jobs.Ready || reviews.Load() != 3 || second.Items[0].Review != firstReview || second.Items[0].Output.SHA256 != firstOutput {
		t.Fatalf("resume state=%s reviews=%d err=%v", second.State, reviews.Load(), e)
	}
	target := filepath.Join(root, "export")
	if e = os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	conflict := filepath.Join(target, second.Filename(second.Items[1], photos[1]))
	marker := []byte("existing file")
	if e = os.WriteFile(conflict, marker, 0600); e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, second.ID, "导出", target, 0); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.Items[0].State != jobs.Delivered || second.Items[1].State != jobs.Failed {
		t.Fatalf("conflict state=%s items=%s,%s err=%v", second.State, second.Items[0].State, second.Items[1].State, e)
	}
	if b, e := os.ReadFile(conflict); e != nil || string(b) != string(marker) {
		t.Fatal("conflict file overwritten")
	}
	delivered := second.Items[0].Receipt.Path
	deliveredHash, e := rt.Hash(delivered)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(conflict); e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, second.ID, "继续", "", 0); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, second.ID, "导出", target, 0); e != nil {
		t.Fatal(e)
	}
	second, e = svc.Get(second.ID)
	if e != nil || second.State != jobs.Done || second.Items[1].State != jobs.Delivered || reviews.Load() != 3 {
		t.Fatalf("retry state=%s reviews=%d err=%v", second.State, reviews.Load(), e)
	}
	secondDelivered := second.Items[1].Receipt.Path
	secondHash, e := rt.Hash(secondDelivered)
	if e != nil {
		t.Fatal(e)
	}
	revision, e := svc.Create(ctx, jobs.Edit, "单独修订，保留构图", []domain.Ref{refs[1]}, second.ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Run(ctx, revision.ID, "授权", "", 0); e != nil {
		t.Fatal(e)
	}
	revision, e = svc.Get(revision.ID)
	if e != nil || revision.State != jobs.Ready || !revision.Items[0].Protect {
		t.Fatalf("revision state=%s err=%v", revision.State, e)
	}
	if e = svc.Run(ctx, revision.ID, "导出", target, 0); e != nil {
		t.Fatal(e)
	}
	revision, e = svc.Get(revision.ID)
	if e != nil || revision.State != jobs.Done || revision.Items[0].Receipt.Path == secondDelivered {
		t.Fatalf("revision delivery state=%s err=%v", revision.State, e)
	}
	if h, e := rt.Hash(secondDelivered); e != nil || h != secondHash {
		t.Fatal("revision modified prior delivered file")
	}
	if h, e := rt.Hash(delivered); e != nil || h != deliveredHash {
		t.Fatal("completed delivery changed")
	}
	if h, e := rt.Hash(first.Items[0].Output.Path); e != nil || h != firstHash {
		t.Fatal("first trial modified")
	}
	if h, e := os.ReadFile(source); e != nil || sha256.Sum256(h) != original {
		t.Fatal("source modified")
	}
	_ = lib
}
