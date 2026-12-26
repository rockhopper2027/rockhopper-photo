package modelapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProtocolsAndToolRoundTrip(t *testing.T) {
	for _, p := range []Protocol{Chat, Responses} {
		t.Run(string(p), func(t *testing.T) {
			count := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count++
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Fatal("decode")
				}
				if r.URL.Path != "/prefix/"+map[Protocol]string{Chat: "chat/completions", Responses: "responses"}[p] {
					t.Error(r.URL.Path)
				}
				if body["store"] != false {
					t.Error("store")
				}
				if count == 1 {
					if p == Chat {
						fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"content":"","tool_calls":[{"id":"c1","function":{"name":"find","arguments":"{\"n\":1}"}}]}}]}`)
					} else {
						fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"find","arguments":"{\"n\":1}"}]}`)
					}
				} else {
					key := "messages"
					if p == Responses {
						key = "input"
					}
					b, _ := json.Marshal(body[key])
					if !strings.Contains(string(b), "c1") || !strings.Contains(string(b), "result") {
						t.Error("missing tool result")
					}
					if p == Chat {
						fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`)
					} else {
						fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`)
					}
				}
			}))
			defer s.Close()
			c := Connection{BaseURL: s.URL + "/prefix", Model: "m", Protocol: p, Capabilities: Capabilities{Tools: true}}
			client := NewClient()
			req := Request{Messages: []Message{{Role: "user", Text: "go"}}, Tools: []Tool{{Name: "find", Parameters: json.RawMessage(`{"type":"object"}`)}}, ValidateTool: func(ToolCall) error { return nil }}
			res, e := client.Complete(context.Background(), c, "", req, nil)
			if e != nil || len(res.Calls) != 1 {
				t.Fatalf("%+v %v", res, e)
			}
			req.Messages = append(req.Messages, Message{Role: "assistant", Calls: res.Calls}, Message{Role: "tool", ToolCallID: "c1", Text: "result"})
			res, e = client.Complete(context.Background(), c, "", req, nil)
			if e != nil || res.Text != "ok" {
				t.Fatalf("%+v %v", res, e)
			}
		})
	}
}
func TestStreamingSafety(t *testing.T) {
	good := `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"find","arguments":"{\"n\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	r, e := parseStream(strings.NewReader(good), Chat, nil)
	if e != nil || len(r.Calls) != 1 || string(r.Calls[0].Arguments) != `{"n":1}` {
		t.Fatalf("%+v %v", r, e)
	}
	if _, e = parseStream(strings.NewReader(strings.TrimSuffix(good, "data: [DONE]\n\n")), Chat, nil); e == nil {
		t.Fatal("accepted truncated stream")
	}
	resp := `event: response.completed
data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"find","arguments":"{}"}]}}

`
	r, e = parseStream(strings.NewReader(resp), Responses, nil)
	if e != nil || len(r.Calls) != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestRedirectAndValidation(t *testing.T) {
	received := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received = true }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer s.Close()
	_, e := NewClient().Complete(context.Background(), Connection{BaseURL: s.URL, Model: "m", Protocol: Chat}, "secret", Request{}, nil)
	if e == nil || received {
		t.Fatal("redirect followed")
	}
	if _, e = endpoint(Connection{BaseURL: "http://example.com/v1", Protocol: Chat}); e == nil {
		t.Fatal("insecure remote accepted")
	}
}

func TestReasoningAndOperationalProbe(t *testing.T) {
	raw := []byte(`{"status":"completed","output":[{"type":"reasoning","id":"rs_1","summary":[]},{"type":"function_call","call_id":"call_1","name":"find","arguments":"{}"}]}`)
	result, err := parseResponse(raw, Responses)
	if err != nil || len(result.Reasoning) != 1 {
		t.Fatalf("reasoning: %v", err)
	}
	body, err := build(Connection{Model: "m", Protocol: Responses}, Request{Messages: []Message{{Role: "assistant", Reasoning: result.Reasoning, Calls: result.Calls}, {Role: "tool", ToolCallID: "call_1", Text: "done"}}})
	if err != nil || !strings.Contains(string(body), `"type":"reasoning"`) {
		t.Fatal("reasoning not forwarded")
	}
	count := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"code":"insufficient_quota","message":"private"}}`)
	}))
	defer s.Close()
	_, failures := NewClient().Probe(context.Background(), Connection{BaseURL: s.URL, Model: "m", Protocol: Chat}, "", nil)
	var api *APIError
	if !errors.As(failures["text"], &api) || api.Category != "quota" || count != 1 || strings.Contains(api.Error(), "private") {
		t.Fatalf("probe failure: %v, count %d", failures, count)
	}
}
