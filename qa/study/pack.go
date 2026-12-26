package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
)

type Sample struct {
	ID      int64
	Scene   string
	Manual  bool
	Tags    []string
	Matches []string
}
type Pair struct {
	Sample
	Candidate string
}
type Question struct {
	Code string
	Tags []string
}

func writeJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	return errors.Join(e, f.Close())
}
func pack(ctx context.Context, root string, store *sqlite.Store, lib *cat.Catalog) error {
	svc := jobs.Service{Journal: store}
	all, e := svc.List(ctx)
	if e != nil {
		return e
	}
	ps, e := lib.List(ctx, cat.Query{Limit: -1})
	if e != nil {
		return e
	}
	edits := map[int64]jobs.Item{}
	for _, j := range all {
		if j.Kind == jobs.Edit && len(j.Items) == 1 && (j.State == jobs.Ready || j.State == jobs.Manual) {
			edits[j.Items[0].ID] = j.Items[0]
		}
	}
	if len(edits) != len(ps) || len(ps) == 0 {
		return fmt.Errorf("incomplete cohort: %d/%d", len(edits), len(ps))
	}
	matches := map[int64][]string{}
	var results []Retrieval
	raw, e := os.ReadFile(filepath.Join(root, "retrieval.json"))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(raw, &results); e != nil {
		return e
	}
	for _, r := range results {
		for _, id := range r.IDs {
			matches[id] = append(matches[id], r.Name)
		}
	}
	type rendered struct {
		Sample
		Images [2][]byte
	}
	var batch []rendered
	for _, p := range ps {
		i, ok := edits[p.ID]
		if !ok || i.Revision != p.Revision {
			return errors.New("source mismatch")
		}
		r, e := lib.Latest(ctx, p.ID)
		if e != nil {
			return e
		}
		s := rendered{Sample: Sample{ID: p.ID, Tags: r.Tags, Matches: matches[p.ID], Manual: i.State == jobs.Manual}}
		s.Scene = sceneFor(p.Name)
		if s.Scene == "" || len(r.Tags) == 0 {
			return fmt.Errorf("missing scene or tags for %d", p.ID)
		}
		for k, frame := range []rt.Candidate{i.Baseline, i.Output} {
			digest, e := rt.Hash(frame.Path)
			if e != nil || digest != frame.SHA256 {
				return fmt.Errorf("invalid version for %d", p.ID)
			}
			preview, e := media.UploadJPEG(ctx, frame.Path, 1280)
			if e != nil {
				return e
			}
			if e = media.ValidateUploadJPEG(preview, 1280); e != nil {
				return e
			}
			s.Images[k] = preview
		}
		batch = append(batch, s)
	}
	for _, judge := range []string{"judge-a", "judge-b"} {
		dir := filepath.Join(root, judge)
		if e := os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		files, e := os.ReadDir(dir)
		if e != nil || len(files) != 0 {
			return fmt.Errorf("refusing to overwrite %s", judge)
		}
		rand.Shuffle(len(batch), func(a, b int) { batch[a], batch[b] = batch[b], batch[a] })
		var sheet []Question
		key := map[string]Pair{}
		for k, s := range batch {
			code := fmt.Sprintf("R%02d", k+1)
			candidate := rand.IntN(2)
			for pos, letter := range []string{"A", "B"} {
				b := s.Images[1-(candidate^pos)]
				if e = os.WriteFile(filepath.Join(dir, code+"-"+letter+".jpg"), b, 0600); e != nil {
					return e
				}
			}
			key[code] = Pair{Sample: s.Sample, Candidate: []string{"A", "B"}[candidate]}
			sheet = append(sheet, Question{Code: code, Tags: s.Tags})
		}
		if e = writeJSON(filepath.Join(root, judge+"-key.json"), key); e != nil {
			return e
		}
		if e = writeJSON(filepath.Join(dir, "questions.json"), sheet); e != nil {
			return e
		}
	}
	return nil
}
