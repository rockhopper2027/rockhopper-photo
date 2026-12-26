package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

func TestRetentionAcrossCacheEvictionAndRestart(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	open := func() (*Workspace, *sqlite.Store) {
		db, err := sqlite.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		lib, err := cat.New(db.DB)
		if err != nil {
			t.Fatal(err)
		}
		w := &Workspace{DB: db, Root: root, Library: lib, Models: api.Store{DB: db.DB}}
		if err = w.Init(ctx); err != nil {
			t.Fatal(err)
		}
		return w, db
	}
	w, db := open()
	p := w.Preferences()
	p.CacheMB = 1
	if err := w.Set(p); err != nil {
		t.Fatal(err)
	}
	sources := t.TempDir()
	for n := range 25 {
		im := image.NewRGBA(image.Rect(0, 0, 496, 340))
		for i := range im.Pix {
			im.Pix[i] = byte(i*29 + n*13 + i/7)
			if i%4 == 3 {
				im.Pix[i] = 255
			}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, im, nil); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sources, fmt.Sprintf("%02d.jpg", n)), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Library.Import(ctx, sources, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := w.Library.List(ctx, cat.Query{Limit: -1})
	if err != nil || len(rows) != 25 {
		t.Fatal(err)
	}
	photo := rows[0]
	rating := 5
	if err = w.Library.Organize(ctx, []int64{photo.ID}, cat.Change{Stars: &rating, AddTags: []string{"保留"}}); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "works"), 0700); err != nil {
		t.Fatal(err)
	}
	art := filepath.Join(root, "works", "trial.jpg")
	b, err := os.ReadFile(photo.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(art, b, 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := rt.Hash(art)
	if err != nil {
		t.Fatal(err)
	}
	candidate := rt.Candidate{Path: art, SHA256: sum}
	pending := jobs.Item{Ref: domain.Ref{ID: photo.ID, Revision: photo.Revision}, Output: candidate, State: jobs.Manual}
	if err = db.Put("jobs", 1, jobs.Job{ID: 1, Kind: jobs.Edit, Approved: true, State: jobs.Manual, Items: []jobs.Item{pending}}); err != nil {
		t.Fatal(err)
	}
	intent, err := rt.Prepare(candidate, filepath.Join(t.TempDir(), "already-published.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := rt.Publish(intent)
	if err != nil {
		t.Fatal(err)
	}
	// Crash after publication but before the DB receipt is committed.
	pending.State = jobs.Reviewed
	pending.Intent = &intent
	if err = db.Put("jobs", 2, jobs.Job{ID: 2, Kind: jobs.Edit, Approved: true, State: jobs.Running, Items: []jobs.Item{pending}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err = w.Cache.Load(ctx, r.Path, r.Revision, media.Quick, 512, nil); err != nil {
			t.Fatal(err)
		}
	}
	size, err := w.Cache.Usage()
	if err != nil || size > 1e6 || size == 0 {
		t.Fatal(size, err)
	}
	entries, _ := filepath.Glob(filepath.Join(root, "cache", "*", "*.preview"))
	if len(entries) >= len(rows) {
		t.Fatal("test did not exercise eviction")
	}
	if err = w.Cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	w, db = open()
	defer db.Close()
	if n, err := w.Cache.Usage(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if _, err = w.Cache.Load(ctx, photo.Path, photo.Revision, media.Quick, 512, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Cache.Usage(); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	restored, err := w.Library.Get(ctx, photo.ID)
	if err != nil || restored.Stars != 5 || len(restored.Tags) != 1 || !restored.Exported {
		t.Fatal("lost metadata", err)
	}
	for _, path := range []string{art, receipt.Path, photo.Path} {
		if hash, e := rt.Hash(path); e != nil || hash != sum {
			t.Fatal("changed file", e)
		}
	}
	j, err := w.Jobs.Get(1)
	if err != nil || !j.Approved || j.State != jobs.Manual || j.Calls != 0 {
		t.Fatal("pending decision lost", err)
	}
	j, err = w.Jobs.Get(2)
	if err != nil || j.State != jobs.Done || j.Items[0].Receipt != receipt || j.Calls != 0 {
		t.Fatal("receipt not reconciled", err)
	}
}

func TestDamagedMustPickCannotPublish(t *testing.T) {
	w, ps := testWorkspace(t)
	photo := ps[0]
	file := filepath.Join(w.Root, "invalid.jpg")
	if err := os.WriteFile(file, []byte("not a JPEG"), 0600); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	item := jobs.Item{Ref: domain.Ref{ID: photo.ID, Revision: photo.Revision, Pick: "必选", Protect: true}, State: jobs.Reviewed, Review: "模型曾通过", Output: rt.Candidate{Path: file, SHA256: photo.Revision}}
	j := jobs.Job{ID: 1, Kind: jobs.Edit, State: jobs.Ready, Approved: true, Items: []jobs.Item{item}}
	if err := w.DB.Put("jobs", 1, j); err != nil {
		t.Fatal(err)
	}
	if err := w.Jobs.RunShown(context.Background(), j, "导出", dst, 0); err != nil {
		t.Fatal(err)
	}
	current, err := w.Jobs.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, delivered, failed := current.Counts(); delivered != 0 || failed != 1 {
		t.Fatal(current.Summary())
	}
	if files, err := os.ReadDir(dst); err != nil || len(files) > 0 {
		t.Fatal("bad file escaped", err)
	}
	if err = w.Jobs.Run(t.Context(), 1, "接受复核", "", 0); err == nil {
		t.Fatal("hard failure bypassed")
	}
}
