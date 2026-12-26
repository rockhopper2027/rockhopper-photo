package modelapi

import (
	"encoding/json"
	"sort"
	"strings"
)

// responseStream tracks each function output independently. Tool proposals are
// never exposed until the terminal response matches all observed fragments.
type responseStream struct {
	items     map[int]*responseFunction
	ids       map[string]int
	sequences map[int]string
	texts     map[[2]int]*responseText
}
type responseText struct {
	value    strings.Builder
	done     bool
	sawDelta bool
}
type responseFunction struct {
	id, callID, name             string
	arguments                    strings.Builder
	sawDelta, argsDone, itemDone bool
}

func newResponseStream() *responseStream {
	return &responseStream{items: map[int]*responseFunction{}, ids: map[string]int{}, sequences: map[int]string{}, texts: map[[2]int]*responseText{}}
}
func (s *responseStream) handle(data string, emit func(Event), result *Result, finished *bool) error {
	var e struct {
		Type         string          `json:"type"`
		Sequence     *int            `json:"sequence_number"`
		Index        *int            `json:"output_index"`
		ContentIndex *int            `json:"content_index"`
		Text         string          `json:"text"`
		ItemID       string          `json:"item_id"`
		Delta        string          `json:"delta"`
		Arguments    string          `json:"arguments"`
		Item         wireCall        `json:"item"`
		Response     json.RawMessage `json:"response"`
	}
	if json.Unmarshal([]byte(data), &e) != nil {
		return ErrInvalid
	}
	if e.Sequence != nil {
		if *e.Sequence < 0 {
			return ErrInvalid
		}
		if prev, ok := s.sequences[*e.Sequence]; ok {
			if prev != data {
				return ErrInvalid
			}
			return nil
		}
		s.sequences[*e.Sequence] = data
	}
	if *finished {
		return ErrInvalid
	}
	index := func() (int, error) {
		if e.Index == nil || *e.Index < 0 || *e.Index > 127 {
			return 0, ErrInvalid
		}
		return *e.Index, nil
	}
	switch e.Type {
	case "response.output_text.delta", "response.output_text.done":
		var k [2]int
		if e.Index != nil {
			if *e.Index < 0 || *e.Index > 127 {
				return ErrInvalid
			}
			k[0] = *e.Index
		}
		if e.ContentIndex != nil {
			if *e.ContentIndex < 0 || *e.ContentIndex > 127 {
				return ErrInvalid
			}
			k[1] = *e.ContentIndex
		}
		x := s.texts[k]
		if x == nil {
			x = &responseText{}
			s.texts[k] = x
		}
		if x.done {
			return ErrInvalid
		}
		if e.Type == "response.output_text.delta" {
			if x.value.Len()+len(e.Delta) > maxBody {
				return ErrInvalid
			}
			x.value.WriteString(e.Delta)
			x.sawDelta = true
			if emit != nil {
				emit(Event{Text: e.Delta})
			}
		} else {
			if x.sawDelta && x.value.String() != e.Text {
				return ErrInvalid
			}
			if !x.sawDelta {
				x.value.WriteString(e.Text)
			}
			x.done = true
		}
	case "response.output_item.added":
		if e.Item.Type != "function_call" {
			return nil
		}
		i, err := index()
		if err != nil || e.Item.ID == "" || e.Item.CallID == "" || e.Item.Name == "" || len(e.Item.Arguments) > 64<<10 {
			return ErrInvalid
		}
		if _, ok := s.items[i]; ok {
			return ErrInvalid
		}
		if _, ok := s.ids[e.Item.ID]; ok {
			return ErrInvalid
		}
		x := &responseFunction{id: e.Item.ID, callID: e.Item.CallID, name: e.Item.Name}
		x.arguments.WriteString(e.Item.Arguments)
		s.items[i] = x
		s.ids[x.id] = i
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		i, err := index()
		if err != nil {
			return err
		}
		x := s.items[i]
		if x == nil || e.ItemID == "" || x.id != e.ItemID || x.argsDone || x.itemDone {
			return ErrInvalid
		}
		if e.Type == "response.function_call_arguments.delta" {
			if x.arguments.Len()+len(e.Delta) > 64<<10 {
				return ErrInvalid
			}
			x.arguments.WriteString(e.Delta)
			x.sawDelta = true
		} else {
			if x.sawDelta && x.arguments.String() != e.Arguments {
				return ErrInvalid
			}
			if !x.sawDelta {
				if x.arguments.Len() > 0 && x.arguments.String() != e.Arguments {
					return ErrInvalid
				}
				x.arguments.Reset()
				x.arguments.WriteString(e.Arguments)
			}
			if x.arguments.Len() > 64<<10 {
				return ErrInvalid
			}
			x.argsDone = true
		}
	case "response.output_item.done":
		if e.Item.Type != "function_call" {
			return nil
		}
		i, err := index()
		if err != nil {
			return err
		}
		x := s.items[i]
		if x == nil || x.itemDone || x.id != e.Item.ID || x.callID != e.Item.CallID || x.name != e.Item.Name {
			return ErrInvalid
		}
		if x.sawDelta && !x.argsDone {
			return ErrInvalid
		}
		if x.argsDone && x.arguments.String() != e.Item.Arguments {
			return ErrInvalid
		}
		if !x.argsDone {
			if x.arguments.Len() > 0 && x.arguments.String() != e.Item.Arguments {
				return ErrInvalid
			}
			x.arguments.Reset()
			x.arguments.WriteString(e.Item.Arguments)
		}
		if x.arguments.Len() > 64<<10 {
			return ErrInvalid
		}
		x.itemDone = true
	case "response.completed":
		r, err := parseResponse(e.Response, Responses)
		if err != nil {
			return err
		}
		if len(s.texts) > 0 {
			keys := make([][2]int, 0, len(s.texts))
			for k := range s.texts {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				if keys[i][0] == keys[j][0] {
					return keys[i][1] < keys[j][1]
				}
				return keys[i][0] < keys[j][0]
			})
			var text strings.Builder
			for _, k := range keys {
				text.WriteString(s.texts[k].value.String())
			}
			if text.String() != r.Text {
				return ErrInvalid
			}
		}
		var raw struct {
			Output []wireCall `json:"output"`
		}
		if json.Unmarshal(e.Response, &raw) != nil {
			return ErrInvalid
		}
		if len(s.items) > 0 {
			for i, v := range raw.Output {
				if v.Type == "function_call" {
					if _, ok := s.items[i]; !ok {
						return ErrInvalid
					}
				}
			}
		}
		for i, x := range s.items {
			if !x.itemDone || i >= len(raw.Output) {
				return ErrInvalid
			}
			v := raw.Output[i]
			if v.Type != "function_call" || v.ID != x.id || v.CallID != x.callID || v.Name != x.name || v.Arguments != x.arguments.String() {
				return ErrInvalid
			}
		}
		*result = r
		*finished = true
	case "response.failed", "response.incomplete", "error":
		return ErrInvalid
	}
	return nil
}
