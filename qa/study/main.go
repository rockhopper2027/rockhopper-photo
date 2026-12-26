// Command study is explicitly opt-in; it never reads the user's main gallery.
// The input directory must consist exclusively of photographs cleared for model use.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

const objective = "自然且有层次，突出主体，保护原构图。雪景保留冷暖层次、雪面纹理和人物肤色，避免雪泛黄；夜景保留暗夜氛围、灯光颜色与阴影层次，避免过度提亮。不要裁剪、点修或生成内容。"
const criteria = "按真实可见内容给 4–6 个简短可核对标签，避免主观评价，不辨认身份。另在 evidence 为 雪景、人物、夜景 分别提供明确 match、no_match 或 insufficient。"

func main() {
	if len(os.Args) == 3 && os.Args[1] == "coverage" {
		if e := coverage(os.Stdout, os.Args[2]); e != nil {
			log.Fatal(e)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "score" {
		if e := loadDesign(os.Args[2]); e != nil {
			log.Fatal(e)
		}
		if e := score(os.Args[2], os.Stdout); e != nil {
			log.Fatal(e)
		}
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "thumbnails" {
		if e := thumbnails(os.Args[2], os.Args[3]); e != nil {
			log.Fatal(e)
		}
		return
	}
	if len(os.Args) != 3 {
		log.Fatal("usage: study thumbnails INPUT OUTPUT | study run|pack|query ROOT")
	}
	root, e := filepath.Abs(os.Args[2])
	if e != nil {
		log.Fatal(e)
	}
	if e = loadDesign(root); e != nil {
		log.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	store, e := sqlite.Open(filepath.Join(root, "data"))
	if e != nil {
		log.Fatal(e)
	}
	defer store.Close()
	lib, e := cat.New(store.DB)
	if e != nil {
		log.Fatal(e)
	}
	if os.Args[1] == "demo" {
		if err := demo(ctx, root, store, lib); err != nil {
			log.Fatal(err)
		}
		return
	}
	if os.Args[1] == "pack" {
		if e := pack(ctx, root, store, lib); e != nil {
			log.Fatal(e)
		}
		return
	}
	if (os.Args[1] != "run" && os.Args[1] != "query") || os.Getenv("AUTOPHOTO_AUTHORIZED_STUDY") != "yes" {
		log.Fatal("requires explicit authorization for all inputs and model requests")
	}
	key, e := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if e != nil || len(key) == 0 {
		log.Fatal("missing API credential on stdin")
	}
	if os.Args[1] == "query" {
		if e = query(ctx, root, lib, strings.TrimSpace(string(key))); e != nil {
			log.Fatal(e)
		}
		return
	}
	if e = run(ctx, root, store, lib, strings.TrimSpace(string(key))); e != nil {
		log.Fatal(e)
	}
}
func run(ctx context.Context, root string, store *sqlite.Store, lib *cat.Catalog, key string) error {
	if _, e := lib.Import(ctx, filepath.Join(root, "inputs"), nil); e != nil {
		return e
	}
	ps, e := lib.List(ctx, cat.Query{Sort: "name", Limit: -1})
	if e != nil {
		return e
	}
	if len(ps) < 1 || len(ps) > 32 {
		return errors.New("expected 1-32 authorized ARWs")
	}
	counts := map[string]int{}
	seen := map[string]bool{}
	for _, p := range ps {
		if seen[p.Revision] {
			return errors.New("duplicate source in cohort")
		}
		seen[p.Revision] = true
		counts[sceneFor(p.Name)]++
		if p.Format != "ARW" || !p.Available || p.Error != "" {
			return errors.New("invalid source")
		}
	}
	if counts[""] > 0 {
		return errors.New("unassigned source")
	}
	if design.PerScene > 0 {
		for _, k := range design.Scenes {
			if counts[k] != design.PerScene {
				return fmt.Errorf("scene %s expected %d images, got %d", k, design.PerScene, counts[k])
			}
		}
	}
	conn := api.Connection{ID: "study", Name: "Magpie", Version: 1, Protocol: api.Responses, BaseURL: "http://127.0.0.1:3425/v1", Model: "codex/gpt-6.2-sol", Timeout: 180 * time.Second, Concurrency: 3, Capabilities: api.Capabilities{Vision: true, Text: true, Tools: true}}
	client := api.NewClient()
	resolver := func(context.Context, string) (api.Connection, string, error) { return conn, key, nil }
	engine, e := rt.Detect(ctx, "", "")
	if e != nil {
		return e
	}
	service := func() *jobs.Service {
		return &jobs.Service{Root: root, Journal: store, Library: lib, Resolve: resolver, Client: client, Engine: func(context.Context) (rt.Engine, error) { return engine, nil }}
	}
	if e = service().Recover(ctx); e != nil {
		return e
	}
	var wg sync.WaitGroup
	lane := make(chan bool, 3)
	failures := make(chan error, len(ps))
	for _, p := range ps {
		lane <- true
		wg.Go(func() {
			defer func() { <-lane }()
			svc := service()
			refs := []domain.Ref{{ID: p.ID, Revision: p.Revision, Protect: true}}
			for _, stage := range []struct{ kind, prompt string }{{jobs.Inspect, instructions()}, {jobs.Edit, design.Objective}} {
				j, e := svc.CreateOnce(ctx, stage.kind, stage.prompt, refs, 0, 0, fmt.Sprintf("%d:%s", p.ID, stage.kind))
				if e == nil && os.Getenv("AUTOPHOTO_RETRY_FAILED") == "yes" && (j.State == jobs.Failed || j.State == jobs.Paused) {
					e = svc.RunShown(ctx, j, "继续", "", 0)
				} else if e == nil && j.State == jobs.Consent {
					e = svc.RunShown(ctx, j, "授权", "", 0)
				}
				if e == nil {
					j, e = svc.Get(j.ID)
				}
				if e != nil || j.State != jobs.Done && j.State != jobs.Manual && j.State != jobs.Ready {
					reason := j.Reason
					if len(j.Items) > 0 && j.Items[0].State == jobs.Failed {
						reason = j.Items[0].Reason
					}
					failures <- fmt.Errorf("item %d %s: %s %s, %v", p.ID, stage.kind, j.State, reason, e)
					return
				}
				fmt.Printf("item %02d  %s  %s\n", p.ID, j.Kind, j.State)
			}
		})
	}
	wg.Wait()
	close(failures)
	var errs []error
	for err := range failures {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
