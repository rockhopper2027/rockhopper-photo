package modelapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const maxBody = 16 << 20

var ErrInvalid = errors.New("invalid model request or response")

type APIError struct {
	Category   string
	Status     int
	RetryAfter string
}

func (e *APIError) Error() string {
	reason := map[string]string{"authentication": "鉴权失败，请检查密钥", "address or model not found": "服务地址或模型不存在", "model not found": "模型不存在", "invalid request or capability": "协议或模型能力不匹配", "network": "网络中断", "rate limit": "请求限流", "quota": "额度耗尽", "redirect": "已拒绝重定向", "server": "模型服务异常"}[e.Category]
	if reason == "" {
		reason = e.Category
	}
	if e.Status == 0 {
		return reason
	}
	return fmt.Sprintf("%s (HTTP %d)", reason, e.Status)
}

// NewImage decodes and re-encodes a JPEG, stripping metadata. Oversize inputs
// are rejected; callers must resize before constructing this value.
func NewImage(data []byte) (Image, error) {
	if len(data) > maxBody {
		return Image{}, ErrInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1600 || cfg.Height > 1600 {
		return Image{}, ErrInvalid
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return Image{}, ErrInvalid
	}
	var b bytes.Buffer
	if err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		return Image{}, err
	}
	return Image{jpeg: b.Bytes()}, nil
}

type Client struct {
	Meter       *Meter
	mu          sync.Mutex
	limits      map[string]chan struct{}
	HTTP        *http.Client
	replay      map[[32]byte]struct{}
	replayOrder [][32]byte
}

func NewClient() *Client { return &Client{limits: make(map[string]chan struct{})} }
func endpoint(c Connection) (string, error) {
	u, e := url.Parse(c.BaseURL)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrInvalid
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !(strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()) {
			return "", ErrInvalid
		}
	}
	suffix := "/responses"
	if c.Protocol == Chat {
		suffix = "/chat/completions"
	} else if c.Protocol != Responses {
		return "", ErrInvalid
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, suffix) {
		u.Path += suffix
	}
	u.RawPath = ""
	return u.String(), nil
}
func (c *Client) acquire(ctx context.Context, conn Connection) (func(), error) {
	n := conn.Concurrency
	if n < 1 {
		n = 1
	}
	key := fmt.Sprintf("%s:%d:%d", conn.ID, conn.Version, n)
	c.mu.Lock()
	if c.limits == nil {
		c.limits = map[string]chan struct{}{}
	}
	ch := c.limits[key]
	if ch == nil {
		ch = make(chan struct{}, n)
		c.limits[key] = ch
	}
	c.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (c *Client) Complete(ctx context.Context, conn Connection, key string, req Request, emit func(Event)) (completed Result, failure error) {
	var zero Result
	target, err := endpoint(conn)
	if err != nil || conn.Model == "" {
		return zero, ErrInvalid
	}
	if req.Stream && !conn.Capabilities.Streaming {
		return zero, &APIError{Category: "unsupported streaming"}
	}
	if len(req.Tools) > 0 && !conn.Capabilities.Tools {
		return zero, &APIError{Category: "unsupported tools"}
	}
	for _, m := range req.Messages {
		if len(m.Images) > 0 && !conn.Capabilities.Vision {
			return zero, &APIError{Category: "unsupported vision"}
		}
	}
	release, err := c.acquire(ctx, conn)
	if err != nil {
		return zero, err
	}
	defer release()
	if conn.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, conn.Timeout)
		defer cancel()
	}
	for _, m := range req.Messages {
		if len(m.Output) > 0 || len(m.Reasoning) > 0 {
			if conn.Protocol != Responses || conn.ID == "" || conn.Version < 1 || m.Role != "assistant" || (len(m.Output) > 0 && !c.knownReplay(conn, key, m.Output)) || (len(m.Reasoning) > 0 && !c.knownReplay(conn, key, m.Reasoning)) {
				return zero, ErrInvalid
			}
		}
	}
	body, err := build(conn, req)
	if err != nil {
		return zero, err
	}
	if len(body) > maxBody {
		return zero, ErrInvalid
	}
	hreq, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(body))
	if err != nil {
		return zero, ErrInvalid
	}
	hreq.Header.Set("Content-Type", "application/json")
	if key != "" {
		hreq.Header.Set("Authorization", "Bearer "+key)
	}
	hc := http.Client{}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if req.BeforeSend != nil {
		if err := req.BeforeSend(ctx); err != nil {
			return zero, err
		}
	}
	if m := c.Meter; m != nil {
		if err := m.reserve(); err != nil {
			return zero, err
		}
		defer func() {
			if err := m.finish(completed.Usage, failure != nil); err != nil {
				failure = errors.Join(failure, err)
			}
		}()
	}
	response, err := hc.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, &APIError{Category: "network"}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		category := "server"
		switch response.StatusCode {
		case 301, 302, 303, 307, 308:
			category = "redirect"
		case 400:
			category = "invalid request or capability"
		case 401, 403:
			category = "authentication"
		case 404:
			category = "address or model not found"
		case 429:
			category = "rate limit or quota"
		}
		// Inspect only a bounded error code; never expose provider error bodies.
		var failure struct {
			Error struct {
				Code string `json:"code"`
				Type string `json:"type"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&failure)
		if failure.Error.Code == "insufficient_quota" || failure.Error.Type == "insufficient_quota" {
			category = "quota"
		} else if failure.Error.Code == "model_not_found" {
			category = "model not found"
		} else if response.StatusCode == 429 {
			category = "rate limit"
		}
		return zero, &APIError{Category: category, Status: response.StatusCode, RetryAfter: response.Header.Get("Retry-After")}
	}
	var result Result
	if req.Stream {
		result, err = parseStream(response.Body, conn.Protocol, emit)
	} else {
		var data []byte
		data, err = io.ReadAll(io.LimitReader(response.Body, maxBody+1))
		if err == nil && len(data) > maxBody {
			err = ErrInvalid
		}
		if err == nil {
			result, err = parseResponse(data, conn.Protocol)
		}
	}
	if err != nil {
		return zero, err
	}
	allowed := map[string]bool{}
	for _, t := range req.Tools {
		allowed[t.Name] = true
	}
	ids := map[string]bool{}
	for _, call := range result.Calls {
		if call.ID == "" || ids[call.ID] || !allowed[call.Name] || !json.Valid(call.Arguments) {
			return zero, ErrInvalid
		}
		var obj map[string]any
		if json.Unmarshal(call.Arguments, &obj) != nil || obj == nil {
			return zero, ErrInvalid
		}
		if req.ValidateTool == nil || req.ValidateTool(call) != nil {
			return zero, ErrInvalid
		}
		ids[call.ID] = true
	}
	if conn.Protocol == Responses && conn.ID != "" && conn.Version > 0 {
		c.rememberReplay(conn, key, result.Output)
		c.rememberReplay(conn, key, result.Reasoning)
	}
	return result, nil
}
func replayHash(conn Connection, key string, items []json.RawMessage) [32]byte {
	b, _ := json.Marshal(struct {
		ID, BaseURL, Model, Key string
		Version                 int64
		Protocol                Protocol
		Items                   []json.RawMessage
	}{conn.ID, conn.BaseURL, conn.Model, key, conn.Version, conn.Protocol, items})
	return sha256.Sum256(b)
}
func (c *Client) knownReplay(conn Connection, key string, items []json.RawMessage) bool {
	h := replayHash(conn, key, items)
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.replay[h]
	return ok
}
func (c *Client) rememberReplay(conn Connection, key string, items []json.RawMessage) {
	if len(items) == 0 {
		return
	}
	h := replayHash(conn, key, items)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.replay == nil {
		c.replay = map[[32]byte]struct{}{}
	}
	if _, ok := c.replay[h]; ok {
		return
	}
	if len(c.replayOrder) >= 512 {
		delete(c.replay, c.replayOrder[0])
		c.replayOrder = c.replayOrder[1:]
	}
	c.replay[h] = struct{}{}
	c.replayOrder = append(c.replayOrder, h)
}
func build(c Connection, r Request) ([]byte, error) {
	payload := map[string]any{"model": c.Model, "stream": r.Stream, "store": false}
	var msgs []any
	for _, m := range r.Messages {
		if m.Role != "user" && m.Role != "assistant" && m.Role != "system" && m.Role != "tool" {
			return nil, ErrInvalid
		}
		if c.Protocol == Chat {
			x := map[string]any{"role": m.Role, "content": m.Text}
			if m.Role == "tool" {
				x["tool_call_id"] = m.ToolCallID
			}
			if len(m.Images) > 0 {
				if m.Role != "user" {
					return nil, ErrInvalid
				}
				parts := []any{map[string]any{"type": "text", "text": m.Text}}
				for _, im := range m.Images {
					if len(im.jpeg) == 0 {
						return nil, ErrInvalid
					}
					parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(im.jpeg)}})
				}
				x["content"] = parts
			}
			if len(m.Calls) > 0 {
				calls := []any{}
				for _, call := range m.Calls {
					calls = append(calls, map[string]any{"id": call.ID, "type": "function", "function": map[string]any{"name": call.Name, "arguments": string(call.Arguments)}})
				}
				x["tool_calls"] = calls
			}
			msgs = append(msgs, x)
		} else {
			if len(m.Output) > 0 {
				if m.Role != "assistant" {
					return nil, ErrInvalid
				}
				for _, item := range m.Output {
					var kind struct {
						Type string `json:"type"`
					}
					if json.Unmarshal(item, &kind) != nil || (kind.Type != "reasoning" && kind.Type != "message" && kind.Type != "function_call") {
						return nil, ErrInvalid
					}
					msgs = append(msgs, item)
				}
				continue
			}
			if len(m.Reasoning) > 0 && m.Role != "assistant" {
				return nil, ErrInvalid
			}
			for _, item := range m.Reasoning {
				var kind struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(item, &kind) != nil || kind.Type != "reasoning" {
					return nil, ErrInvalid
				}
				msgs = append(msgs, item)
			}
			if m.Role == "tool" {
				msgs = append(msgs, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Text})
				continue
			}
			if m.Text != "" || len(m.Images) > 0 {
				parts := []any{map[string]any{"type": "input_text", "text": m.Text}}
				if m.Role == "assistant" {
					parts = []any{map[string]any{"type": "output_text", "text": m.Text}}
				}
				for _, im := range m.Images {
					if m.Role != "user" || len(im.jpeg) == 0 {
						return nil, ErrInvalid
					}
					parts = append(parts, map[string]any{"type": "input_image", "image_url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(im.jpeg)})
				}
				msgs = append(msgs, map[string]any{"role": m.Role, "content": parts})
			}
			for _, call := range m.Calls {
				msgs = append(msgs, map[string]any{"type": "function_call", "call_id": call.ID, "name": call.Name, "arguments": string(call.Arguments)})
			}
		}
	}
	if c.Protocol == Chat {
		payload["messages"] = msgs
	} else {
		payload["input"] = msgs
	}
	if len(r.Tools) > 0 {
		ts := []any{}
		for _, t := range r.Tools {
			if t.Name == "" || !json.Valid(t.Parameters) {
				return nil, ErrInvalid
			}
			fn := map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Parameters}
			if c.Protocol == Chat {
				ts = append(ts, map[string]any{"type": "function", "function": fn})
			} else {
				fn["type"] = "function"
				ts = append(ts, fn)
			}
		}
		payload["tools"] = ts
	}
	return json.Marshal(payload)
}

type wireCall struct {
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Type      string `json:"type"`
	Function  struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	Index int `json:"index"`
}
type wireResponse struct {
	Status  string `json:"status"`
	Choices []struct {
		Finish  string `json:"finish_reason"`
		Message struct {
			Content string     `json:"content"`
			Calls   []wireCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Output []struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Input      int `json:"input_tokens"`
		Output     int `json:"output_tokens"`
	} `json:"usage"`
}

func parseResponse(data []byte, p Protocol) (Result, error) {
	var w wireResponse
	if json.Unmarshal(data, &w) != nil {
		return Result{}, ErrInvalid
	}
	var r Result
	if p == Chat {
		if len(w.Choices) != 1 || (w.Choices[0].Finish != "stop" && w.Choices[0].Finish != "tool_calls") {
			return r, ErrInvalid
		}
		r.Text = w.Choices[0].Message.Content
		for _, x := range w.Choices[0].Message.Calls {
			r.Calls = append(r.Calls, ToolCall{x.ID, x.Function.Name, json.RawMessage(x.Function.Arguments)})
		}
	} else {
		var raw struct {
			Output []json.RawMessage `json:"output"`
		}
		if json.Unmarshal(data, &raw) != nil {
			return r, ErrInvalid
		}
		for _, item := range raw.Output {
			r.Output = append(r.Output, item)
			var kind struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(item, &kind) != nil {
				return r, ErrInvalid
			}
			if kind.Type == "reasoning" {
				r.Reasoning = append(r.Reasoning, item)
			}
		}
		if w.Status != "completed" {
			return r, ErrInvalid
		}
		for _, x := range w.Output {
			if x.Type == "function_call" {
				r.Calls = append(r.Calls, ToolCall{x.CallID, x.Name, json.RawMessage(x.Arguments)})
			}
			for _, t := range x.Content {
				if t.Type == "output_text" {
					r.Text += t.Text
				}
			}
		}
	}
	if w.Usage != nil {
		r.Usage.Known = true
		if p == Chat {
			r.Usage.InputTokens = w.Usage.Prompt
			r.Usage.OutputTokens = w.Usage.Completion
		} else {
			r.Usage.InputTokens = w.Usage.Input
			r.Usage.OutputTokens = w.Usage.Output
		}
	}
	return r, nil
}
func parseStream(reader io.Reader, p Protocol, emit func(Event)) (Result, error) {
	scanner := bufio.NewScanner(io.LimitReader(reader, maxBody+1))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var result Result
	var chunks []string
	var eventID, eventType string
	seen := map[string]string{}
	calls := map[int]*wireCall{}
	finished := false
	done := false
	var total int
	var message strings.Builder
	responseEvents := newResponseStream()
	handle := func() error {
		if len(chunks) == 0 {
			return nil
		}
		data := strings.Join(chunks, "\n")
		chunks = nil
		event := eventType
		eventType = ""
		if event == "error" || event == "response.failed" || event == "response.incomplete" {
			return ErrInvalid
		}
		if eventID != "" {
			if previous, ok := seen[eventID]; ok {
				eventID = ""
				if previous != data {
					return ErrInvalid
				}
				return nil
			}
			seen[eventID] = data
			eventID = ""
		}
		if data == "[DONE]" {
			done = true
			return nil
		}
		if done {
			return ErrInvalid
		}
		if p == Responses {
			return responseEvents.handle(data, emit, &result, &finished)
		}
		var e struct {
			Choices []struct {
				Index  int    `json:"index"`
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content string     `json:"content"`
					Calls   []wireCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
			} `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(data), &e) != nil || len(e.Error) > 0 && string(e.Error) != "null" {
			return ErrInvalid
		}
		if e.Usage != nil {
			result.Usage = Usage{e.Usage.Prompt, e.Usage.Completion, true}
		}
		for _, choice := range e.Choices {
			if choice.Index != 0 || finished {
				return ErrInvalid
			}
			message.WriteString(choice.Delta.Content)
			if emit != nil && choice.Delta.Content != "" {
				emit(Event{Text: choice.Delta.Content})
			}
			for _, part := range choice.Delta.Calls {
				if part.Index < 0 || part.Index > 31 {
					return ErrInvalid
				}
				call := calls[part.Index]
				if call == nil {
					call = &wireCall{}
					calls[part.Index] = call
				}
				if len(call.Function.Arguments)+len(part.Function.Arguments) > 64<<10 || len(call.ID)+len(part.ID) > 1024 || len(call.Function.Name)+len(part.Function.Name) > 128 {
					return ErrInvalid
				}
				call.ID += part.ID
				call.Function.Name += part.Function.Name
				call.Function.Arguments += part.Function.Arguments
			}
			if choice.Finish != "" {
				if choice.Finish != "stop" && choice.Finish != "tool_calls" {
					return ErrInvalid
				}
				finished = true
			}
		}
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		total += len(line) + 1
		if total > maxBody {
			return Result{}, ErrInvalid
		}
		if line == "" {
			if err := handle(); err != nil {
				return Result{}, err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, ok := strings.Cut(line, ":")
		if ok {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "data":
			chunks = append(chunks, val)
		case "id":
			eventID = val
		case "event":
			eventType = val
		}
	}
	if scanner.Err() != nil {
		return Result{}, ErrInvalid
	}
	if len(chunks) > 0 {
		return Result{}, ErrInvalid
	}
	if !finished || (p == Chat && !done) {
		return Result{}, ErrInvalid
	}
	if p == Chat {
		result.Text = message.String()
		for i := 0; i < len(calls); i++ {
			v := calls[i]
			if v == nil {
				return Result{}, ErrInvalid
			}
			result.Calls = append(result.Calls, ToolCall{v.ID, v.Function.Name, json.RawMessage(v.Function.Arguments)})
		}
	}
	return result, nil
}
