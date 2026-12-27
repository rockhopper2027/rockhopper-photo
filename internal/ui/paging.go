package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"cmp"
	"slices"
)

const pageSize = 240

type locatedPhoto struct {
	photo cat.Photo
	index int
}
type pagingState struct {
	returnOffset, returnTop      int
	lastMark                     int64
	viewerEdit, followCurrent    bool
	selectionEpoch               uint64
	picked                       map[int64]locatedPhoto
	enterPage                    int
	autoNext, showCamera, typing bool
}

func (a *Desktop) offPageSelection() int {
	remaining := a.selection.Len()
	if remaining == 0 || a.only || a.queryPending {
		return 0
	}
	for _, p := range a.photos {
		if a.selection.Has(p.ID) {
			remaining--
		}
	}
	return remaining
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
			if old, ok := a.picked[p.ID]; ok && (a.only || a.query.Text != "" || len(a.query.Terms) > 0) {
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
	a.grid.reset()
	a.queryPending = true
	a.reload()
}

func (a *Desktop) selectResults() {
	q, gen, epoch := a.query, a.generation, a.selectionEpoch
	q.Offset, q.Limit = 0, -1
	a.work(func() error {
		ps, err := a.w.Library.List(a.ctx, q)
		if err != nil {
			return err
		}
		a.post(func() {
			if gen != a.generation || epoch != a.selectionEpoch || a.page != gallery {
				return
			}
			// Match Ctrl+A: add the matching photos without discarding those
			// checked during an earlier search.
			a.rememberSelection()
			for k, p := range ps {
				a.picked[p.ID] = locatedPhoto{p, k}
				a.selection.Add(p.ID)
			}
			a.focusSelected()
			a.scopeChoice = ""
		})
		return nil
	})
}

// A checkmark changes membership. Moving through the selected set must
// never replace the set with the single photo under the cursor.
func (a *Desktop) toggleFrame(k int) {
	if k < 0 || k >= len(a.photos) || a.queryPending {
		return
	}
	a.selectionEpoch++
	a.followCurrent = false
	id := a.photos[k].ID
	if a.selection.Has(id) {
		a.selection.Remove(id)
	} else {
		a.selection.Add(id)
	}
	a.pos, a.grid.anchor = k, k
	a.scopeChoice = ""
	if a.only {
		if a.selection.Len() == 0 {
			if a.page == viewer {
				a.nav(gallery)
			}
			a.toggleOnly()
			return
		}
		a.queryPending = true
		a.reload()
	}
}

func (a *Desktop) focusSelected() {
	if a.selection.Has(a.current().ID) {
		return
	}
	a.pos = slices.IndexFunc(a.photos, func(p cat.Photo) bool { return a.selection.Has(p.ID) })
	a.grid.anchor = a.pos
}

func (a *Desktop) clearSelection() {
	a.selectionEpoch++
	a.pos, a.grid.anchor = -1, -1
	a.selection.Clear()
	a.picked = nil
	a.scopeChoice = ""
	if a.only {
		a.toggleOnly()
	}
}

// A condensed selection has different row indices from the original page.
// Save positions before either transition; never re-label the old page using
// the new offset while an asynchronous query is in flight.
func (a *Desktop) toggleOnly() {
	a.rememberSelection()
	if !a.only && a.selection.Len() == 0 {
		return
	}
	a.pos = -1
	a.photos = nil
	if !a.only {
		a.returnOffset, a.returnTop = a.query.Offset, a.grid.top
		a.query.Offset = 0
		a.grid.reset()
	} else {
		a.query.Offset = a.returnOffset
		a.grid.reset()
		a.grid.ScrollIntoView(a.returnTop)
	}
	a.only = !a.only
	a.searchFocused = false
	a.grid.focus = true
	a.queryPending = true
	a.scopeChoice = ""
	a.reload()
}
