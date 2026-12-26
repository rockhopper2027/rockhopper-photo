// Package modelapi implements model connections. Authorization of text and images
// and tool execution belong to the caller, not the model.
package modelapi

import (
	"context"
	"encoding/json"
	"time"
)

type Protocol string

const (
	Chat      Protocol = "chat"
	Responses Protocol = "responses"
)

type Capabilities struct{ Text, Vision, Tools, Streaming bool }
type Connection struct {
	ID, Name, BaseURL, Model, KeyRef string
	Version                          int64
	Protocol                         Protocol
	Timeout                          time.Duration
	Concurrency                      int
	Capabilities                     Capabilities
}
type Tool struct {
	Name, Description string
	Parameters        json.RawMessage
}
type ToolCall struct {
	ID, Name  string
	Arguments json.RawMessage
}

// Image values can only be constructed with NewImage, which validates and re-encodes JPEG.
type Image struct{ jpeg []byte }
type Message struct {
	Role, Text, ToolCallID string
	Images                 []Image
	Calls                  []ToolCall
	// Reasoning contains opaque Responses output items returned by the same connection.
	Reasoning []json.RawMessage
	// Output preserves complete Responses output in order for the next turn.
	Output []json.RawMessage
}
type Request struct {
	BeforeSend   func(context.Context) error
	Messages     []Message
	Tools        []Tool
	Stream       bool
	ValidateTool func(ToolCall) error
}
type Usage struct {
	InputTokens, OutputTokens int
	Known                     bool
}
type Result struct {
	Text      string
	Calls     []ToolCall
	Usage     Usage
	Reasoning []json.RawMessage
	// Output preserves complete Responses output in order for the next turn.
	Output []json.RawMessage
}
type Event struct{ Text string }
type CredentialStore interface {
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string) error
	Delete(context.Context, string) error
}
