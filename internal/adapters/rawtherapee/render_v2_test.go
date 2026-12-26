package rawtherapee

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"autophoto/internal/adapters/media"
)

func TestPlanV2Validation(t *testing.T) {
	valid := `{"intent":"修订","tone":12,"vibrance":18,"black_point":4,"white_point":97,
		"temperature":5600,"tint":-11,
		"curve":[{"x":0.28,"y":0.25},{"x":0.7,"y":0.77}],
		"split_toning":{"shadow_hue":220,"shadow_saturation":12,"highlight_hue":50,"highlight_saturation":9},
		"denoise":20,"sharpen":30}`
	plan, err := DecodePlan([]byte(valid), testFrame)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"Brightness=12", "Temperature=5600\nGreen=0.89", "CurveMode=Luminance", "Curve=3;0.04000000;0;", "0.97000000;1;", "Pastels=18", "ProtectSkins=true", "ShadowsColorSaturation=12;220;", "HighlightsColorSaturation=9;50;", "Luma=20", "Chroma=10", "Amount=60", "HalocontrolEnabled=true"} {
		if !bytes.Contains(profile(plan), []byte(setting)) {
			t.Errorf("missing profile setting %q", setting)
		}
	}
	for _, bad := range []string{
		`"tint":0`, `"tint":5`, `"temperature":5600,"tint":26`, `"temperature":5600,"tint":-26`,
		`"temperature":5600,"tint":3.5`, `"temperature":5600,"tint":null`,
		`"tone":31`, `"vibrance":-41`, `"black_point":13`, `"white_point":0`, `"white_point":87`,
		`"curve":[]`, `"curve":[null]`, `"curve":[{"x":0.25,"x":0.30,"y":0.22}]`, `"curve":[{"y":0.25}]`,
		`"curve":[{"x":0.25,"y":0.15,"path":"/tmp/x"}]`, `"curve":[{"x":0.25,"y":0.75}]`,
		`"curve":[{"x":0.25,"y":0.25},{"x":0.45,"y":0.24}]`, `"curve":[{"x":0.25,"y":0.25},{"x":0.26,"y":0.27}]`,
		`"split_toning":{"shadow_hue":-1,"shadow_saturation":1,"highlight_hue":1,"highlight_saturation":1}`,
		`"split_toning":{"shadow_hue":0,"shadow_saturation":31,"highlight_hue":1,"highlight_saturation":1}`,
		`"split_toning":{"shadow_hue":0,"shadow_saturation":10,"highlight_hue":1}`,
		`"denoise":61`, `"sharpen":101`, `"straighten":0.25`, `"lens_correction":true`,
		`"lens_correction":"../../private.lcp"`, `"rotate":90`, `"resize":256`, `"working_profile":"other"`,
	} {
		if _, err := DecodePlan([]byte(`{"intent":"x",`+bad+`}`), testFrame); err == nil {
			t.Errorf("accepted invalid adjustment %s", bad)
		}
	}
	unlocked := testFrame
	unlocked.LockFrame = false
	if err := (Plan{Intent: "x", Straighten: 5.1}).Validate(unlocked); err == nil {
		t.Error("accepted an out-of-range rotation")
	}
	if err := (Plan{Intent: "x", Curve: []CurvePoint{{X: math.NaN(), Y: 0.4}}}).Validate(unlocked); err == nil {
		t.Error("accepted a non-finite curve coordinate")
	}
	if err := (Plan{Intent: "x", Tint: 5}).Validate(unlocked); err == nil {
		t.Error("accepted tint without a custom white-balance temperature")
	}
	if err := (Plan{Intent: "x", Crop: &Crop{Width: 42, Height: 42}, LensCorrection: true}).Validate(unlocked); err == nil {
		t.Error("accepted lens correction with a crop in source coordinates")
	}
	if plan, err := DecodePlan([]byte(`{"intent":"x","straighten":-2.5,"lens_correction":true}`), unlocked); err != nil ||
		!strings.Contains(string(profile(plan)), "AutoFill=true\n\n[Rotation]\nDegree=-2.50000000") ||
		!strings.Contains(string(profile(plan)), "[LensProfile]\nLcMode=lfauto") {
		t.Fatalf("missing unlocked geometry recipe: %+v, %v", plan, err)
	}
}

func TestDeliveryPreset(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join("testdata", "candidate.jpg")
	candidate, err := Check(path, testPlan, testFrame)
	if err != nil {
		t.Fatal(err)
	}
	name, err := DeliveryName("/source/莲花.DNG", "清透/通透\n", 3)
	if err != nil || name != "莲花 - 清透 通透 - v03.jpg" {
		t.Fatalf("name %q: %v", name, err)
	}
	long, err := DeliveryName(strings.Repeat("图", 150)+".jpg", strings.Repeat("风", 100), 123)
	if err != nil || len(long) > 230 || strings.ContainsRune(long, '\uFFFD') || !strings.HasSuffix(long, " - v123.jpg") {
		t.Fatalf("long delivery name %q: %v", long, err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, name)
	intent, err := PrepareDelivery(ctx, candidate, target, DeliveryOptions{MaxEdge: 256})
	if err != nil || intent.SHA256 != candidate.SHA256 {
		t.Fatalf("preset changed a file already within its size limit: %+v %v", intent, err)
	}
	if _, err := Publish(intent); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareDelivery(ctx, candidate, target, DeliveryOptions{JPEGQuality: 65}); !errors.Is(err, ErrConflict) {
		t.Fatalf("overwriting an existing delivery: %v", err)
	}
	var previousSize int64
	for _, quality := range []int{55, 95} {
		intent, err := PrepareDelivery(ctx, candidate, filepath.Join(dir, fmt.Sprintf("q%d.jpg", quality)), DeliveryOptions{JPEGQuality: quality})
		if err != nil || intent.SHA256 == candidate.SHA256 {
			t.Fatalf("preset did not encode quality %d: %+v %v", quality, intent, err)
		}
		if _, err := Recover(intent); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("recover published a staging file: %v", err)
		}
		receipt, err := Publish(intent)
		if err != nil {
			t.Fatal(err)
		}
		if recovered, err := Recover(intent); err != nil || recovered != receipt {
			t.Fatalf("unable to recover transformed delivery: %+v %v", recovered, err)
		}
		contents, err := os.ReadFile(receipt.Path)
		if err != nil {
			t.Fatal(err)
		}
		if err := inspectMarkers(contents, 0x22, nil); err != nil {
			t.Fatal(err)
		}
		if int64(len(contents)) <= previousSize {
			t.Fatal("higher JPEG quality did not increase the derivative size")
		}
		previousSize = int64(len(contents))
	}
	if _, err := PrepareDelivery(ctx, candidate, filepath.Join(dir, "bad.jpg"), DeliveryOptions{MaxEdge: 10}); err == nil {
		t.Fatal("unsupported preset size was accepted")
	}
	candidate.SHA256 = strings.Repeat("0", 64)
	if _, err := PrepareDelivery(ctx, candidate, filepath.Join(dir, "changed.jpg"), DeliveryOptions{JPEGQuality: 70}); err == nil {
		t.Fatal("changed source candidate was published")
	}
	if staged, err := filepath.Glob(filepath.Join(dir, publishPrefix+"*")); err != nil || len(staged) != 0 {
		t.Fatalf("unexpected staging files remained: %v %v", staged, err)
	}
}

func TestRealPlanV2JPEG(t *testing.T) {
	ctx, engine := realEngineV2(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "测试物.JPG")
	img := image.NewRGBA(image.Rect(0, 0, 384, 256))
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			noise := (x*73+y*137+x*y*31)%37 - 18
			img.SetRGBA(x, y, color.RGBA{R: uint8(28 + x/2 + noise), G: uint8(40 + y/2 + noise), B: uint8(40 + (x+y)/4 - noise), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 96}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	sidecar := source + ".pp3"
	if err := os.WriteFile(sidecar, []byte("[Exposure]\nCompensation=3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sourceHash := testHash(t, source)
	sidecarHash := testHash(t, sidecar)
	request := RenderRequest{Source: source, SourceSHA256: sourceHash, Directory: dir, Plan: testPlan,
		Protection: Protection{Width: img.Bounds().Dx(), Height: img.Bounds().Dy(), LockFrame: true}}
	baseline, err := engine.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range []struct {
		name string
		plan Plan
	}{
		{"tone", Plan{Tone: 17}}, {"vibrance", Plan{Vibrance: 29}}, {"black-point", Plan{BlackPoint: 11}},
		{"white-point", Plan{WhitePoint: 89}}, {"curve", Plan{Curve: []CurvePoint{{0.50, 0.66}}}},
		{"split-toning", Plan{SplitToning: &SplitToning{ShadowHue: 220, ShadowSaturation: 29, HighlightHue: 45, HighlightSaturation: 26}}},
		{"denoise", Plan{Denoise: 60}}, {"sharpen", Plan{Sharpen: 80}}, {"straighten", Plan{Straighten: 3}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			adjusted := request
			adjusted.Plan = trial.plan
			adjusted.Plan.Intent = testPlan.Intent
			adjusted.Protection.LockFrame = trial.plan.Straighten == 0
			candidate, err := engine.Render(ctx, adjusted)
			if err != nil || candidate.Width != baseline.Width || candidate.Height != baseline.Height || candidate.SHA256 == baseline.SHA256 {
				t.Fatalf("effect not rendered at the approved dimensions: %+v %v", candidate, err)
			}
			if delta := samplePixelDelta(t, baseline.Path, candidate.Path); delta == 0 {
				t.Fatal("candidate bytes changed without changing the tested pixels")
			} else {
				t.Logf("mean sampled RGB channel change %.2f/255", delta)
			}
		})
	}
	t.Run("white-balance-tint", func(t *testing.T) {
		var results [2]Candidate
		for i, tint := range []int{-18, 18} {
			adjusted := request
			adjusted.Plan = Plan{Intent: testPlan.Intent, Temperature: 5600, Tint: tint}
			var err error
			results[i], err = engine.Render(ctx, adjusted)
			if err != nil {
				t.Fatal(err)
			}
		}
		magenta, green := decodeCandidateJPEG(t, results[0].Path), decodeCandidateJPEG(t, results[1].Path)
		delta := compareSamples(magenta, green)
		if results[0].SHA256 == results[1].SHA256 || delta == 0 || greenBalance(green) <= greenBalance(magenta) {
			t.Fatalf("tint did not change the expected green-to-magenta balance at a fixed color temperature")
		}
		t.Logf("5600 K, tint -18 versus +18: mean RGB channel change %.2f/255", delta)
	})
	for orientation := 2; orientation <= 8; orientation++ {
		t.Run(fmt.Sprintf("orientation-%d", orientation), func(t *testing.T) {
			exif := []byte{'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}
			binary.LittleEndian.PutUint16(exif[24:], uint16(orientation))
			oriented := request
			oriented.Source = filepath.Join(dir, fmt.Sprintf("orientation-%d.jpeg", orientation))
			if err := os.WriteFile(oriented.Source, insertJPEGMarker(encoded.Bytes(), 0xe1, exif), 0600); err != nil {
				t.Fatal(err)
			}
			oriented.SourceSHA256 = testHash(t, oriented.Source)
			oriented.Protection.Width, oriented.Protection.Height, err = media.SourceDimensions(ctx, oriented.Source)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := engine.Render(ctx, oriented)
			if err != nil {
				t.Fatal(err)
			}
			expected, err := media.Load(ctx, oriented.Source, media.Quick, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := media.Load(ctx, candidate.Path, media.Quick, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if delta := compareSamples(expected.Image, actual.Image); delta > 5 {
				t.Fatalf("unexpected orientation after rendering, RGB difference %.2f/255", delta)
			}
		})
	}
	if testHash(t, source) != sourceHash || testHash(t, sidecar) != sidecarHash {
		t.Fatal("editing changed the JPEG or the user's sidecar")
	}
	request.Protection.Width--
	if _, err := engine.Render(ctx, request); err == nil {
		t.Fatal("render accepted a JPEG with a different approved frame dimension")
	}
	assertPresetDelivery(t, ctx, baseline, source)
}

func TestRealDNG(t *testing.T) {
	source := os.Getenv("AUTOPHOTO_TEST_DNG")
	if source == "" {
		t.Skip("set AUTOPHOTO_TEST_DNG and documented sample geometry to run the real DNG regression")
	}
	ctx, engine := realEngineV2(t)
	width, height, err := media.SourceDimensions(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if width != testEnvInt(t, "AUTOPHOTO_TEST_DNG_WIDTH") || height != testEnvInt(t, "AUTOPHOTO_TEST_DNG_HEIGHT") {
		t.Fatalf("unexpected DNG reference %dx%d", width, height)
	}
	for _, kind := range []media.Kind{media.Thumbnail, media.Quick} {
		result, err := media.Load(ctx, source, kind, 512, nil)
		if err != nil {
			t.Fatal(err)
		}
		bounds := result.Image.Bounds()
		if result.Source != "DNG embedded JPEG" || result.Metadata.Orientation != testEnvInt(t, "AUTOPHOTO_TEST_DNG_ORIENTATION") || (bounds.Dx() < bounds.Dy()) != (width < height) {
			t.Fatalf("wrong %s preview: %s orientation %d %v", kind, result.Source, result.Metadata.Orientation, bounds)
		}
		t.Logf("%s embedded preview %dx%d, EXIF %d", kind, bounds.Dx(), bounds.Dy(), result.Metadata.Orientation)
	}
	sourceHash := testHash(t, source)
	request := RenderRequest{Source: source, SourceSHA256: sourceHash, Directory: t.TempDir(), Plan: testPlan,
		Protection: Protection{Width: width, Height: height, LockFrame: true}}
	baseline, err := engine.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("reference %dx%d, RawTherapee %s upright render %dx%d", width, height, engine.Version, baseline.Width, baseline.Height)
	request.Protection.Width, request.Protection.Height, request.Protection.ExactDimensions = baseline.Width, baseline.Height, true
	request.Plan = Plan{Intent: "调整真实 DNG 的中间调", Tone: 12, Vibrance: 14, Exposure: 0.25}
	candidate, err := engine.Render(ctx, request)
	if err != nil || candidate.SHA256 == baseline.SHA256 {
		t.Fatalf("DNG adjustment failed: %+v %v", candidate, err)
	}
	if _, err := Check(candidate.Path, request.Plan, request.Protection); err != nil {
		t.Fatal(err)
	}
	assertPresetDelivery(t, ctx, candidate, source)
	if os.Getenv("AUTOPHOTO_TEST_DNG_LENS") == "1" {
		request.Protection.LockFrame = false
		request.Plan = Plan{Intent: "应用 Lensfun", LensCorrection: true}
		corrected, err := engine.Render(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if delta := samplePixelDelta(t, baseline.Path, corrected.Path); delta == 0 {
			t.Fatal("Lensfun did not change the matchable sample")
		} else {
			t.Logf("Lensfun mean sampled RGB channel change %.2f/255", delta)
		}
	}
	if testHash(t, source) != sourceHash {
		t.Fatal("DNG source changed during rendering or publication")
	}
}

func realEngineV2(t *testing.T) (context.Context, Engine) {
	t.Helper()
	path := os.Getenv("AUTOPHOTO_TEST_ENGINE")
	if path == "" {
		t.Skip("set AUTOPHOTO_TEST_ENGINE to the RawTherapee 5.13 absolute executable path")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	engine, err := Probe(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, engine
}

func assertPresetDelivery(t *testing.T, ctx context.Context, candidate Candidate, source string) {
	t.Helper()
	dir := t.TempDir()
	name, err := DeliveryName(source, "清透通透", 2)
	if err != nil {
		t.Fatal(err)
	}
	options := DeliveryOptions{MaxEdge: 256, JPEGQuality: 75}
	intent, err := PrepareDelivery(ctx, candidate, filepath.Join(dir, name), options)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := Publish(intent)
	if err != nil || receipt.SHA256 == candidate.SHA256 || testHash(t, receipt.Path) != receipt.SHA256 {
		t.Fatalf("preset export failed: %+v %v", receipt, err)
	}
	contents, err := os.ReadFile(receipt.Path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(contents))
	if err != nil || max(config.Width, config.Height) != 256 || (config.Width < config.Height) != (candidate.Width < candidate.Height) {
		t.Fatalf("wrong export size: %+v %v", config, err)
	}
	t.Logf("published %s, %dx%d", name, config.Width, config.Height)
}

func samplePixelDelta(t *testing.T, before, after string) float64 {
	t.Helper()
	return compareSamples(decodeCandidateJPEG(t, before), decodeCandidateJPEG(t, after))
}

func decodeCandidateJPEG(t *testing.T, path string) image.Image {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := jpeg.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func greenBalance(img image.Image) float64 {
	var balance float64
	for row := range 16 {
		for col := range 16 {
			x, y := (2*col+1)*img.Bounds().Dx()/32, (2*row+1)*img.Bounds().Dy()/32
			r, g, b, _ := img.At(x, y).RGBA()
			balance += float64(g) - (float64(r)+float64(b))/2
		}
	}
	return balance / (257 * 16 * 16)
}

func compareSamples(a, b image.Image) float64 {
	if a.Bounds() != b.Bounds() {
		return math.Inf(1)
	}
	var delta float64
	for row := range 16 {
		for col := range 16 {
			x, y := (2*col+1)*a.Bounds().Dx()/32, (2*row+1)*a.Bounds().Dy()/32
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			delta += float64(distance(ar, br) + distance(ag, bg) + distance(ab, bb))
		}
	}
	return delta / (257 * 3 * 16 * 16)
}

func testHash(t *testing.T, path string) string {
	t.Helper()
	digest, err := Hash(path)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func testEnvInt(t *testing.T, name string) int {
	t.Helper()
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil {
		t.Fatalf("set %s to the documented sample value", name)
	}
	return value
}
