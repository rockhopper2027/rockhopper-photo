package rawtherapee

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPlanAllowlistAndProtection(t *testing.T) {
	protected := Protection{Width: 640, Height: 480, LockFrame: true}
	for _, payload := range []string{
		`{"intent":"x","crop":{"x":5,"y":5,"width":128,"height":128}}`,
		`{"intent":"x","clone":{"x":1}}`,
		`{"intent":"x","pp3":"[RAW]"}`,
		`{"intent":"x","exposure":1,"exposure":2}`,
		`{"intent":"x","temperature":null}`,
		`{"intent":"x","temperature":0}`,
		`{"intent":"x","shadows":101}`,
		`{"intent":"x","highlights":-1}`,
		`{"intent":"x","Exposure":1}`,
		`{"intent":"x"} {}`,
	} {
		if _, err := DecodePlan([]byte(payload), protected); err == nil {
			t.Errorf("unchecked plan %s", payload)
		}
	}
	if err := (Plan{Intent: "x", Exposure: math.NaN()}).Validate(protected); err == nil {
		t.Fatal("accepted non-finite exposure")
	}
	protected.LockFrame = false
	payload := []byte(`{"intent":"Local tones","crop":{"x":3,"y":4,"width":100,"height":101},"highlights":15,"shadows":22,"temperature":5500}`)
	plan, err := DecodePlan(payload, protected)
	if err != nil {
		t.Fatal(err)
	}
	profileText := string(profile(plan))
	for _, expected := range []string{"[Shadows & Highlights]", "Highlights=15", "Shadows=22", "W=100", "H=101", "Temperature=5500"} {
		if !strings.Contains(profileText, expected) {
			t.Error("PP3 omits", expected)
		}
	}
	if strings.Contains(profileText, plan.Intent) {
		t.Fatal("untrusted plan intent entered PP3")
	}
	if _, err := DecodePlan([]byte(`{"intent":"x","crop":{"y":0,"width":16,"height":16}}`), protected); err == nil {
		t.Error("crop without x was accepted")
	}
	if _, err := DecodePlan([]byte(`{"intent":"x","crop":{"x":9223372036854775807,"y":0,"width":16,"height":16}}`), protected); err == nil {
		t.Error("crop beyond image was accepted")
	}
}

func TestPublishRecoveryRequiresIdentity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "checked.jpg")
	bytes := []byte("checked bytes")
	if err := os.WriteFile(input, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	sum, err := Hash(input)
	if err != nil {
		t.Fatal(err)
	}
	candidate := Candidate{Path: input, SHA256: sum}
	target := filepath.Join(dir, "other.jpg")
	intent, err := Prepare(candidate, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Recover(intent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery published a staged file: %v", err)
	}
	// The identical bytes are not sufficient ownership evidence.
	if err := os.WriteFile(target, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Recover(intent); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign file treated as delivery: %v", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	// Simulate the process exiting immediately after publication.
	if err := os.Link(intent.Temporary, intent.Target); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		receipt, err := Recover(intent)
		if err != nil || receipt.Path != target || receipt.SHA256 != sum {
			t.Fatalf("recovery failed: %+v %v", receipt, err)
		}
	}
	if _, err := Prepare(candidate, target); !errors.Is(err, ErrConflict) {
		t.Fatalf("existing delivery could be overwritten: %v", err)
	}
}

func TestRejectAbnormalPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			img.SetRGBA(x, y, color.RGBA{R: 245, G: 15, B: 240, A: 255})
		}
	}
	if err := checkPixels(img); err == nil || !strings.Contains(err.Error(), "magenta") {
		t.Fatalf("magenta cast not detected: %v", err)
	}
	for y := range 64 {
		for x := range 96 {
			shade := uint8(32 + x)
			if y < 4 {
				shade = 0
			}
			img.SetRGBA(x, y, color.RGBA{R: shade, G: shade, B: shade, A: 255})
		}
	}
	if err := checkPixels(img); err == nil || !strings.Contains(err.Error(), "border") {
		t.Fatalf("filled border not detected: %v", err)
	}
}

func TestRealARW(t *testing.T) {
	source := os.Getenv("AUTOPHOTO_TEST_ARW")
	if source == "" {
		t.Skip("set AUTOPHOTO_TEST_ARW, AUTOPHOTO_TEST_WIDTH and AUTOPHOTO_TEST_HEIGHT for the real engine regression")
	}
	width, height := testDimensions(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	engine, systemErr := Detect(ctx, "", "")
	if systemErr != nil && os.Getenv("AUTOPHOTO_TEST_INSTALL") != "1" {
		t.Fatal(systemErr)
	}
	sourceHash, err := Hash(source)
	if err != nil {
		t.Fatal(err)
	}
	request := RenderRequest{
		Source: source, SourceSHA256: sourceHash, Directory: t.TempDir(),
		Plan: Plan{Intent: "本地基准显影"}, Protection: Protection{Width: width, Height: height, LockFrame: true},
	}
	if os.Getenv("AUTOPHOTO_TEST_INSTALL") == "1" {
		root := filepath.Join(t.TempDir(), "engine")
		engine, err = Install(ctx, root, request)
		if err != nil {
			t.Fatal(err)
		}
		discovered, err := Detect(ctx, "", root)
		if err != nil || discovered != engine {
			t.Fatalf("managed engine is not selected: %+v %v", discovered, err)
		}
		t.Cleanup(func() {
			if err := Uninstall(root); err != nil {
				t.Error(err)
			}
			if path, err := managedExecutable(root); err == nil {
				t.Errorf("uninstalled engine still selected: %s", path)
			}
			if _, err := Detect(context.Background(), "", ""); systemErr == nil && err != nil {
				t.Errorf("system engine affected by uninstall: %v", err)
			}
		})
	}
	baseline, err := engine.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("real engine %s produced upright 4:4:4 sRGB %d×%d", engine.Version, baseline.Width, baseline.Height)
	request.Protection = Protection{Width: baseline.Width, Height: baseline.Height, ExactDimensions: true}
	if _, err := Check(baseline.Path, request.Plan, Protection{Width: baseline.Width + 1, Height: baseline.Height, ExactDimensions: true}); err == nil {
		t.Fatal("unexpected shrinking passed")
	}
	crop := &Crop{X: 128, Y: 128, Width: 321, Height: 239}
	request.Plan = Plan{Intent: "原始色调裁剪", Crop: crop}
	neutralCrop, err := engine.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	request.Plan = Plan{Intent: "中间裁剪并调整明暗及白平衡", Exposure: 0.28, Contrast: 11,
		Saturation: -5, Highlights: 12, Shadows: 18, Temperature: 5600, Crop: crop}
	cropped, err := engine.Render(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if cropped.Width != 321 || cropped.Height != 239 || cropped.SHA256 == baseline.SHA256 {
		t.Fatalf("unexpected crop %+v", cropped)
	}
	if cropped.SHA256 == neutralCrop.SHA256 {
		t.Fatal("real RawTherapee did not apply the tonal and white balance PP3 changes")
	}
	intent, err := Prepare(cropped, filepath.Join(t.TempDir(), "完成.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := Publish(intent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(receipt.Path, request.Plan, request.Protection); err != nil {
		t.Fatal(err)
	}
	if hash, err := Hash(source); err != nil || hash != sourceHash {
		t.Fatalf("original changed: %v", err)
	}
}

func testDimensions(t *testing.T) (int, int) {
	t.Helper()
	width, err := strconv.Atoi(os.Getenv("AUTOPHOTO_TEST_WIDTH"))
	if err != nil {
		t.Fatal("invalid AUTOPHOTO_TEST_WIDTH")
	}
	height, err := strconv.Atoi(os.Getenv("AUTOPHOTO_TEST_HEIGHT"))
	if err != nil {
		t.Fatal("invalid AUTOPHOTO_TEST_HEIGHT")
	}
	return width, height
}

func TestUnverifiedDownloadRemainsNonExecutable(t *testing.T) {
	pkg := Package{
		DownloadBytes: 3,
		SHA256:        "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	}
	for _, test := range []struct {
		data  string
		valid bool
	}{
		{"abc", true},
		{"abd", false},
		{"ab", false},
		{"abcd", false},
	} {
		target := filepath.Join(t.TempDir(), "package")
		err := storeVerifiedDownload(strings.NewReader(test.data), pkg, target)
		if (err == nil) != test.valid {
			t.Errorf("verification for %q: %v", test.data, err)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0111 != 0 {
			t.Fatal("download is executable before installation")
		}
	}
}
