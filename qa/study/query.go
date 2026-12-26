package main

import (
	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	"autophoto/internal/app/agent"
	"context"
	"fmt"
	"path/filepath"
	"time"
)

type Retrieval struct {
	Name   string
	Prompt string
	Terms  []string
	IDs    []int64
}

func query(ctx context.Context, root string, lib *cat.Catalog, key string) error {
	c := api.Connection{ID: "study", Name: "Magpie", Version: 1, Protocol: api.Responses, BaseURL: "http://127.0.0.1:3425/v1", Model: "codex/gpt-6.2-sol", Timeout: 90 * time.Second, Concurrency: 1, Capabilities: api.Capabilities{Text: true, Tools: true}}
	ps, e := lib.List(ctx, cat.Query{Limit: -1})
	if e != nil {
		return e
	}
	var ids []int64
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	turn := agent.Turn{Client: api.NewClient(), Resolve: func(context.Context) (api.Connection, string, error) { return c, key, nil }, ID: c.ID, Version: c.Version, Scope: ids, Search: lib.Search}
	var results []Retrieval
	for _, name := range design.Queries {
		result := Retrieval{Name: name, Prompt: "在当前范围里找出包含" + name + "的照片，只查已有证据。"}
		ans, e := turn.Ask(ctx, result.Prompt, nil)
		if e != nil {
			return e
		}
		if ans.Search == nil {
			return fmt.Errorf("no local search for %s", name)
		}
		result.Terms = ans.Query.Terms
		for _, h := range ans.Search.Hits {
			if h.Evidence == cat.Match && len(result.IDs) < 10 {
				result.IDs = append(result.IDs, h.Photo.ID)
			}
		}
		results = append(results, result)
	}
	return writeJSON(filepath.Join(root, "retrieval.json"), results)
}
