package modelapi

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// Run manually with the key on stdin; never put the key on the command line.
func TestLiveLocal(t *testing.T) {
	if os.Getenv("AUTO_PHOTO_LIVE_TEST") != "1" {
		t.Skip("opt-in local API test")
	}
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	if e != nil || len(b) == 0 {
		t.Fatal("missing key on stdin")
	}
	key := strings.TrimSpace(string(b))
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	for _, p := range []Protocol{Chat, Responses} {
		t.Run(string(p), func(t *testing.T) {
			c := Connection{ID: "live", Version: 1, BaseURL: "http://127.0.0.1:3425/v1", Model: "codex/gpt-6.2-sol", Protocol: p, Capabilities: Capabilities{Streaming: true}}
			for _, stream := range []bool{false, true} {
				r, e := NewClient().Complete(ctx, c, key, Request{Messages: []Message{{Role: "user", Text: "Reply with OK."}}, Stream: stream}, nil)
				if e != nil {
					t.Errorf("stream %v: %v", stream, e)
				} else if r.Text == "" {
					t.Errorf("stream %v: empty response", stream)
				}
			}
			sample := image.NewRGBA(image.Rect(0, 0, 32, 32))
			for y := 0; y < 32; y++ {
				for x := 0; x < 32; x++ {
					sample.Set(x, y, color.RGBA{R: 255, A: 255})
				}
			}
			var data bytes.Buffer
			if err := jpeg.Encode(&data, sample, nil); err != nil {
				t.Fatal(err)
			}
			im, err := NewImage(data.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			caps, failures := NewClient().Probe(ctx, c, key, &im)
			t.Logf("capabilities: %+v; failures: %v", caps, failures)
		})
	}
}
