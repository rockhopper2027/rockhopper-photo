package rawtherapee

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"autophoto/internal/adapters/media"
)

var cliVersion = regexp.MustCompile(`(?m)^RawTherapee, version (5\.13(?:\.\d+)?), command line\.`)

func Probe(ctx context.Context, path string) (Engine, error) {
	if !filepath.IsAbs(path) {
		return Engine{}, errors.New("engine path must be absolute")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Engine{}, err
	}
	unlock, err := lockEngineUse(path)
	if err != nil {
		return Engine{}, err
	}
	defer unlock()
	info, err := os.Stat(path)
	if err != nil {
		return Engine{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return Engine{}, errors.New("engine path is not an executable file")
	}
	directory, err := os.MkdirTemp("", "autophoto-engine-probe-")
	if err != nil {
		return Engine{}, err
	}
	defer os.RemoveAll(directory)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	digest, err := hashContext(ctx, path)
	if err != nil {
		return Engine{}, err
	}
	if err := checkManagedDigest(path, digest); err != nil {
		return Engine{}, err
	}
	output, err := execute(ctx, directory, path, "-h")
	if err != nil {
		var exit *exec.ExitError
		// RawTherapee 5.13 prints help and returns -1 (255 on Linux).
		if !errors.As(err, &exit) || exit.ExitCode() != 255 {
			return Engine{}, err
		}
	}
	version := cliVersion.FindSubmatch(output)
	if version == nil || !bytes.Contains(output, []byte("-js<1-3>")) || !bytes.Contains(output, []byte("-p <")) {
		return Engine{}, errors.New("RawTherapee CLI 5.13 with PP3 and JPEG 4:4:4 support is required")
	}
	return Engine{Path: path, Version: string(version[1]), BinarySHA256: digest}, nil
}

func Detect(ctx context.Context, explicitPath, managedRoot string) (Engine, error) {
	if explicitPath != "" {
		return Probe(ctx, explicitPath)
	}
	var candidates []string
	if managedRoot != "" {
		path, err := managedExecutable(managedRoot)
		if err == nil {
			candidates = append(candidates, path)
		}
	}
	candidates = append(candidates, "/usr/bin/rawtherapee-cli", "/usr/local/bin/rawtherapee-cli")
	for _, path := range candidates {
		engine, err := Probe(ctx, path)
		if err == nil || errors.Is(err, ErrEngineBusy) {
			return engine, err
		}
		if err := ctx.Err(); err != nil {
			return Engine{}, err
		}
	}
	return Engine{}, errors.New("compatible RawTherapee CLI is unavailable")
}

// Render reads the exact approved source bytes through an isolated copy.
func (e Engine) Render(ctx context.Context, request RenderRequest) (Candidate, error) {
	if err := request.Plan.Validate(request.Protection); err != nil {
		return Candidate{}, err
	}
	extension := strings.ToLower(filepath.Ext(request.Source))
	if !supportedSource(request.Source) || !validSHA(request.SourceSHA256) {
		return Candidate{}, errors.New("render requires an ARW, DNG, or JPEG and its approved SHA-256")
	}
	version := request.ProfileVersion
	if version == "" {
		version = ProfileVersion
	}
	if version != ProfileVersion && (version != LegacyProfileVersion || extension != ".arw" || request.Plan.hasV2Adjustments()) {
		return Candidate{}, errors.New("source or adjustments are incompatible with the requested profile version")
	}
	if !filepath.IsAbs(e.Path) || e.Version == "" || !validSHA(e.BinarySHA256) {
		return Candidate{}, errors.New("render requires a probed engine")
	}
	unlock, err := lockEngineUse(e.Path)
	if err != nil {
		return Candidate{}, err
	}
	defer unlock()
	digest, err := hashContext(ctx, e.Path)
	if err != nil {
		return Candidate{}, err
	}
	if digest != e.BinarySHA256 {
		return Candidate{}, ErrEngineChanged
	}
	if err := checkManagedDigest(e.Path, digest); err != nil {
		return Candidate{}, err
	}
	base, err := filepath.Abs(request.Directory)
	if err != nil {
		return Candidate{}, err
	}
	if err := os.MkdirAll(base, 0700); err != nil {
		return Candidate{}, err
	}
	directory, err := os.MkdirTemp(base, "render-")
	if err != nil {
		return Candidate{}, err
	}
	complete := false
	defer func() {
		if !complete {
			os.RemoveAll(directory)
		}
	}()
	input := filepath.Join(directory, "source"+extension)
	if err := copySource(ctx, request.Source, input, request.SourceSHA256); err != nil {
		return Candidate{}, err
	}
	defer os.Remove(input)
	settings := profile(request.Plan)
	switch extension {
	case ".jpg", ".jpeg":
		metadata, err := media.Inspect(ctx, input)
		if err != nil {
			return Candidate{}, err
		}
		width, height := metadata.Width, metadata.Height
		if metadata.Orientation >= 5 {
			width, height = height, width
		}
		if width != request.Protection.Width || height != request.Protection.Height {
			return Candidate{}, errors.New("JPEG orientation or dimensions differ from the approved frame")
		}
		request.Protection.ExactDimensions = true
		settings = append(settings, jpegOrientationProfile(metadata.Orientation)...)
	case ".dng":
		width, height, err := media.RAWDimensions(ctx, input)
		if err != nil {
			return Candidate{}, err
		}
		margin := 0
		if request.Protection.ExactDimensions {
			// A checked baseline may include a few additional active pixels.
			margin = rawReferenceMargin
		}
		if !matchesReference(request.Protection.Width, request.Protection.Height, width, height, margin) {
			return Candidate{}, errors.New("DNG dimensions differ from the approved frame")
		}
	}
	pp3 := filepath.Join(directory, "parameters.pp3")
	if err := os.WriteFile(pp3, settings, 0600); err != nil {
		return Candidate{}, err
	}
	output := filepath.Join(directory, "candidate.jpg")
	if _, err := execute(ctx, directory, e.Path, "-q", "-o", output, "-p", pp3, "-j95", "-js3", "-c", input); err != nil {
		return Candidate{}, err
	}
	if err := ctx.Err(); err != nil {
		return Candidate{}, err
	}
	candidate, err := Check(output, request.Plan, request.Protection)
	if err != nil {
		return Candidate{}, err
	}
	if err := ctx.Err(); err != nil {
		return Candidate{}, err
	}
	candidate.Profile, candidate.EngineVersion, candidate.ProfileVersion = pp3, e.Version, version
	for _, name := range []string{"config", "cache", "home", "tmp"} {
		if err := os.RemoveAll(filepath.Join(directory, name)); err != nil {
			return Candidate{}, err
		}
	}
	complete = true
	return candidate, nil
}

func supportedSource(path string) bool {
	return media.IsRAW(path) || jpegExtension(path)
}

func copySource(ctx context.Context, source, target, expected string) error {
	input, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 256<<20 {
		return errors.New("invalid or unsupported source file size")
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(output, digest), io.LimitReader(contextReader{ctx, input}, info.Size()+1))
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return errors.New("original changed after approval")
	}
	return nil
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buffer)
}

func execute(ctx context.Context, directory, binary string, args ...string) ([]byte, error) {
	for _, name := range []string{"config", "cache", "home", "tmp"} {
		if err := os.MkdirAll(filepath.Join(directory, name), 0700); err != nil {
			return nil, err
		}
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Dir = directory
	command.Env = []string{
		"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "LC_ALL=C.UTF-8",
		"HOME=" + filepath.Join(directory, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(directory, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(directory, "cache"),
		"TMPDIR=" + filepath.Join(directory, "tmp"),
		"OMP_NUM_THREADS=4",
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	command.WaitDelay = 2 * time.Second
	var output cappedOutput
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return output.Bytes(), fmt.Errorf("RawTherapee process failed: %w", err)
	}
	return output.Bytes(), nil
}

type cappedOutput struct{ bytes.Buffer }

func (b *cappedOutput) Write(content []byte) (int, error) {
	if remaining := (64 << 10) - b.Len(); remaining > 0 {
		b.Buffer.Write(content[:min(remaining, len(content))])
	}
	return len(content), nil
}

func Hash(path string) (string, error) {
	return hashContext(context.Background(), path)
}

func hashContext(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("content hash requires a regular file")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx, file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func validSHA(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}
