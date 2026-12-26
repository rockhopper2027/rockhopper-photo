package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cat "autophoto/internal/adapters/catalog"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/domain"
)

func TestSceneSeparationAndQuality(t *testing.T) {
	f := analyze(image.NewGray(image.Rect(0, 0, 64, 64)))
	if !strings.Contains(f.warning, "纹理") || !strings.Contains(f.warning, "暗部") {
		t.Fatal(f)
	}
	f.at = time.Now()
	fresh, late, unrelated := f, f, f
	fresh.at = f.at.Add(time.Second)
	late.at = f.at.Add(3 * time.Minute)
	for k := range unrelated.tiles {
		unrelated.tiles[k] = 180
	}
	groups := assignScenes([]signature{f, unrelated, fresh, late})
	if !slices.Equal(groups, []int{1, 2, 1, 3}) {
		t.Fatal(groups)
	}
	legacy := Job{Items: make([]Item, 13)}
	if legacy.GroupKey(0) == legacy.GroupKey(12) {
		t.Fatal("legacy request boundaries lost")
	}
}

func TestTripWorkflow(t *testing.T) {
	path := os.Getenv("AUTOPHOTO_TEST_ENGINE")
	if path == "" {
		t.Skip("requires a real local RawTherapee engine")
	}
	f := setupEditFixture(t)
	svc := f.service
	svc.Engine = func(ctx context.Context) (rt.Engine, error) { return rt.Probe(ctx, path) }
	dir := t.TempDir()
	const total = 500
	for n := range total {
		if err := os.Link(f.photos[0].Path, filepath.Join(dir, fmt.Sprintf("%03d.jpg", n))); err != nil {
			t.Fatal(err)
		}
	}
	lib := svc.Library.(*cat.Catalog)
	if _, err := lib.Import(t.Context(), dir, nil); err != nil {
		t.Fatal(err)
	}
	db := svc.Journal.(*sqlite.Store)
	// 30 bursts of the same local fixture. No remote service or aesthetic score.
	if _, err := db.DB.Exec("UPDATE catalog_photos SET taken=?+CAST(substr(name,1,3) AS INTEGER)*30/500*? WHERE dir=?", time.Now().UnixNano(), int64(5*time.Minute), dir); err != nil {
		t.Fatal(err)
	}
	photos, err := lib.List(t.Context(), cat.Query{Directory: dir, Limit: -1, Sort: "name"})
	if err != nil || len(photos) != total {
		t.Fatal(err, len(photos))
	}
	var refs []domain.Ref
	for _, p := range photos {
		refs = append(refs, domain.Ref{ID: p.ID, Revision: p.Revision})
	}
	f.reply = func(input string) string {
		switch {
		case strings.Contains(input, "相似帧分组"):
			var choices []map[string]any
			for k := range strings.Count(input, "data:image/jpeg;base64,") {
				rank := "备选"
				if k == 0 {
					rank = "首选"
				}
				choices = append(choices, map[string]any{"id": k + 1, "rank": rank, "group": "同名组", "reason": "测试分组"})
			}
			data, _ := json.Marshal(choices)
			return string(data)
		case strings.Contains(input, "分段首选"):
			return `{"best":1,"reason":"测试复选"}`
		case strings.Contains(input, "consistency_reason"):
			return `{"verdict":"pass","reason":"符合","consistency":"pass","consistency_reason":"同一色调"}`
		}
		return ""
	}
	selection, err := svc.Create(t.Context(), Select, "各组一张", refs, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	selection = runEdit(t, svc, selection, "授权", "", 0)
	picks, err := svc.Decide(selection.ID, refs[1].ID, "替换本组首选", "")
	if err != nil {
		t.Fatal(err)
	}
	chosen := picks.Final(selection)
	if len(chosen) != 30 || chosen[0].ID != refs[1].ID || len(picks.History[0].Replaced) != 1 {
		t.Fatal("cross-scene replacement", len(chosen))
	}
	trial := createEdit(t, svc, chosen, EditOptions{Parent: selection.ID, Style: "自然还原", Trials: 1})
	trial = runEdit(t, svc, trial, "授权", "", 0)
	if trial.State != Trial || trial.Items[1].Output.Path != "" {
		t.Fatal(trial.State, trial.Reason)
	}
	approved := runEdit(t, svc, trial, "采用", "", 0)
	var versions []VersionRef
	for k, i := range approved.Items {
		if !approved.CanPublish(i) {
			t.Fatal(k, i.State, i.Reason, i.Review)
		}
		v := approved.version(i).Ref
		if k == 1 || k == 12 {
			edit := createEdit(t, svc, chosen[k:k+1], EditOptions{FromVersion: &v})
			edit = runEdit(t, svc, edit, "授权", "", 0)
			edit = runEdit(t, svc, edit, "采用版本", "", 0)
			if !edit.Items[0].BaselineReused {
				t.Fatal("missing reused baseline")
			}
			v = edit.version(edit.Items[0]).Ref
		}
		versions = append(versions, v)
	}
	delivery, err := svc.Assemble(t.Context(), versions, rt.DeliveryOptions{MaxEdge: 1280, JPEGQuality: 88})
	if err != nil {
		t.Fatal(err)
	}
	delivery = runEdit(t, svc, delivery, "导出", t.TempDir(), 0)
	for k, i := range delivery.Items {
		sum, err := rt.Hash(i.Receipt.Path)
		if err != nil || sum != i.Receipt.SHA256 || i.State != Delivered || i.FromVersion == nil || *i.FromVersion != versions[k] {
			t.Fatalf("delivery %d: %s %s %v", k, i.State, i.Reason, err)
		}
	}
	if sum, err := rt.Hash(f.photos[0].Path); err != nil || sum != f.photos[0].Revision {
		t.Fatal("source changed")
	}
	t.Logf("input=%d selected=%d revised=2 delivered=%d", total, len(chosen), len(delivery.Items))
}

func TestLocalOnlyAndUndo(t *testing.T) {
	f := setupEditFixture(t)
	svc := f.service
	svc.Resolve = nil
	svc.Client = nil
	j, err := svc.Create(t.Context(), LocalSelect, "", f.refs, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	j = runEdit(t, svc, j, "继续", "", 0)
	if j.State != Done || len(j.Grants) != 0 || j.Calls != 0 || j.Items[0].Scene == 0 || j.GroupKey(0) != j.GroupKey(1) {
		t.Fatal("unexpected local state")
	}
	if _, err = svc.Decide(j.ID, f.refs[0].ID, "必选", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Decide(j.ID, f.refs[1].ID, "替换本组首选", ""); err != nil {
		t.Fatal(err)
	}
	sel, err := svc.Decide(j.ID, f.refs[1].ID, "撤销选片", "")
	if err != nil || len(sel.Final(j)) != 1 || sel.Final(j)[0].ID != f.refs[0].ID {
		t.Fatal(sel, err)
	}
}
