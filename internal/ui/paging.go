package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"cmp"
	u "github.com/egoist/mygo/ui"
	"slices"
)

const pageSize = 240

type locatedPhoto struct {
	photo cat.Photo
	index int
}
type pagingState struct {
	picked                       map[int64]locatedPhoto
	enterPage                    int
	autoNext, showCamera, typing bool
}

func (a *Desktop) rememberSelection() {
	if a.picked == nil {
		a.picked = make(map[int64]locatedPhoto)
	}
	for id := range a.picked {
		if !a.selection.Has(id) {
			delete(a.picked, id)
		}
	}
	for k, p := range a.photos {
		if a.selection.Has(p.ID) {
			index := a.query.Offset + k
			if old, ok := a.picked[p.ID]; ok && a.only {
				index = old.index
			}
			a.picked[p.ID] = locatedPhoto{p, index}
		}
	}
}

func (a *Desktop) chosen() []cat.Photo {
	a.rememberSelection()
	order := slices.Collect(a.selection.All())
	slices.SortFunc(order, func(i, j int64) int {
		return cmp.Or(cmp.Compare(a.picked[i].index, a.picked[j].index), cmp.Compare(i, j))
	})
	out := make([]cat.Photo, 0, len(order))
	for _, id := range order {
		v, ok := a.picked[id]
		if !ok {
			return nil
		}
		out = append(out, v.photo)
	}
	return out
}

func (a *Desktop) turnPage(offset int) {
	if a.queryPending || offset < 0 || offset >= a.matched || offset == a.query.Offset {
		return
	}
	a.rememberSelection()
	if a.page == viewer {
		a.enterPage = cmp.Compare(offset, a.query.Offset)
	}
	a.query.Offset = offset
	a.pos = -1
	a.photos = nil
	a.grid.ScrollTo(0, u.Start)
	a.queryPending = true
	a.reload()
}

func (a *Desktop) selectResults() {
	q, gen := a.query, a.generation
	q.Offset, q.Limit = 0, -1
	a.work(func() error {
		ps, err := a.w.Library.List(a.ctx, q)
		if err != nil {
			return err
		}
		a.post(func() {
			if gen != a.generation || a.page != gallery {
				return
			}
			a.selection.Clear()
			a.picked = make(map[int64]locatedPhoto, len(ps))
			for k, p := range ps {
				a.picked[p.ID] = locatedPhoto{p, k}
				a.selection.Add(p.ID)
			}
			a.scopeChoice = ""
		})
		return nil
	})
}
