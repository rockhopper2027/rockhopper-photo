package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
)

type scriptedCall struct{ Name, Args, ID string }

func reply(w http.ResponseWriter, p api.Protocol, text string, calls ...scriptedCall) {
	w.Header().Set("Content-Type", "application/json")
	if p == api.Chat {
		out := []any{}
		for _, c := range calls {
			out = append(out, map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": c.Args}})
		}
		reason := "stop"
		if len(calls) > 0 {
			reason = "tool_calls"
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": reason, "message": map[string]any{"content": text, "tool_calls": out}}}})
		return
	}
	out := []any{}
	if text != "" {
		out = append(out, map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}})
	}
	for _, c := range calls {
		out = append(out, map[string]any{"type": "function_call", "call_id": c.ID, "name": c.Name, "arguments": c.Args})
	}
	json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": out})
}
func modelTurn(t *testing.T, p api.Protocol, handler http.HandlerFunc) (Turn, func()) {
	t.Helper()
	server := httptest.NewServer(handler)
	c := api.Connection{ID: "model", Version: 3, BaseURL: server.URL, Protocol: p, Model: "test", Capabilities: api.Capabilities{Tools: true}}
	return Turn{Client: api.NewClient(), ID: c.ID, Version: c.Version, Scope: []int64{11, 22}, Resolve: func(context.Context) (api.Connection, string, error) { return c, "", nil }}, server.Close
}
func TestDispatchAcrossProtocols(t *testing.T) {
	for _, p := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(p), func(t *testing.T) {
			var n int
			turn, close := modelTurn(t, p, func(w http.ResponseWriter, r *http.Request) {
				n++
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Fatal("bad JSON")
				}
				key := "messages"
				if p == api.Responses {
					key = "input"
				}
				history, _ := json.Marshal(body[key])
				switch n {
				case 1:
					reply(w, p, "", scriptedCall{"search_photos", `{"terms":["雪"]}`, "call-search"})
				case 2:
					if !strings.Contains(string(history), "call-search") || !strings.Contains(string(history), "match") {
						t.Error("search result missing from next turn")
					}
					reply(w, p, "", scriptedCall{"classify_photos", `{"instruction":"按场景分类"}`, "call-classify"})
				case 3:
					if !strings.Contains(string(history), "call-classify") || !strings.Contains(string(history), "尚未执行") {
						t.Error("proposal receipt missing")
					}
					reply(w, p, "已登记分类提案")
				default:
					t.Error("extra request")
				}
			})
			defer close()
			searches := 0
			turn.Search = func(_ context.Context, q catalog.Query) (catalog.SearchResult, error) {
				searches++
				if len(q.IDs) != 2 || q.IDs[0] != 11 || q.IDs[1] != 22 || len(q.Terms) != 1 || q.Terms[0] != "雪" {
					t.Errorf("wrong query: %+v", q)
				}
				return catalog.SearchResult{Hits: []catalog.Hit{{Photo: catalog.Photo{ID: 22}, Evidence: catalog.Match}}, Counts: map[catalog.Evidence]int{catalog.Match: 1}}, nil
			}
			r, e := turn.Ask(context.Background(), "先找雪景，再按场景分类", nil)
			if e != nil || searches != 1 || n != 3 || len(r.Steps) != 1 || r.Steps[0].Name != "classify_photos" || r.Search == nil || r.Text == "" {
				t.Fatalf("result=%+v searches=%d calls=%d err=%v", r, searches, n, e)
			}
		})
	}
}
func TestInvalidAndRepeatedTools(t *testing.T) {
	for _, p := range []api.Protocol{api.Chat, api.Responses} {
		for _, tc := range []struct {
			name          string
			first, second scriptedCall
			wantSearch    int
		}{{"unknown", scriptedCall{"execute_shell", `{}`, "x"}, scriptedCall{}, 0}, {"invalid", scriptedCall{"search_photos", `{"terms":["../secret"]}`, "x"}, scriptedCall{}, 0}, {"repeated", scriptedCall{"search_photos", `{"terms":["雪"]}`, "x"}, scriptedCall{"search_photos", `{"terms":["雪"]}`, "y"}, 1}} {
			t.Run(string(p)+"/"+tc.name, func(t *testing.T) {
				n := 0
				turn, close := modelTurn(t, p, func(w http.ResponseWriter, r *http.Request) {
					n++
					c := tc.first
					if n > 1 {
						c = tc.second
					}
					reply(w, p, "", c)
				})
				defer close()
				searches := 0
				turn.Search = func(context.Context, catalog.Query) (catalog.SearchResult, error) {
					searches++
					return catalog.SearchResult{}, nil
				}
				_, e := turn.Ask(context.Background(), "查询", nil)
				if e == nil || searches != tc.wantSearch {
					t.Fatalf("err=%v searches=%d", e, searches)
				}
			})
		}
	}
}
func TestConnectionChangeStopsNextRound(t *testing.T) {
	for _, p := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(p), func(t *testing.T) {
			requests := 0
			turn, close := modelTurn(t, p, func(w http.ResponseWriter, r *http.Request) {
				requests++
				reply(w, p, "", scriptedCall{"search_photos", `{"terms":["雪"]}`, "c"})
			})
			defer close()
			resolve := turn.Resolve
			turn.Resolve = func(ctx context.Context) (api.Connection, string, error) {
				c, k, e := resolve(ctx)
				if requests > 0 {
					c.Version++
				}
				return c, k, e
			}
			turn.Search = func(context.Context, catalog.Query) (catalog.SearchResult, error) { return catalog.SearchResult{}, nil }
			if _, e := turn.Ask(context.Background(), "找雪", nil); e == nil || requests != 1 {
				t.Fatalf("connection change: %v requests=%d", e, requests)
			}
		})
	}
}

// Opt-in. Pass the secret through stdin to the compiled test binary.
func TestMagpieToolRoundTrip(t *testing.T) {
	if os.Getenv("AUTO_PHOTO_MAGPIE_AGENT_TEST") != "1" {
		t.Skip("opt-in Magpie test")
	}
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if e != nil || len(b) == 0 {
		t.Fatal("key missing on stdin")
	}
	key := strings.TrimSpace(string(b))
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	for _, p := range []api.Protocol{api.Chat, api.Responses} {
		t.Run(string(p), func(t *testing.T) {
			var searches atomic.Int32
			c := api.Connection{ID: "magpie", Version: 1, BaseURL: "http://127.0.0.1:3425/v1", Protocol: p, Model: "codex/gpt-6.2-sol", Timeout: 90 * time.Second, Capabilities: api.Capabilities{Tools: true}}
			turn := Turn{Client: api.NewClient(), ID: c.ID, Version: c.Version, Scope: []int64{1, 2}, Resolve: func(context.Context) (api.Connection, string, error) { return c, key, nil }, Search: func(_ context.Context, q catalog.Query) (catalog.SearchResult, error) {
				searches.Add(1)
				if len(q.IDs) != 2 || q.IDs[0] != 1 || q.IDs[1] != 2 {
					return catalog.SearchResult{}, fmt.Errorf("scope mismatch")
				}
				return catalog.SearchResult{Hits: []catalog.Hit{{Photo: catalog.Photo{ID: 1}, Evidence: catalog.Match}}, Counts: map[catalog.Evidence]int{catalog.Match: 1}}, nil
			}}
			r, e := turn.Ask(ctx, "在当前范围查找雪，必须先调用 search_photos，然后根据工具返回的数量简短回答。", nil)
			if e != nil || searches.Load() == 0 || r.Search == nil || r.Text == "" {
				t.Fatalf("real tool round trip: searches=%d resultPresent=%t textPresent=%t err=%v", searches.Load(), r.Search != nil, r.Text != "", e)
			}
		})
	}
}
