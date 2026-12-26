package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app"
	"autophoto/internal/app/jobs"
)

// Rebuild a clean, offline study workspace using only attributed originals,
// approved study outputs, and local observations. No credentials, active
// tasks, or model connections are cloned from the source workspace.
func demo(ctx context.Context, root string, source *sqlite.Store, lib *cat.Catalog) error {
	if design.Name != "color24" {
		return errors.New("demo is restricted to the attributed Color24 corpus")
	}
	dir, err := filepath.Abs("dist/Color24")
	if err != nil {
		return err
	}
	dest := dir + "-workspace"
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	db, err := sqlite.Open(dest)
	if err != nil {
		return err
	}
	defer db.Close()
	catalog, err := cat.New(db.DB)
	if err != nil {
		return err
	}
	ws := &app.Workspace{DB: db, Root: dest, Library: catalog, Models: api.Store{DB: db.DB}}
	if err = ws.Init(ctx); err != nil {
		return err
	}
	prefs := ws.Preferences()
	prefs.Folders = []string{dir}
	if err = ws.Set(prefs); err != nil {
		return err
	}
	if _, err = catalog.Import(ctx, dir, nil); err != nil {
		return err
	}
	photos, err := catalog.List(ctx, cat.Query{Limit: -1})
	if err != nil {
		return err
	}
	if len(photos) != 24 {
		return fmt.Errorf("expected 24 photos, got %d", len(photos))
	}
	names := map[int64]string{}
	for _, p := range photos {
		src, err := lib.Verify(ctx, p.ID, p.Revision)
		if err != nil {
			return err
		}
		if src.Name != p.Name {
			return errors.New("sample order changed")
		}
		names[p.ID] = p.Name
		r, err := lib.Latest(ctx, p.ID)
		if err != nil {
			return err
		}
		if err = catalog.SaveRecognition(ctx, r); err != nil {
			return err
		}
	}
	titles := map[string]string{"people": "人物与街头", "macro": "花卉与微距", "wildlife": "野生动物", "city": "城市与建筑", "nature": "自然风光", "backlight": "逆光与日落", "lowlight": "蓝调与暗光", "atmosphere": "氛围与质感"}
	for k, scene := range design.Scenes {
		var ids []int64
		for _, p := range photos {
			if sceneFor(p.Name) == scene {
				ids = append(ids, p.ID)
			}
		}
		if len(ids) != design.PerScene {
			return errors.New("incomplete demo scene")
		}
		if e := catalog.CreateCollection(ctx, fmt.Sprintf("%02d  %s", k+1, titles[scene]), ids); e != nil {
			return e
		}
	}
	// Clear the fixture initialization undo slot so the first user undo
	// cannot erase one of the supplied albums.
	if _, e := db.DB.ExecContext(ctx, "DELETE FROM catalog_undo"); e != nil {
		return e
	}
	service := jobs.Service{Journal: source}
	all, err := service.List(ctx)
	if err != nil {
		return err
	}
	for _, j := range all {
		if j.Kind != jobs.Edit {
			continue
		}
		if len(j.Items) != 1 || (j.State != jobs.Ready && j.State != jobs.Manual) {
			return errors.New("unexpected study state")
		}
		item := &j.Items[0]
		if names[item.ID] == "" {
			return errors.New("undeclared sample")
		}
		work, err := os.OpenRoot(filepath.Join(root, "works"))
		if err != nil {
			return err
		}
		frames := []*rt.Candidate{&item.Baseline, &item.Output}
		for k := range item.Previous {
			frames = append(frames, &item.Previous[k])
		}
		for k, frame := range frames {
			folder := filepath.Join(dest, "works", fmt.Sprint(j.ID), fmt.Sprint(k))
			if err = os.MkdirAll(folder, 0700); err != nil {
				work.Close()
				return err
			}
			for _, path := range []*string{&frame.Path, &frame.Profile} {
				rel, err := filepath.Rel(filepath.Join(root, "works"), *path)
				if err != nil || !filepath.IsLocal(rel) || !strings.HasPrefix(rel, fmt.Sprint(j.ID)+"/") {
					work.Close()
					return errors.New("artifact outside job directory")
				}
				target := filepath.Join(folder, filepath.Base(rel))
				if err = copyStudyFile(work, rel, target); err != nil {
					work.Close()
					return err
				}
				*path = target
			}
			if sum, e := rt.Hash(frame.Path); e != nil || sum != frame.SHA256 {
				work.Close()
				return errors.New("copied version hash mismatch")
			}
		}
		work.Close()
		j.Session = "Color 24 · " + names[item.ID]
		j.Request = ""
		if err = db.Put("jobs", j.ID, j); err != nil {
			return err
		}
		if err = ws.Record(app.Message{Role: "local", Text: names[item.ID] + " · " + item.Plan.Intent, Scope: j.Refs(), Job: j.ID}); err != nil {
			return err
		}
	}
	return nil
}
func copyStudyFile(root *os.Root, rel, target string) error {
	in, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
