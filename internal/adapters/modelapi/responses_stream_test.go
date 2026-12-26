package modelapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func sse(v any) string { b, _ := json.Marshal(v); return "data: " + string(b) + "\n\n" }
func TestResponsesInterleavedFunctionEvents(t *testing.T) {
	add := func(seq, idx int, id, call, name string) map[string]any {
		return map[string]any{"type": "response.output_item.added", "sequence_number": seq, "output_index": idx, "item": map[string]any{"type": "function_call", "id": id, "call_id": call, "name": name, "arguments": ""}}
	}
	delta := func(seq, idx int, id, text string) map[string]any {
		return map[string]any{"type": "response.function_call_arguments.delta", "sequence_number": seq, "output_index": idx, "item_id": id, "delta": text}
	}
	done := func(seq, idx int, id, args string) map[string]any {
		return map[string]any{"type": "response.function_call_arguments.done", "sequence_number": seq, "output_index": idx, "item_id": id, "arguments": args}
	}
	item := func(seq, idx int, id, call, name, args string) map[string]any {
		return map[string]any{"type": "response.output_item.done", "sequence_number": seq, "output_index": idx, "item": map[string]any{"type": "function_call", "id": id, "call_id": call, "name": name, "arguments": args}}
	}
	end := func(a, b string) map[string]any {
		return map[string]any{"type": "response.completed", "sequence_number": 9, "response": map[string]any{"status": "completed", "output": []any{map[string]any{"type": "function_call", "id": "a", "call_id": "ca", "name": "search", "arguments": a}, map[string]any{"type": "function_call", "id": "b", "call_id": "cb", "name": "classify", "arguments": b}}}}
	}
	events := []any{add(1, 0, "a", "ca", "search"), add(2, 1, "b", "cb", "classify"), delta(3, 1, "b", `{"n":`), delta(4, 0, "a", `{`), delta(4, 0, "a", `{`), delta(5, 1, "b", `1}`), delta(6, 0, "a", `}`), done(7, 0, "a", `{}`), done(8, 1, "b", `{"n":1}`), item(10, 0, "a", "ca", "search", `{}`), item(11, 1, "b", "cb", "classify", `{"n":1}`), end(`{}`, `{"n":1}`)}
	var stream strings.Builder
	for _, e := range events {
		stream.WriteString(sse(e))
	}
	r, err := parseStream(strings.NewReader(stream.String()), Responses, nil)
	if err != nil || len(r.Calls) != 2 || r.Calls[0].ID != "ca" || string(r.Calls[1].Arguments) != `{"n":1}` {
		t.Fatalf("interleaving: %+v %v", r, err)
	}
	cases := map[string][]any{
		"completion mismatch":  {add(1, 0, "a", "ca", "search"), delta(2, 0, "a", `{}`), done(3, 0, "a", `{}`), item(4, 0, "a", "ca", "search", `{}`), end(`{"changed":1}`, `{}`)},
		"arguments mismatch":   {add(1, 0, "a", "ca", "search"), delta(2, 0, "a", `{}`), done(3, 0, "a", `{"n":1}`)},
		"wrong item id":        {add(1, 0, "a", "ca", "search"), delta(2, 0, "other", `{}`)},
		"missing done":         {add(1, 0, "a", "ca", "search"), delta(2, 0, "a", `{}`), end(`{}`, `{}`)},
		"conflicting sequence": {add(1, 0, "a", "ca", "search"), delta(2, 0, "a", `{`), delta(2, 0, "a", `}`)},
		"failed":               {add(1, 0, "a", "ca", "search"), map[string]any{"type": "response.failed"}},
		"truncated":            {add(1, 0, "a", "ca", "search"), delta(2, 0, "a", `{}`)},
	}
	for name, ev := range cases {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			for _, v := range ev {
				b.WriteString(sse(v))
			}
			if _, e := parseStream(strings.NewReader(b.String()), Responses, nil); e == nil {
				t.Fatal("accepted invalid stream")
			}
		})
	}
}
func TestOutputReplayBoundToConnectionAndClient(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"reasoning","id":"r","summary":[]},{"type":"function_call","id":"f","call_id":"c","name":"lookup","arguments":"{}"}]}`)
	}))
	defer s.Close()
	c := Connection{ID: "one", Version: 1, BaseURL: s.URL, Model: "m", Protocol: Responses, Capabilities: Capabilities{Tools: true}}
	req := Request{Tools: []Tool{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}}, ValidateTool: func(ToolCall) error { return nil }}
	client := NewClient()
	res, e := client.Complete(context.Background(), c, "key", req, nil)
	if e != nil {
		t.Fatal(e)
	}
	req.Messages = []Message{{Role: "assistant", Output: res.Output}, {Role: "tool", ToolCallID: "c", Text: "ok"}}
	if _, e = client.Complete(context.Background(), c, "key", req, nil); e != nil {
		t.Fatalf("same connection rejected: %v", e)
	}
	before := requests.Load()
	changed := c
	changed.Version++
	if _, e = client.Complete(context.Background(), changed, "key", req, nil); e == nil {
		t.Fatal("version replay")
	}
	changed = c
	changed.ID = "other"
	if _, e = client.Complete(context.Background(), changed, "key", req, nil); e == nil {
		t.Fatal("connection ID replay")
	}
	changed = c
	changed.BaseURL = s.URL + "/other"
	if _, e = client.Complete(context.Background(), changed, "key", req, nil); e == nil {
		t.Fatal("address replay")
	}
	changed = c
	changed.Model = "other"
	if _, e = client.Complete(context.Background(), changed, "key", req, nil); e == nil {
		t.Fatal("model replay")
	}
	if _, e = client.Complete(context.Background(), c, "different-key", req, nil); e == nil {
		t.Fatal("key replay")
	}
	if _, e = NewClient().Complete(context.Background(), c, "key", req, nil); e == nil {
		t.Fatal("new client replay")
	}
	req.Messages[0].Output = []json.RawMessage{json.RawMessage(`{"type":"reasoning","id":"forged"}`)}
	if _, e = client.Complete(context.Background(), c, "key", req, nil); e == nil {
		t.Fatal("forged output replay")
	}
	req.Messages[0].Output = nil
	req.Messages[0].Reasoning = []json.RawMessage{json.RawMessage(`{"type":"reasoning","id":"forged"}`)}
	if _, e = client.Complete(context.Background(), c, "key", req, nil); e == nil {
		t.Fatal("forged reasoning replay")
	}
	if requests.Load() != before {
		t.Fatal("invalid history was transmitted")
	}
}

func TestResponseTextAndErrorConsistency(t *testing.T) {
	for name, stream := range map[string]string{
		"changed final text": `data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"shown"}

data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"different"}]}]}}

`,
		"error event": `event: error
data: {"message":"failure"}

data: {"type":"response.completed","response":{"status":"completed","output":[]}}

`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseStream(strings.NewReader(stream), Responses, nil); err == nil {
				t.Fatal("accepted inconsistent response")
			}
		})
	}
}
