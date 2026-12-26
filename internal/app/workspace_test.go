package app

import (
	"autophoto/internal/adapters/media"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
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
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
)

func testWorkspace(t *testing.T) (*Workspace, []cat.Photo) {
	t.Helper()
	root := t.TempDir()
	store, err := sqlite.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if other, err := sqlite.Open(root); err == nil {
		other.Close()
		t.Fatal("workspace lease shared")
	}
	lib, err := cat.New(store.DB)
	if err != nil {
		t.Fatal(err)
	}
	w := &Workspace{Root: root, DB: store, Models: api.Store{DB: store.DB}, Library: lib}
	if err = w.Init(t.Context()); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var b bytes.Buffer
	if err = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 28, 20)), nil); err != nil {
		t.Fatal(err)
	}
	for n := range 30 {
		if err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("Subject-%02d.jpg", n)), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = lib.Import(t.Context(), dir, nil); err != nil {
		t.Fatal(err)
	}
	ps, err := lib.List(t.Context(), cat.Query{Sort: "name"})
	if err != nil || len(ps) != 30 {
		t.Fatal(err, len(ps))
	}
	return w, ps
}
func TestThirtyPhotoEvidenceAndRefusal(t *testing.T) {
	w, ps := testWorkspace(t)
	ctx := t.Context()
	for k, p := range ps[:20] {
		r := cat.Recognition{PhotoID: p.ID, Revision: p.Revision, Model: "test", Description: "山径", Evidence: map[string]cat.Evidence{}}
		switch {
		case k < 5:
			r.Evidence["登山杖"] = cat.Match
		case k < 17:
			r.Evidence["登山杖"] = cat.NoMatch
		default:
			r.Evidence["登山杖"] = cat.Insufficient
		}
		if k == 0 {
			r.Evidence["人"] = cat.NoMatch
		}
		if e := w.Library.SaveRecognition(ctx, r); e != nil {
			t.Fatal(e)
		}
	}
	found, e := w.Library.Search(ctx, cat.Query{Text: "登山杖"})
	if e != nil {
		t.Fatal(e)
	}
	for state, n := range map[cat.Evidence]int{cat.Match: 5, cat.NoMatch: 12, cat.Insufficient: 3, cat.Unrecognized: 10, cat.Failed: 0} {
		if found.Counts[state] != n {
			t.Fatal(found.Counts)
		}
	}
	var matches, unknown []int64
	for _, h := range found.Hits {
		if h.Evidence == cat.Match {
			matches = append(matches, h.Photo.ID)
		}
		if h.Evidence == cat.Insufficient {
			unknown = append(unknown, h.Photo.ID)
		}
	}
	narrowed, e := w.Library.Search(ctx, cat.Query{IDs: matches, Text: "无人"})
	if e != nil || narrowed.Counts[cat.Match] != 1 || narrowed.Counts[cat.Insufficient] != 4 {
		t.Fatal(narrowed.Counts, e)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	w.Jobs.Resolve = func(context.Context, string) (api.Connection, string, error) {
		return api.Connection{ID: "test", Version: 1, BaseURL: server.URL, Protocol: api.Chat, Model: "test", Capabilities: api.Capabilities{Vision: true}}, "", nil
	}
	onList, e := w.Library.List(ctx, cat.Query{IDs: unknown})
	if e != nil {
		t.Fatal(e)
	}
	j, e := w.Jobs.CreateOnce(ctx, jobs.Inspect, "看清登山杖", w.Refs(onList), 0, 0, "turn-1")
	if e != nil {
		t.Fatal(e)
	}
	repeat, e := w.Jobs.CreateOnce(ctx, jobs.Inspect, "看清登山杖", w.Refs(onList), 0, 0, "turn-1")
	if e != nil || repeat.ID != j.ID {
		t.Fatal("duplicate proposal", e)
	}
	if e = w.Jobs.Stop(j.ID, "取消"); e != nil {
		t.Fatal(e)
	}
	if e = w.Jobs.Run(ctx, j.ID, "授权", "", 0); e == nil || requests.Load() != 0 {
		t.Fatal("sent photo after refusal")
	}
}
func TestNamedScopeAndUndo(t *testing.T) {
	w, ps := testWorkspace(t)
	ctx := t.Context()
	r, message, specified, e := w.NamedScope(ctx, "提亮 Subject-05.jpg")
	if e != nil || !specified || len(r) != 1 || r[0].ID != ps[5].ID || strings.Contains(message, "Subject") {
		t.Fatal(r, message, e)
	}
	if _, _, _, e = w.NamedScope(ctx, "找 Missing.jpg"); e == nil {
		t.Fatal("missing file expanded scope")
	}
	if e = w.Library.CreateCollection(ctx, "雪山", []int64{ps[4].ID, ps[6].ID}); e != nil {
		t.Fatal(e)
	}
	r, message, specified, e = w.NamedScope(ctx, "在相册「雪山」挑一张")
	if e != nil || !specified || len(r) != 2 || strings.Contains(message, "雪山") {
		t.Fatal(r, message, e)
	}
	if e = w.Library.Undo(ctx); e != nil {
		t.Fatal(e)
	}
	if albums, e := w.Library.ListAlbums(ctx); e != nil || len(albums) != 0 {
		t.Fatal("album not undone", e)
	}
}

func TestPrivacyAfterDispatchAndRecovery(t *testing.T) {
	w, ps := testWorkspace(t)
	received := make(chan []byte, 1)
	release := make(chan struct{})
	var delivered atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		b, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if delivered.Add(1) == 1 {
			received <- b
			<-release
		}
		fmt.Fprint(out, `{"choices":[{"finish_reason":"stop","message":{"content":"{\\"description\\":\\"山径\\",\\"tags\\":[\\"山径\\"]}"}}]}`)
	}))
	defer server.Close()
	defer close(release)
	ctx := t.Context()
	w.Jobs.Resolve = func(context.Context, string) (api.Connection, string, error) {
		return api.Connection{ID: "test", Version: 1, BaseURL: server.URL, Protocol: api.Chat, Model: "test", Capabilities: api.Capabilities{Vision: true}}, "test-key", nil
	}
	j, e := w.Jobs.Create(ctx, jobs.Inspect, "光线", w.Refs(ps[:2]), 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	result := make(chan error, 1)
	go func() { result <- w.Jobs.Run(ctx, j.ID, "授权", "", 0) }()
	var b []byte
	select {
	case b = <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("request not received")
	}
	for _, token := range []string{ps[0].Name, ps[0].Revision, "test-key", w.Root, ps[0].Path, "Exif"} {
		if bytes.Contains(b, []byte(token)) {
			t.Fatal("private metadata in request")
		}
	}
	var body struct {
		Messages []struct{ Content json.RawMessage }
	}
	if json.Unmarshal(b, &body) != nil || len(body.Messages) != 2 {
		t.Fatal("invalid outbound payload")
	}
	var parts []struct {
		Image struct{ URL string } `json:"image_url"`
	}
	if json.Unmarshal(body.Messages[1].Content, &parts) != nil || len(parts) != 2 {
		t.Fatal("missing attachment")
	}
	jpg, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[1].Image.URL, "data:image/jpeg;base64,"))
	if e != nil || media.ValidateUploadJPEG(jpg, 1600) != nil {
		t.Fatal("invalid outgoing JPEG")
	}
	if e = w.Jobs.Run(ctx, j.ID, "授权", "", 0); e == nil {
		t.Fatal("duplicate claim")
	}
	if e = w.Jobs.Stop(j.ID, "撤销授权"); e != nil {
		t.Fatal(e)
	}
	select {
	case <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation stalled")
	}
	after, e := w.Jobs.Get(j.ID)
	if e != nil || !after.InFlight || after.State != jobs.Consent || delivered.Load() != 1 {
		t.Fatalf("revoked: %v %v", after.State, e)
	}
	if e = w.Jobs.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	after, e = w.Jobs.Get(j.ID)
	if e != nil || !strings.Contains(after.Reason, "结果未知") || after.State != jobs.Consent || delivered.Load() != 1 {
		t.Fatal("recovery silently retried")
	}
}

type offlineRing struct{}

func (offlineRing) Get(context.Context, string) (string, error) {
	return "", api.ErrSecureStoreUnavailable
}
func (offlineRing) Set(context.Context, string, string) error { return api.ErrSecureStoreUnavailable }
func (offlineRing) Delete(context.Context, string) error      { return api.ErrSecureStoreUnavailable }

func TestCredentialFallbackAndRoleIsolation(t *testing.T) {
	w, _ := testWorkspace(t)
	ctx := t.Context()
	w.Secure = offlineRing{}
	secret := "credential-test-only-0001"
	s := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("wrong auth")
			out.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(req.Body)
		if bytes.Contains(b, []byte("Subject-")) {
			t.Error("probe used private data")
		}
		switch {
		case bytes.Contains(b, []byte(`"stream":true`)):
			fmt.Fprint(out, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		case bytes.Contains(b, []byte(`"tools"`)):
			fmt.Fprint(out, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"p","function":{"name":"probe","arguments":"{}"}}]}}]}`)
		default:
			fmt.Fprint(out, `{"choices":[{"finish_reason":"stop","message":{"content":"OK"}}]}`)
		}
	}))
	defer s.Close()
	note, err := w.TestAndSave(ctx, api.Connection{Name: "测试", BaseURL: s.URL, Model: "test", Timeout: 5 * time.Second, Concurrency: 1, Protocol: api.Chat}, secret, []string{jobs.Chat})
	if err != nil || !strings.Contains(note, "仅本次会话") {
		t.Fatal(note, err)
	}
	c, key, err := w.Resolve(ctx, jobs.Chat)
	if err != nil || key != secret || !c.Capabilities.Tools || !c.Capabilities.Vision || !c.Capabilities.Streaming {
		t.Fatal("role probe or fallback", err)
	}
	if _, _, err = w.Resolve(ctx, jobs.Reviewer); err == nil {
		t.Fatal("unassigned role got fallback")
	}
	files, _ := filepath.Glob(filepath.Join(w.Root, "library.db*"))
	for _, p := range files {
		data, e := os.ReadFile(p)
		if e != nil || bytes.Contains(data, []byte(secret)) {
			t.Fatal("secret in storage or unavailable database", e)
		}
	}
	if err = w.DeleteConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, _, err = w.Resolve(ctx, jobs.Chat); err == nil {
		t.Fatal("removed connection still in use")
	}
	if _, e := w.Session.Get(ctx, c.KeyRef); e == nil {
		t.Fatal("session credential retained")
	}
}

func TestConcurrentIndexAndJournal(t *testing.T) {
	w, ps := testWorkspace(t)
	worker := func(p cat.Photo) error {
		for n := range 15 {
			r := cat.Recognition{PhotoID: p.ID, Revision: p.Revision, Model: "fixture", Description: "冬天", Tags: []string{"雪", "树林"}}
			if err := w.Library.SaveRecognition(t.Context(), r); err != nil {
				return err
			}
			if err := w.DB.Put("test-events", p.ID, n); err != nil {
				return err
			}
		}
		return nil
	}
	done := make(chan error, 5)
	for _, p := range ps[:5] {
		go func() { done <- worker(p) }()
	}
	for range 5 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func TestQuotedUTF8Scope(t *testing.T) {
	w, ps := testWorkspace(t)
	ctx := t.Context()
	dir := t.TempDir()
	name := "落日 之下 01.jpg"
	b, e := os.ReadFile(ps[0].Path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = w.Library.Import(ctx, dir, nil); e != nil {
		t.Fatal(e)
	}
	r, msg, yes, e := w.NamedScope(ctx, "修一下「"+name+"」")
	if e != nil || !yes || len(r) != 1 || strings.Contains(msg, "落日") {
		t.Fatal(e, r, msg)
	}
	if _, _, _, e = w.NamedScope(ctx, "修一下不存在的照片.ARW"); e == nil {
		t.Fatal("unknown name expanded scope")
	}
}
