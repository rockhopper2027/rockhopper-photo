package rawtherapee

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var testFrame = Protection{Width: 96, Height: 72, LockFrame: true, ExactDimensions: true}
var testPlan = Plan{Intent: "验证显影交付"}

func TestJPEGQualityControlRejectsFaults(t *testing.T) {
	baseline := jpegFixture(t, "candidate")
	if _, err := Check(filepath.Join("testdata", "candidate.jpg"), testPlan, testFrame); err != nil {
		t.Fatalf("valid output refused: %v", err)
	}
	icc := bytes.Index(baseline, []byte("ICC_PROFILE\x00"))
	sof := bytes.Index(baseline, []byte{0xff, 0xc0})
	scan := bytes.Index(baseline, []byte{0xff, 0xda})
	if icc < 0 || sof < 0 || scan < 0 {
		t.Fatal("unexpected fixture structure")
	}
	wrongICC := bytes.Clone(baseline)
	wrongICC[icc+14+100] ^= 1
	subsampled := bytes.Clone(baseline)
	subsampled[sof+11] = 0x22
	exif := []byte{'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	truncatedScan := append(bytes.Clone(baseline[:scan+24]), 0xff, 0xd9)
	extraEOI := append(bytes.Clone(baseline), 0xff, 0xd9)
	largerFrame := testFrame
	largerFrame.Width++
	for _, c := range []struct {
		name          string
		content       []byte
		frame         Protection
		errorContains string
	}{
		{"early-eof", baseline[:len(baseline)-1], testFrame, "truncated"},
		{"truncated-entropy", truncatedScan, testFrame, "unable to decode"},
		{"trailing-bytes", extraEOI, testFrame, "one complete scan"},
		{"wrong-orientation", insertJPEGMarker(baseline, 0xe1, exif), testFrame, "orientation"},
		{"metadata", insertJPEGMarker(baseline, 0xe1, []byte("private XMP")), testFrame, "EXIF or XMP"},
		{"wrong-profile", wrongICC, testFrame, "sRGB profile"},
		{"chroma-subsampling", subsampled, testFrame, "4:4:4"},
		{"wrong-dimensions", baseline, largerFrame, "dimensions"},
		{"magenta", jpegFixture(t, "magenta"), testFrame, "magenta"},
		{"filled-border", jpegFixture(t, "border"), testFrame, "border"},
	} {
		t.Run(c.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "candidate.jpg")
			if err := os.WriteFile(output, c.content, 0600); err != nil {
				t.Fatal(err)
			}
			if result, err := Check(output, testPlan, c.frame); err == nil || !strings.Contains(err.Error(), c.errorContains) || result.SHA256 != "" {
				t.Fatalf("fault result %+v: %v, want %q", result, err, c.errorContains)
			}
		})
	}
}

func insertJPEGMarker(jpeg []byte, marker byte, payload []byte) []byte {
	out := []byte{0xff, 0xd8, 0xff, marker, 0, 0}
	binary.BigEndian.PutUint16(out[4:], uint16(len(payload)+2))
	out = append(out, payload...)
	return append(out, jpeg[2:]...)
}

func jpegFixture(t *testing.T, name string) []byte {
	t.Helper()
	bytes, err := os.ReadFile(filepath.Join("testdata", name+".jpg"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes
}

func TestProcessDeathDuringPublication(t *testing.T) {
	for _, phase := range []string{"staged", "published"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			child := exec.Command(os.Args[0], "-test.run=^TestPublicationCrashChild$")
			child.Env = append(os.Environ(), "AUTOPHOTO_CRASH_PHASE="+phase, "AUTOPHOTO_CRASH_DIR="+dir)
			output, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("expected a real kill after %s, got %v: %s", phase, err, output)
			}
			journal, err := os.ReadFile(filepath.Join(dir, "intent.json"))
			if err != nil {
				t.Fatal(err)
			}
			var intent PublishIntent
			if err := json.Unmarshal(journal, &intent); err != nil {
				t.Fatal(err)
			}
			receipt, err := Recover(intent)
			if phase == "staged" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("startup recovery performed a new publication: %+v %v", receipt, err)
				}
				receipt, err = Publish(intent)
			}
			if err != nil || receipt.SHA256 != intent.SHA256 || receipt.Path != intent.Target {
				t.Fatalf("bad receipt %+v: %v", receipt, err)
			}
			verified, err := Check(receipt.Path, testPlan, testFrame)
			if err != nil || verified.SHA256 != intent.SHA256 {
				t.Fatalf("delivered JPEG cannot be reopened: %+v %v", verified, err)
			}
			if _, err := os.Stat(intent.Temporary); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging file remains after recovery: %v", err)
			}
		})
	}
}

func TestPublicationCrashChild(t *testing.T) {
	phase := os.Getenv("AUTOPHOTO_CRASH_PHASE")
	if phase == "" {
		return
	}
	dir := os.Getenv("AUTOPHOTO_CRASH_DIR")
	candidate, err := Check(filepath.Join("testdata", "candidate.jpg"), testPlan, testFrame)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := Prepare(candidate, filepath.Join(dir, "target.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	journal, err := os.Create(filepath.Join(dir, "intent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(json.NewEncoder(journal).Encode(intent), journal.Sync(), journal.Close()); err != nil {
		t.Fatal(err)
	}
	if phase == "published" {
		if _, err := Publish(intent); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}

func TestManagedInstallCancelsDuringDownload(t *testing.T) {
	root, binary := fakeManagedEngine(t, false)
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "64")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial download"))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	source := filepath.Join(t.TempDir(), "source.arw")
	if err := os.WriteFile(source, []byte("test-only source"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := Hash(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := installPackage(ctx, root, RenderRequest{Source: source, SourceSHA256: hash, Protection: testFrame},
			Package{URL: server.URL, Version: "5.13", SHA256: strings.Repeat("0", 64), DownloadBytes: 64})
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("installation stopped before streaming: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled installation did not return")
	}
	engine, err := Detect(context.Background(), "", root)
	if err != nil || engine.Path != binary {
		t.Fatalf("previous engine lost after cancellation: %+v %v", engine, err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(root, ".install-*"))
	if len(leftovers) != 0 {
		t.Fatalf("canceled download left staging directories: %v", leftovers)
	}
}

func TestManagedUninstallRefusesActiveRender(t *testing.T) {
	root, binary := fakeManagedEngine(t, true)
	engine, err := Detect(context.Background(), "", root)
	if err != nil || engine.Path != binary {
		t.Fatalf("fake engine was not discovered: %+v %v", engine, err)
	}
	source := filepath.Join(t.TempDir(), "source.arw")
	if err := os.WriteFile(source, []byte("test-only source"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := Hash(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	work := t.TempDir()
	go func() {
		_, err := engine.Render(ctx, RenderRequest{Source: source, SourceSHA256: hash, Directory: work, Plan: testPlan, Protection: testFrame})
		done <- err
	}()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	started := filepath.Join(filepath.Dir(binary), "render-started")
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("render stopped before child startup: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
	if err := Uninstall(root); !errors.Is(err, ErrEngineBusy) {
		t.Fatalf("active engine could be uninstalled: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled engine did not exit")
	}
	if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
		t.Fatalf("private work survived canceled render: %v %v", entries, err)
	}
	if err := Uninstall(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(binary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed engine remains after uninstall: %v", err)
	}
}

func TestManagedBinaryTamperingStopsBeforeExecution(t *testing.T) {
	root, binary := fakeManagedEngine(t, false)
	engine, err := Probe(context.Background(), binary)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "unexpected-execution")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\ntouch \""+marker+"\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Probe(context.Background(), binary); !errors.Is(err, ErrEngineChanged) {
		t.Fatalf("tampered engine was accepted: %v", err)
	}
	if _, err := engine.Render(context.Background(), RenderRequest{Source: "source.arw", SourceSHA256: strings.Repeat("0", 64),
		Directory: t.TempDir(), Plan: testPlan, Protection: testFrame}); !errors.Is(err, ErrEngineChanged) {
		t.Fatalf("cached engine silently changed: %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tampered engine was executed: %v", err)
	}
}

func fakeManagedEngine(t *testing.T, slow bool) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "engine")
	unlock, err := lockManaged(root)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	generation := filepath.Join(root, "rawtherapee-5.13-123")
	binary := filepath.Join(generation, "usr", "bin", "rawtherapee-cli")
	if err := os.MkdirAll(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$1" = "-h" ]; then
  printf '%s\n' 'RawTherapee, version 5.13, command line.' '-js<1-3> -p <file>'
  exit 255
fi
`
	if slow {
		script += `: > "$(dirname -- "$0")/render-started"
exec sleep 60
`
	}
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	digest, err := Hash(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(generation, managedDigestName), []byte(digest+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "current"), []byte(filepath.Base(generation)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return root, binary
}

func TestRenderUsesIsolatedOriginalAndPP3(t *testing.T) {
	directory := t.TempDir()
	original := filepath.Join(directory, "source.ARW")
	sidecar := original + ".pp3"
	fixture := filepath.Join(directory, "fixture.jpg")
	for name, contents := range map[string][]byte{
		original: []byte("approved original"),
		sidecar:  []byte("existing user PP3 must never be passed to the engine"),
		fixture:  jpegFixture(t, "candidate"),
	} {
		if err := os.WriteFile(name, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	revision, err := Hash(original)
	if err != nil {
		t.Fatal(err)
	}
	sidecarRevision, err := Hash(sidecar)
	if err != nil {
		t.Fatal(err)
	}
	enginePath := filepath.Join(directory, "fake-cli")
	script := `#!/bin/sh
if [ "$1" = "-h" ]; then
  printf '%s\n' 'RawTherapee, version 5.13, command line.' '-js<1-3> -p <file>'
  exit 255
fi
set -eu
test -z "${AUTOPHOTO_TEST_TOKEN+x}"
test "$1" = "-q" && test "$2" = "-o" && test "$4" = "-p"
test "$6" = "-j95" && test "$7" = "-js3" && test "$8" = "-c"
test "$9" = "$PWD/source.arw" && test ! -e "$9.pp3"
grep -q '^Compensation=0.750000$' "$5"
grep -q '^OutputProfile=RTv4_sRGB$' "$5"
grep -q '^Mode=2$' "$5"
cp -- "$(dirname -- "$0")/fixture.jpg" "$3"
`
	if err := os.WriteFile(enginePath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUTOPHOTO_TEST_TOKEN", "private model credential")
	engine, err := Probe(context.Background(), enginePath)
	if err != nil {
		t.Fatal(err)
	}
	plan := Plan{Intent: "[RAW] hidden user note", Exposure: 0.75}
	result, err := engine.Render(context.Background(), RenderRequest{
		Source: original, SourceSHA256: revision, Directory: filepath.Join(directory, "work"), Plan: plan, Protection: testFrame,
	})
	if err != nil || result.ProfileVersion != ProfileVersion {
		t.Fatalf("isolated render failed: %+v %v", result, err)
	}
	profile, err := os.ReadFile(result.Profile)
	if err != nil || strings.Contains(string(profile), plan.Intent) {
		t.Fatalf("PP3 contains arbitrary text: %v", err)
	}
	files, err := os.ReadDir(filepath.Dir(result.Path))
	if err != nil || len(files) != 2 {
		t.Fatalf("private inputs or configuration remained after render: %v %v", files, err)
	}
	for path, want := range map[string]string{original: revision, sidecar: sidecarRevision} {
		if got, err := Hash(path); err != nil || got != want {
			t.Fatalf("original or sidecar changed: %v", err)
		}
	}
}

func TestPublicationLinksVerifiedInodeWhenStagingNameChanges(t *testing.T) {
	candidate, err := Check(filepath.Join("testdata", "candidate.jpg"), testPlan, testFrame)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	intent, err := Prepare(candidate, filepath.Join(dir, "delivery.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	staged := filepath.Base(intent.Temporary)
	verified, err := openVerified(root, staged, intent)
	if err != nil {
		t.Fatal(err)
	}
	defer verified.Close()
	if err := root.Rename(staged, "moved"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(staged, []byte("foreign bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := linkVerified(root, verified, filepath.Base(intent.Target)); err != nil {
		t.Fatal(err)
	}
	if _, err := Recover(intent); err != nil {
		t.Fatal(err)
	}
	if content, err := root.ReadFile(staged); err != nil || string(content) != "foreign bytes" {
		t.Fatalf("foreign replacement was modified: %q %v", content, err)
	}
}
