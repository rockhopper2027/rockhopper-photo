package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/sqlite"
)

// Exercise the current query and supplemental paths without sending a
// request, opening the user's workspace, or changing the original study.
func TestReplayColor24(t *testing.T) {
	file := os.Getenv("AUTOPHOTO_COLOR24_DB")
	if file == "" {
		t.Skip("requires a standalone offline Color 24 demo database")
	}
	dir := t.TempDir()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "library.db"), data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	lib, err := catalog.New(db.DB)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile("../../docs/measurements/color24/retrieval.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []Retrieval
	if err = json.Unmarshal(original, &samples); err != nil || len(samples) != 6 {
		t.Fatal(err, len(samples))
	}
	for _, test := range samples {
		q := catalog.Query{Terms: test.Terms, MatchesOnly: true, Limit: 10}
		matches, err := lib.Search(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, h := range matches.Hits {
			if h.Evidence != catalog.Match {
				t.Fatal("scope expanded")
			}
			ids = append(ids, h.Photo.ID)
		}
		if !slices.Equal(ids, test.IDs) {
			t.Fatalf("%s matches %v, expected %v", test.Name, ids, test.IDs)
		}
		q.MatchesOnly = false
		q.Supplement = catalog.Insufficient
		q.Limit = 12
		related, err := lib.Search(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range related.Hits {
			if h.Evidence != catalog.Insufficient || slices.Contains(ids, h.Photo.ID) {
				t.Fatal("supplement overlap")
			}
		}
		if test.Name == "夜景" && len(related.Hits) != 4 {
			t.Fatalf("unexpected low-light evidence: %d", len(related.Hits))
		}
		t.Logf("%s matches=%d possible=%d unrecognized=%d", test.Name, matches.Counts[catalog.Match], len(related.Hits), matches.Counts[catalog.Unrecognized])
	}
}
