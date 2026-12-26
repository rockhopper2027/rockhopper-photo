package modelapi

import (
	"context"
	"encoding/json"
	"errors"
)

// Probe exercises capabilities independently. A vision probe sends only the
// caller-provided, pre-authorized image. Failures are returned per capability;
// a success establishes protocol acceptance, not semantic model quality.
func (c *Client) Probe(ctx context.Context, conn Connection, key string, image *Image) (Capabilities, map[string]error) {
	var result Capabilities
	failures := map[string]error{}
	conn.Capabilities = Capabilities{Text: true, Vision: true, Tools: true, Streaming: true}
	_, err := c.Complete(ctx, conn, key, Request{Messages: []Message{{Role: "user", Text: "Reply with OK."}}}, nil)
	if err != nil {
		failures["text"] = err
		return result, failures
	} else {
		result.Text = true
	}
	_, err = c.Complete(ctx, conn, key, Request{Messages: []Message{{Role: "user", Text: "Reply with OK."}}, Stream: true}, nil)
	if err != nil {
		failures["streaming"] = err
		if probeStops(err) {
			return result, failures
		}
	} else {
		result.Streaming = true
	}
	r, err := c.Complete(ctx, conn, key, Request{Messages: []Message{{Role: "user", Text: "Call the probe tool."}}, Tools: []Tool{{Name: "probe", Description: "Capability test", Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}}, ValidateTool: func(ToolCall) error { return nil }}, nil)
	if err != nil {
		failures["tools"] = err
		if probeStops(err) {
			return result, failures
		}
	} else if len(r.Calls) == 0 {
		failures["tools"] = ErrInvalid
	} else {
		result.Tools = true
	}
	if image != nil {
		_, err = c.Complete(ctx, conn, key, Request{Messages: []Message{{Role: "user", Text: "Describe this image briefly.", Images: []Image{*image}}}}, nil)
		if err != nil {
			failures["vision"] = err
		} else {
			result.Vision = true
		}
	}
	return result, failures
}

// Fail closed on operational failures; never issue more calls after throttling,
// authentication, quota or network errors.
func probeStops(err error) bool {
	var api *APIError
	if errors.As(err, &api) {
		return api.Category != "invalid request or capability" && api.Category != "unsupported streaming" && api.Category != "unsupported tools" && api.Category != "unsupported vision"
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
