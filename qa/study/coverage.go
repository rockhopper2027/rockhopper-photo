package main

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"path/filepath"
	"slices"

	"autophoto/internal/adapters/media"
)

// coverage measures the input, independently of either model's corrections.
// Each image contributes one normalized histogram regardless of resolution.
func coverage(out io.Writer, dir string) error {
	inputs, err := filepath.Glob(filepath.Join(dir, "*.ARW"))
	if err != nil {
		return err
	}
	if len(inputs) < 2 {
		return fmt.Errorf("need at least two ARW files")
	}
	var average [7]float64
	var colorful, brightness []float64
	for _, path := range inputs {
		b, e := media.UploadJPEG(context.Background(), path, 720)
		if e != nil {
			return e
		}
		im, e := jpeg.Decode(bytes.NewReader(b))
		if e != nil {
			return e
		}
		var histogram [7]float64
		var sum float64
		bounds := im.Bounds()
		count := float64(bounds.Dx() * bounds.Dy())
		for y := 0; y < bounds.Dy(); y++ {
			for x := 0; x < bounds.Dx(); x++ {
				rr, gg, bb, _ := im.At(x, y).RGBA()
				r, g, b := float64(rr>>8), float64(gg>>8), float64(bb>>8)
				sum += (.2126*r + .7152*g + .0722*b)
				high, low := max(r, g, b), min(r, g, b)
				delta := high - low
				if high < 48 || delta < 32 {
					histogram[6]++
					continue
				}
				var h float64
				switch high {
				case r:
					h = (g - b) / delta
				case g:
					h = 2 + (b-r)/delta
				default:
					h = 4 + (r-g)/delta
				}
				histogram[int(math.Floor(h+6.5))%6]++
			}
		}
		for k, v := range histogram {
			average[k] += v / count / float64(len(inputs))
		}
		colorful = append(colorful, 1-histogram[6]/count)
		brightness = append(brightness, sum/count)
	}
	slices.Sort(colorful)
	slices.Sort(brightness)
	median := func(x []float64) float64 { return .5 * (x[(len(x)-1)/2] + x[len(x)/2]) }
	fmt.Fprintf(out, "n=%d  mean chromatic=%.2f%%  median chromatic=%.2f%%  luminance range %.1f..%.1f (median %.1f)\n", len(inputs), 100*(1-average[6]), 100*median(colorful), brightness[0], brightness[len(brightness)-1], median(brightness))
	for i, k := range []string{"red", "yellow", "green", "cyan", "blue", "magenta", "dim_or_neutral"} {
		fmt.Fprintf(out, "%s=%.3f%%\n", k, 100*average[i])
	}
	return nil
}
