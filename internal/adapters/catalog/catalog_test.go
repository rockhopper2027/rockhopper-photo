//go:build sqlite_fts5

package catalog

import (
	"context"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func testCatalog(t testing.TB) *Catalog {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	c, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func makeJPEG(t testing.TB, path string, w int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, w, 5)), nil); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestImportRefreshRelocate(t *testing.T) {
	c := testCatalog(t)
	ctx := context.Background()
	a, b := t.TempDir(), t.TempDir()
	path := filepath.Join(a, "a.jpg")
	makeJPEG(t, path, 10)
	makeJPEG(t, filepath.Join(b, "a.jpg"), 11)
	sidecar := filepath.Join(a, "a.jpg.pp3")
	if err := os.WriteFile(sidecar, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, "bad.jpg"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(a, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	makeJPEG(t, filepath.Join(nested, "skip.jpg"), 5)
	if err := os.Symlink(filepath.Join(b, "a.jpg"), filepath.Join(a, "link.jpg")); err != nil {
		t.Fatal(err)
	}
	for i, directory := range []string{a, b, a} {
		imported, err := c.Import(ctx, directory, nil)
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 && (imported.Added != 0 || imported.Updated != 0 || imported.Duplicates != 2) {
			t.Fatalf("reimport counts: %+v", imported)
		}
	}
	all, err := c.List(ctx, Query{})
	if err != nil || len(all) != 3 {
		t.Fatalf("photos=%#v err=%v", all, err)
	}
	var p Photo
	for _, photo := range all {
		if photo.Path == path {
			p = photo
		}
	}
	if p.Width != 10 || !p.TakenAt.IsZero() || p.ID == 0 {
		t.Fatalf("unexpected photo %#v", p)
	}
	stars := 4
	if err = c.Organize(ctx, []int64{p.ID}, Change{Stars: &stars}); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(b, "relocated.jpg")
	if err = os.Rename(path, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Import(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Verify(ctx, p.ID, p.Revision); !errors.Is(err, ErrSourceUnavailable) {
		t.Fatalf("verify missing: %v", err)
	}
	if _, err = c.Relocate(ctx, p.ID, filepath.Join(b, "a.jpg")); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("relocate different image: %v", err)
	}
	if p, err = c.Relocate(ctx, p.ID, newPath); err != nil || p.Stars != 4 {
		t.Fatalf("relocate identical image %#v: %v", p, err)
	}
	if out, err := c.VerifiedUploadJPEG(ctx, p.ID, p.Revision, 100); err != nil || len(out) == 0 {
		t.Fatalf("verified upload len=%d: %v", len(out), err)
	}
	makeJPEG(t, newPath, 12)
	if out, err := c.VerifiedUploadJPEG(ctx, p.ID, p.Revision, 100); !errors.Is(err, ErrSourceChanged) || out != nil {
		t.Fatalf("replacement upload len=%d: %v", len(out), err)
	}
	if _, err = c.Verify(ctx, p.ID, p.Revision); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("verify changed: %v", err)
	}
	if _, err = c.Import(ctx, b, nil); err != nil {
		t.Fatal(err)
	}
	after, err := c.List(ctx, Query{Directory: b})
	if err != nil || len(after) != 3 {
		t.Fatalf("versions=%#v err=%v", after, err)
	}
	for _, version := range after {
		if version.Path != newPath {
			continue
		}
		if version.ID == p.ID && (version.Stars != 4 || version.Available) {
			t.Fatalf("changed old identity: %#v", version)
		}
		if version.ID != p.ID && (version.Stars != 0 || !version.Available || version.Width != 12) {
			t.Fatalf("new image inherited old decisions: %#v", version)
		}
	}
	if data, err := os.ReadFile(sidecar); err != nil || string(data) != "original" {
		t.Fatalf("sidecar changed: %q %v", data, err)
	}
}

func TestSearchEvidenceAndCorrection(t *testing.T) {
	c := testCatalog(t)
	ctx := context.Background()
	dir := t.TempDir()
	for _, name := range []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg", "e.jpg"} {
		makeJPEG(t, filepath.Join(dir, name), 10)
	}
	if _, err := c.Import(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	photos, err := c.List(ctx, Query{Sort: "name"})
	if err != nil || len(photos) != 5 {
		t.Fatalf("photos=%v err=%v", photos, err)
	}
	records := []Recognition{
		{Description: "云雾笼罩山脊", Tags: []string{"雾"}, Evidence: map[string]Evidence{"无人": Match}},
		{Description: "静谧的湖泊", Evidence: map[string]Evidence{"没有人": NoMatch}},
		{Description: "夜间的营地"},
		{Error: "timed out"},
	}
	for i := range records {
		records[i].PhotoID, records[i].Revision, records[i].Model = photos[i].ID, photos[i].Revision, "sample-model"
		if err = c.SaveRecognition(ctx, records[i]); err != nil {
			t.Fatal(err)
		}
	}
	answer, err := c.Search(ctx, Query{Text: "没有人"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []Evidence{Match, NoMatch, Insufficient, Unrecognized, Failed} {
		if answer.Counts[state] != 1 {
			t.Fatalf("unexpected evidence counts: %#v", answer.Counts)
		}
	}
	for _, term := range []string{"山脊", "云雾笼", "雾"} {
		if found, err := c.List(ctx, Query{Text: term}); err != nil || len(found) != 1 || found[0].ID != photos[0].ID {
			t.Fatalf("term %s found %#v err=%v", term, found, err)
		}
	}
	if found, err := c.List(ctx, Query{Text: "山脊", Terms: []string{"无人"}, IDs: []int64{photos[0].ID}}); err != nil || len(found) != 1 {
		t.Fatalf("combined search found %#v err=%v", found, err)
	}
	album, err := c.CreateAlbum(ctx, "手工分类")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Organize(ctx, []int64{photos[0].ID}, Change{RemoveTags: []string{"雾"}, AddTags: []string{"阴雨"}, AlbumID: album}); err != nil {
		t.Fatal(err)
	}
	records[0].Model = "updated"
	if err = c.SaveRecognition(ctx, records[0]); err != nil {
		t.Fatal(err)
	}
	if found, err := c.List(ctx, Query{Text: "雾"}); err != nil || len(found) != 0 {
		t.Fatalf("rejected suggestion returned %#v err=%v", found, err)
	}
	if err = c.SetExported(ctx, photos[0].ID, photos[0].Revision); err != nil {
		t.Fatal(err)
	}
	if err = c.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	if found, err := c.List(ctx, Query{Text: "雾"}); err != nil || len(found) != 1 || !found[0].Exported {
		t.Fatalf("undo found %#v err=%v", found, err)
	}
	if found, err := c.List(ctx, Query{AlbumID: album}); err != nil || len(found) != 0 {
		t.Fatalf("undo album=%#v err=%v", found, err)
	}
	if cached, err := c.FindRecognition(ctx, records[0]); err != nil || cached.Description == "" {
		t.Fatalf("reusable result %#v err=%v", cached, err)
	}
	if err = c.ClearRecognitions(ctx); err != nil {
		t.Fatal(err)
	}
	if result, err := c.Search(ctx, Query{Text: "无人"}); err != nil || result.Counts[Unrecognized] != 5 {
		t.Fatalf("cleared results %#v err=%v", result, err)
	}
}

func BenchmarkCatalog100k(b *testing.B) {
	ctx := context.Background()
	c := testCatalog(b)
	_, err := c.db.Exec(`WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<100000)
	INSERT INTO catalog_photos(dir,name,path,format,revision,camera,problem,width,height,orientation,taken,size,modified,stars)
	SELECT '/example',printf('IMG_%06d.jpg',x),printf('/example/IMG_%06d.jpg',x),'JPEG','sample','camera','',1200,800,1,1700000000000000000+x*1000000000,1000000,0,x%6 FROM seq`)
	if err != nil {
		b.Fatal(err)
	}
	_, err = c.db.Exec(`INSERT INTO catalog_recognition (photo,revision,connection,model,requirement,prompt,rules,created,description,tags,uncertain,evidence,problem)
	SELECT id,revision,'test','test','','','',0,CASE WHEN id%3=0 THEN '雾中的山脊' ELSE '阳光下的草原' END,'[]','[]','{}','' FROM catalog_photos WHERE id%2=0;
	INSERT INTO catalog_latest(photo,recognition) SELECT photo,id FROM catalog_recognition;
	INSERT INTO catalog_descriptions(rowid,description) SELECT id,description FROM catalog_recognition;`)
	if err != nil {
		b.Fatal(err)
	}
	for _, entry := range []struct {
		name  string
		query Query
	}{
		{"grid", Query{Limit: 60}},
		{"structured", Query{MinStars: 4, Format: "JPEG", Orientation: "landscape", Limit: 60}},
		{"trigram", Query{Text: "雾中的", MinStars: 4, Limit: 60}},
		{"short_narrow", Query{Text: "山脊", Since: time.Unix(1700090000, 0), Limit: 60}},
		{"short_global", Query{Text: "雾", Limit: 60}},
	} {
		b.Run(entry.name, func(b *testing.B) {
			var elapsed []time.Duration
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if entry.query.Text == "" {
					if _, err := c.List(ctx, entry.query); err != nil {
						b.Fatal(err)
					}
					if _, _, err := c.Count(ctx, entry.query); err != nil {
						b.Fatal(err)
					}
				} else if _, err := c.Search(ctx, entry.query); err != nil {
					b.Fatal(err)
				}
				elapsed = append(elapsed, time.Since(start))
			}
			slices.Sort(elapsed)
			b.ReportMetric(float64(elapsed[(len(elapsed)-1)*95/100].Microseconds())/1000, "p95-ms")
		})
	}
}
