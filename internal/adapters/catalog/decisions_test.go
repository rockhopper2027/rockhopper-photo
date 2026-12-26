//go:build sqlite_fts5

package catalog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func importPhotos(t *testing.T, c *Catalog, names ...string) []Photo {
	t.Helper()
	dir := t.TempDir()
	for i, name := range names {
		makeJPEG(t, filepath.Join(dir, name), i+5)
	}
	ctx := context.Background()
	if _, err := c.Import(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	photos, err := c.List(ctx, Query{Sort: "name"})
	if err != nil || len(photos) != len(names) {
		t.Fatalf("imported=%v err=%v", photos, err)
	}
	return photos
}

func TestAcceptSuggestionsIndividuallyAndUndo(t *testing.T) {
	ctx := context.Background()
	c := testCatalog(t)
	photos := importPhotos(t, c, "a.jpg", "b.jpg", "c.jpg")
	r1 := Recognition{PhotoID: photos[0].ID, Revision: photos[0].Revision, Model: "sample", Tags: []string{"素描", "不要"}, Description: "不要出现的字样"}
	r2 := Recognition{PhotoID: photos[1].ID, Revision: photos[1].Revision, Model: "sample", Tags: []string{"海面"}}
	for _, r := range []Recognition{r1, r2} {
		if err := c.SaveRecognition(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Organize(ctx, []int64{photos[0].ID}, Change{RemoveTags: []string{"不要"}, AddTags: []string{"手工"}}); err != nil {
		t.Fatal(err)
	}
	available, err := c.Latest(ctx, photos[0].ID)
	if err != nil || !slices.Equal(available.Tags, []string{"素描"}) {
		t.Fatalf("available=%+v err=%v", available, err)
	}
	if err = c.AcceptSuggestions(ctx, []int64{photos[0].ID, -5}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("accept rollback: %v", err)
	}
	current, err := c.Get(ctx, photos[0].ID)
	if err != nil || !slices.Equal(current.Tags, []string{"手工"}) {
		t.Fatalf("partial accept=%+v err=%v", current, err)
	}
	ids := []int64{photos[1].ID, photos[0].ID, photos[0].ID, photos[2].ID}
	if err = c.AcceptSuggestions(ctx, ids); err != nil {
		t.Fatal(err)
	}
	for i, wanted := range [][]string{{"手工", "素描"}, {"海面"}, nil} {
		current, err = c.Get(ctx, photos[i].ID)
		if err != nil || !slices.Equal(current.Tags, wanted) {
			t.Fatalf("photo %d tags=%v want=%v err=%v", i, current.Tags, wanted, err)
		}
	}
	if err = c.AcceptSuggestions(ctx, ids); err != nil {
		t.Fatal(err)
	}
	available, err = c.Latest(ctx, photos[0].ID)
	if err != nil || len(available.Tags) != 0 {
		t.Fatalf("accepted tags still pending: %v %v", available.Tags, err)
	}
	original, err := c.FindRecognition(ctx, r1)
	if err != nil || len(original.Tags) != 2 {
		t.Fatalf("reusable result was modified: %+v %v", original, err)
	}
	if err = c.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	one, e1 := c.Get(ctx, photos[0].ID)
	two, e2 := c.Get(ctx, photos[1].ID)
	if e1 != nil || e2 != nil || !slices.Equal(one.Tags, []string{"手工"}) || len(two.Tags) != 0 {
		t.Fatalf("undo photo one=%v photo two=%v err=%v,%v", one.Tags, two.Tags, e1, e2)
	}
	available, err = c.Latest(ctx, photos[0].ID)
	if err != nil || !slices.Equal(available.Tags, []string{"素描"}) {
		t.Fatalf("undo suggestions=%v err=%v", available.Tags, err)
	}
	search, err := c.Search(ctx, Query{Text: "不要"})
	if err != nil || search.Counts[NoMatch] != 1 || search.Counts[Match] != 0 {
		t.Fatalf("rejected text returned from description: %+v %v", search, err)
	}
}

func TestManualPresenceOverridesModelEvidence(t *testing.T) {
	c := testCatalog(t)
	ctx := context.Background()
	p := importPhotos(t, c, "p.jpg")[0]
	r := Recognition{PhotoID: p.ID, Revision: p.Revision, Model: "sample", Tags: []string{"无人"}, Evidence: map[string]Evidence{"无人": Match}}
	if err := c.SaveRecognition(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := c.Organize(ctx, []int64{p.ID}, Change{AddTags: []string{"有人"}}); err != nil {
		t.Fatal(err)
	}
	answer, err := c.Search(ctx, Query{Text: "没有人"})
	if err != nil || answer.Counts[NoMatch] != 1 {
		t.Fatalf("manual correction lost: %+v %v", answer, err)
	}
	answer, err = c.Search(ctx, Query{Text: "人"})
	if err != nil || answer.Counts[Match] != 1 || answer.Hits[0].Basis != "manual tags" {
		t.Fatalf("manual basis: %+v %v", answer, err)
	}
	latest, err := c.Latest(ctx, p.ID)
	if err != nil || len(latest.Tags) != 0 {
		t.Fatalf("contradictory model suggestion: %v %v", latest.Tags, err)
	}
	if hits, err := c.List(ctx, Query{Tag: "没有人"}); err != nil || len(hits) != 0 {
		t.Fatalf("contradictory model tag filter: %v %v", hits, err)
	}
}

func TestSnapshotOrderAndEmptyScope(t *testing.T) {
	ctx := context.Background()
	c := testCatalog(t)
	p := importPhotos(t, c, "a.jpg", "b.jpg", "c.jpg", "d.jpg")
	ordered := []int64{p[3].ID, p[1].ID, p[3].ID, p[2].ID, p[0].ID}
	for _, index := range []int{0, 1, 3} {
		if err := c.SaveRecognition(ctx, Recognition{PhotoID: p[index].ID, Revision: p[index].Revision, Model: "sample", Tags: []string{"山脊"}}); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		query Query
		want  []int64
	}{
		{Query{IDs: ordered, Limit: 2, Offset: 1}, []int64{p[1].ID, p[2].ID}},
		{Query{IDs: ordered, Text: "山脊", Limit: 2, Offset: 1}, []int64{p[1].ID, p[0].ID}},
		{Query{IDs: ordered, Sort: "name", Limit: 2, Offset: 1}, []int64{p[1].ID, p[2].ID}},
		{Query{IDs: []int64{}, Limit: -1}, []int64{}},
	}
	for _, test := range tests {
		photos, err := c.List(ctx, test.query)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, 0, len(photos))
		for _, photo := range photos {
			ids = append(ids, photo.ID)
		}
		if !reflect.DeepEqual(ids, test.want) || photos == nil {
			t.Fatalf("query %+v = %v want=%v", test.query, ids, test.want)
		}
	}
	answer, err := c.Search(ctx, Query{IDs: ordered, Text: "山脊", Limit: 1, Offset: 2})
	if err != nil || len(answer.Hits) != 1 || answer.Hits[0].Photo.ID != p[2].ID || answer.Counts[Match] != 3 || answer.Counts[Unrecognized] != 1 {
		t.Fatalf("snapshot evidence ordering: %+v %v", answer, err)
	}
	matches, err := c.Search(ctx, Query{IDs: ordered, Text: "山脊", MatchesOnly: true, Limit: 1, Offset: 2})
	if err != nil || len(matches.Hits) != 1 || matches.Hits[0].Photo.ID != p[0].ID || matches.Counts[Unrecognized] != 1 {
		t.Fatalf("matching page while preserving wider counts: %+v %v", matches, err)
	}
	empty, err := c.Search(ctx, Query{IDs: []int64{}, Text: "山脊"})
	if err != nil || empty.Hits == nil || len(empty.Hits) != 0 || len(empty.Counts) != 0 {
		t.Fatalf("empty: %+v %v", empty, err)
	}
	count, known, err := c.Count(ctx, Query{IDs: []int64{}})
	if err != nil || count != 0 || known != 0 {
		t.Fatalf("empty counts: %d/%d %v", count, known, err)
	}
}

func TestVerifyOfflineAndRelocateCollision(t *testing.T) {
	ctx := context.Background()
	c := testCatalog(t)
	p := importPhotos(t, c, "a.jpg")[0]
	original, err := os.ReadFile(p.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(p.Path); err != nil {
		t.Fatal(err)
	}
	if found, err := c.Verify(ctx, p.ID, p.Revision); !errors.Is(err, ErrSourceUnavailable) || found.Available {
		t.Fatalf("removed source verify: %+v %v", found, err)
	}
	if err = os.WriteFile(p.Path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := c.Verify(ctx, p.ID, p.Revision); err != nil || !found.Available {
		t.Fatalf("returned source verify: %+v %v", found, err)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "copy.jpeg")
	if err = os.WriteFile(dest, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Import(ctx, dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Relocate(ctx, p.ID, dest); !errors.Is(err, ErrLocationInUse) {
		t.Fatalf("relocate collision: %v", err)
	}
	if current, err := c.Get(ctx, p.ID); err != nil || current.Path != p.Path {
		t.Fatalf("collision changed old record: %+v %v", current, err)
	}
}
