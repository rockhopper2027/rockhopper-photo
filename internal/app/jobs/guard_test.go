package jobs

import (
	"context"
	"testing"

	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/domain"
)

func TestStaleConfirmationAndEngineIdentity(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Service{Journal: db}
	j := Job{ID: 20, Kind: Edit, State: Consent, Items: []Item{{Ref: domain.Ref{ID: 2, Revision: "rev"}, State: Queued}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	obsolete := j
	j.Grants = map[string]domain.Grant{Reviewer: {URL: "https://other.invalid", Model: "new"}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.RunShown(t.Context(), obsolete, "授权", "", 0); err == nil {
		t.Fatal("stale authorization")
	}
	j.State = Paused
	j.EngineVersion = "5.13"
	j.EngineDigest = "original"
	j.ProfileVersion = rt.ProfileVersion
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Engine = func(context.Context) (rt.Engine, error) {
		return rt.Engine{Version: "5.13", BinarySHA256: "changed"}, nil
	}
	if err := s.RunShown(t.Context(), j, "继续", "", 0); err == nil {
		t.Fatal("changed engine reused earlier approval")
	}
}

func TestSelectionAndRevision(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Service{Journal: db}
	j := Job{ID: 42, Kind: Select, State: Done, Items: []Item{
		{Ref: domain.Ref{ID: 1, Revision: "x"}, Rank: "首选", Group: "A"},
		{Ref: domain.Ref{ID: 2, Revision: "y"}, Rank: "备选", Group: "A"},
		{Ref: domain.Ref{ID: 3, Revision: "z", Protect: true}, Rank: "首选", Group: "B"},
	}}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Decide(42, 3, "解除保护", ""); e == nil {
		t.Fatal("unlocked inherited frame")
	}
	if _, e := s.Decide(42, 2, "替换本组首选", ""); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Decide(42, 2, "保留要求", "不裁剪"); e != nil {
		t.Fatal(e)
	}
	saved, e := s.Selection(42)
	if e != nil {
		t.Fatal(e)
	}
	refs := saved.Final(j)
	if len(refs) != 2 || !refs[0].Protect || refs[0].Pick != "必选" || refs[0].ID != 2 || refs[1].ID != 3 || saved.Picks[1] != "排除" {
		t.Fatal(saved)
	}
	if _, e := s.Decide(42, 2, "排除", ""); e != nil {
		t.Fatal(e)
	}
	if refs[0].Pick != "必选" {
		t.Fatal("frozen scope changed")
	}
	if _, e := s.Decide(42, 9, "必选", ""); e == nil {
		t.Fatal("scope expanded")
	}
}
