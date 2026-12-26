package modelapi

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveStreamToolRoundTrip(t *testing.T) {
	if os.Getenv("AUTO_PHOTO_LIVE_TEST") != "1" {
		t.Skip("opt-in local gateway")
	}
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if e != nil || len(b) == 0 {
		t.Fatal("missing stdin key")
	}
	key := strings.TrimSpace(string(b))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, p := range []Protocol{Chat, Responses} {
		t.Run(string(p), func(t *testing.T) {
			c := Connection{ID: "live", Version: 1, BaseURL: "http://127.0.0.1:3425/v1", Model: "codex/gpt-6.2-sol", Protocol: p, Capabilities: Capabilities{Streaming: true, Tools: true}}
			client := NewClient()
			req := Request{Stream: true, Messages: []Message{{Role: "user", Text: "Use the lookup tool to look up the word snow. Then report the result."}}, Tools: []Tool{{Name: "lookup", Description: "Look up a word", Parameters: json.RawMessage(`{"type":"object","properties":{"word":{"type":"string"}},"required":["word"],"additionalProperties":false}`)}}, ValidateTool: func(ToolCall) error { return nil }}
			res, err := client.Complete(ctx, c, key, req, nil)
			if err != nil || len(res.Calls) != 1 {
				t.Fatalf("streamed tool: calls=%d error=%v", len(res.Calls), err)
			}
			req.Messages = append(req.Messages, Message{Role: "assistant", Text: res.Text, Calls: res.Calls, Output: res.Output}, Message{Role: "tool", ToolCallID: res.Calls[0].ID, Text: "one match"})
			res, err = client.Complete(ctx, c, key, req, nil)
			if err != nil || res.Text == "" || len(res.Calls) != 0 {
				t.Fatalf("tool return: text=%t calls=%d error=%v", res.Text != "", len(res.Calls), err)
			}
		})
	}
}
