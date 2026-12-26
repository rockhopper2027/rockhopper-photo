package modelapi

import (
	"autophoto/internal/adapters/sqlite"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMeterReservesBeforeHTTPAndSurvivesRestart(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := OpenMeter(db)
	if err != nil {
		t.Fatal(err)
	}
	if m.Configure(0, 3) == nil {
		t.Fatal("unpriced limit")
	}
	if err = m.Configure(12, 25); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(429) }))
	defer srv.Close()
	c := NewClient()
	c.Meter = m
	conn := Connection{ID: "x", Model: "m", BaseURL: srv.URL, Protocol: Chat, Concurrency: 8}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, e := c.Complete(t.Context(), conn, "", Request{Messages: []Message{{Role: "user", Text: "test"}}}, nil)
			var remote *APIError
			if !errors.Is(e, ErrBudget) && !errors.As(e, &remote) {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	m, err = OpenMeter(db)
	if err != nil {
		t.Fatal(err)
	}
	v := m.Snapshot()
	if hits.Load() != 2 || v.Calls != 2 || v.Failed != 2 || v.Pending != 0 || v.Spent != 24 || !errors.Is(m.reserve(), ErrBudget) {
		t.Fatal(v, hits.Load())
	}
}
