//go:build sqlite_fts5

package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecursiveImportPairAndSmartAlbum(t *testing.T) {
	ctx := context.Background()
	c := testCatalog(t)
	root := t.TempDir()
	sub := filepath.Join(root, "event")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	makeJPEG(t, filepath.Join(root, "one.jpg"), 10)
	makeJPEG(t, filepath.Join(sub, "pair.jpg"), 10)
	if err := os.WriteFile(filepath.Join(sub, "pair.dng"), []byte("not a raw preview"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	makeJPEG(t, filepath.Join(outside, "outside.jpg"), 10)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	result, err := c.ImportRecursive(ctx, root, nil)
	if err != nil || result.Added != 3 {
		t.Fatalf("import %+v %v", result, err)
	}
	// A damaged RAW must not hide the usable JPEG.
	initial, err := c.List(ctx, Query{Directory: root, RecursiveDirectory: true, MergePairs: true})
	if err != nil || len(initial) != 3 {
		t.Fatalf("damaged RAW hides JPEG: %v %v", initial, err)
	}
	if _, err = c.db.ExecContext(ctx, `UPDATE catalog_photos SET problem='' WHERE format='DNG'`); err != nil {
		t.Fatal(err)
	}
	q := Query{Directory: root, RecursiveDirectory: true, MergePairs: true}
	photos, err := c.List(ctx, q)
	if err != nil || len(photos) != 2 {
		t.Fatalf("merged photos %v %v", photos, err)
	}
	q.Format = "JPEG"
	photos, err = c.List(ctx, q)
	if err != nil || len(photos) != 2 {
		t.Fatalf("JPEG filter %v %v", photos, err)
	}
	q.Format = ""
	if err = c.SaveSmartAlbum(ctx, "event", q); err != nil {
		t.Fatal(err)
	}
	albums, err := c.ListSmartAlbums(ctx)
	if err != nil || len(albums) != 1 {
		t.Fatalf("albums %v %v", albums, err)
	}
	makeJPEG(t, filepath.Join(sub, "later.jpg"), 10)
	if _, err = c.ImportRecursive(ctx, root, nil); err != nil {
		t.Fatal(err)
	}
	photos, err = c.List(ctx, albums[0].Query)
	if err != nil || len(photos) != 4 {
		t.Fatalf("dynamic result %v %v", photos, err)
	}
	if err = c.DeleteSmartAlbum(ctx, albums[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestShootingEventsAndSupplementIsolation(t *testing.T) {
	c := testCatalog(t)
	ctx := t.Context()
	ps := importPhotos(t, c, "a.jpg", "b.jpg", "c.jpg", "d.jpg")
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	for k, p := range ps {
		if _, err := c.db.Exec("UPDATE catalog_photos SET taken=? WHERE id=?", base.Add(time.Duration([]int{0, 5, 200, 210}[k])*time.Minute).UnixNano(), p.ID); err != nil {
			t.Fatal(err)
		}
	}
	dates, events, err := c.OrganizationGroups(ctx)
	if err != nil || len(dates) != 1 || dates[0].Count != 4 || len(events) != 2 {
		t.Fatal(dates, events, err)
	}
	for _, event := range events {
		subset, err := c.List(ctx, event.Query)
		if err != nil || len(subset) != 2 {
			t.Fatal(subset, err)
		}
	}
	for k, outcome := range []Evidence{Match, Insufficient, NoMatch} {
		if err := c.SaveRecognition(ctx, Recognition{PhotoID: ps[k].ID, Revision: ps[k].Revision, Model: "test", Evidence: map[string]Evidence{"夜景": outcome}}); err != nil {
			t.Fatal(err)
		}
	}
	for kind, photo := range map[Evidence]int{Insufficient: 1, Unrecognized: 3} {
		r, err := c.Search(ctx, Query{Text: "夜景", Supplement: kind})
		if err != nil || r.Counts[Match] != 1 || len(r.Hits) != 1 || r.Hits[0].Photo.ID != ps[photo].ID {
			t.Fatal(r, err)
		}
	}
}
