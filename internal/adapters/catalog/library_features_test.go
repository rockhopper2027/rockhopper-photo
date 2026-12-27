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

func TestLocalSearchNamesAndEvidence(t *testing.T) {
	c := testCatalog(t)
	ctx := t.Context()
	ps := importPhotos(t, c, "mycity.jpg", "city2.jpg", "city.jpg", "DSC_10 3.jpg", "other.jpg")
	if err := c.Organize(ctx, []int64{ps[4].ID}, Change{AddTags: []string{"city"}}); err != nil {
		t.Fatal(err)
	}
	q := Query{Terms: []string{"CITY"}, IncludeNames: true, MatchesOnly: true, Limit: 2}
	hits, err := c.Search(ctx, q)
	if err != nil || hits.Counts[Match] != 4 || hits.Counts[Unrecognized] != 1 || len(hits.Hits) != 2 {
		t.Fatalf("matches and counts: %+v %v", hits, err)
	}
	for _, h := range hits.Hits {
		if h.Basis != "filename" || h.Photo.Name == "mycity.jpg" {
			t.Fatal("prefix comes first", h)
		}
	}
	q.Offset = 2
	rest, err := c.List(ctx, q)
	if err != nil || len(rest) != 2 || rest[0].Name != "mycity.jpg" || rest[1].Name != "other.jpg" {
		t.Fatal("pagination or mixed tags", rest, err)
	}
	q = Query{Terms: []string{"city.jpg"}, IncludeNames: true, Format: "JPEG", MatchesOnly: true}
	hits, err = c.Search(ctx, q)
	if err != nil || len(hits.Hits) != 2 || hits.Hits[0].Photo.Name != "city.jpg" {
		t.Fatal("exact name first", hits, err)
	}
	q.IDs = []int64{ps[2].ID}
	q.Terms = []string{"DSC_10", "3.jpg"}
	files, err := c.List(ctx, q)
	if err != nil || len(files) != 1 || files[0].Name != "DSC_10 3.jpg" {
		t.Fatal("spaces and snapshot", files, err)
	}
	q.Terms = []string{"city"}
	if files, err = c.List(ctx, q); err != nil || len(files) != 0 {
		t.Fatal("escaped scope", files, err)
	}
	// A visual query must not promote an unrecognized file based on its name.
	if files, err = c.List(ctx, Query{Text: "city.jpg"}); err != nil || len(files) != 0 {
		t.Fatal("content-only lookup", files, err)
	}
}

func TestOpenFilesDoesNotScanOrMarkSiblings(t *testing.T) {
	c := testCatalog(t)
	ctx := t.Context()
	a, b := t.TempDir(), t.TempDir()
	original := filepath.Join(a, "earlier.jpg")
	makeJPEG(t, original, 14)
	if _, err := c.Import(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	older, err := c.List(ctx, Query{})
	if err != nil || len(older) != 1 {
		t.Fatal(older, err)
	}
	unselected := filepath.Join(a, "unselected.jpg")
	first, second := filepath.Join(a, "DSC.JPG"), filepath.Join(b, "DSC.JPG")
	makeJPEG(t, first, 22)
	makeJPEG(t, second, 18)
	makeJPEG(t, unselected, 6)
	link := filepath.Join(b, "link.jpg")
	if err = os.Symlink(unselected, link); err != nil {
		t.Fatal(err)
	}
	ids, skipped, err := c.ImportFiles(ctx, []string{second, first, first, link, a, "bad.txt"})
	if err != nil || len(ids) != 2 || skipped != 3 {
		t.Fatalf("files: %v skipped: %d err: %v", ids, skipped, err)
	}
	got, err := c.List(ctx, Query{IDs: ids})
	if err != nil || len(got) != 2 || got[0].Path != second || got[1].Path != first {
		t.Fatal(got, err)
	}
	all, err := c.List(ctx, Query{})
	if err != nil || len(all) != 3 {
		t.Fatal("unselected sibling indexed", all, err)
	}
	prev, err := c.Get(ctx, older[0].ID)
	if err != nil || !prev.Available {
		t.Fatal("sibling marked missing", prev, err)
	}
	rating := 4
	remove := true
	if err = c.Organize(ctx, ids[0:1], Change{Stars: &rating, Removed: &remove}); err != nil {
		t.Fatal(err)
	}
	reopened, _, err := c.ImportFiles(ctx, []string{second})
	if err != nil || len(reopened) != 1 || reopened[0] != ids[0] {
		t.Fatal("reopen", err, reopened)
	}
	p, err := c.Get(ctx, ids[0])
	if err != nil || p.Removed || p.Stars != rating {
		t.Fatal(p, err)
	}
}
