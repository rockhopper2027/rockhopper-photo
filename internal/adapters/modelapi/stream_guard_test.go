package modelapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStreamInterleavingAndTerminalFailure(t *testing.T) {
	stream := `id: 1
data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"classify","arguments":"{\"n\":"}},{"index":0,"id":"a","function":{"name":"search","arguments":"{"}}]}}]}

id: 1
data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"classify","arguments":"{\"n\":"}},{"index":0,"id":"a","function":{"name":"search","arguments":"{"}}]}}]}

id: 2
data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}},{"index":1,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	r, e := parseStream(strings.NewReader(stream), Chat, nil)
	if e != nil || len(r.Calls) != 2 || r.Text != "" || string(r.Calls[1].Arguments) != `{"n":1}` || r.Calls[0].ID != "a" {
		t.Fatal(r, e)
	}
	for _, end := range []string{"response.failed", "response.incomplete", "error"} {
		s := fmt.Sprintf("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\ndata: {\"type\":%q}\n\n", end)
		if _, e := parseStream(strings.NewReader(s), Responses, nil); e == nil {
			t.Fatal("accepted", end)
		}
	}
}
func TestLastMomentRevocation(t *testing.T) {
	var seen atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { seen.Add(1) }))
	defer server.Close()
	revoked := errors.New("revoked")
	_, e := NewClient().Complete(context.Background(), Connection{Protocol: Chat, BaseURL: server.URL, Model: "test"}, "", Request{BeforeSend: func(context.Context) error { return revoked }}, nil)
	if !errors.Is(e, revoked) || seen.Load() != 0 {
		t.Fatal("request made after revocation", e)
	}
}
