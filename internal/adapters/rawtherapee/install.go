package rawtherapee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type Package struct {
	URL            string
	Version        string
	SHA256         string
	DownloadBytes  int64
	InstalledBytes int64 // Measured extracted apparent size.
}

var managedGeneration = regexp.MustCompile(`^rawtherapee-5\.13-[0-9]+$`)
var interruptedInstall = regexp.MustCompile(`^\.(?:install|engine-current)-[0-9]+$`)

var ErrEngineBusy = errors.New("托管显影引擎正在使用或维护，请暂停任务后重试")
var ErrEngineChanged = errors.New("显影引擎文件已变更，请重新验证引擎")

const managedDigestName = ".autophoto-binary-sha256"

// RecommendedPackage supplies the release-pinned manifest for user confirmation.
func RecommendedPackage() (Package, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return Package{}, errors.New("managed installation is available on Linux x86_64")
	}
	return Package{
		URL:            "https://github.com/RawTherapee/RawTherapee/releases/download/5.13/RawTherapee_5.13_x86_64_release.AppImage",
		Version:        "5.13",
		SHA256:         "746a3509a234804c3a5f66649006ac29ac67f193a8559d2297357949a890b097",
		DownloadBytes:  130180288,
		InstalledBytes: 280746002,
	}, nil
}

// Install downloads and verifies the pinned package, then probes and renders
// the caller's approved local sample before atomically selecting the version.
func Install(ctx context.Context, managedRoot string, smokeTest RenderRequest) (Engine, error) {
	pkg, err := RecommendedPackage()
	if err != nil {
		return Engine{}, err
	}
	return installPackage(ctx, managedRoot, smokeTest, pkg)
}

func installPackage(ctx context.Context, managedRoot string, smokeTest RenderRequest, pkg Package) (Engine, error) {
	if err := ctx.Err(); err != nil {
		return Engine{}, err
	}
	smokeTest.Plan = Plan{Intent: "引擎安装试显影"}
	if err := smokeTest.Plan.Validate(smokeTest.Protection); err != nil {
		return Engine{}, err
	}
	if !validSHA(smokeTest.SourceSHA256) || !strings.EqualFold(filepath.Ext(smokeTest.Source), ".arw") {
		return Engine{}, errors.New("installation requires a local ARW for the smoke test")
	}
	existing, err := hashContext(ctx, smokeTest.Source)
	if err != nil {
		return Engine{}, err
	}
	if existing != smokeTest.SourceSHA256 {
		return Engine{}, errors.New("smoke-test original changed after approval")
	}
	unlock, err := lockManaged(managedRoot)
	if err != nil {
		return Engine{}, err
	}
	defer unlock()
	if err := clearInterruptedInstalls(managedRoot); err != nil {
		return Engine{}, err
	}
	staging, err := os.MkdirTemp(managedRoot, ".install-")
	if err != nil {
		return Engine{}, err
	}
	defer os.RemoveAll(staging)
	archive := filepath.Join(staging, "rawtherapee.AppImage")
	if err := downloadPackage(ctx, pkg, archive); err != nil {
		return Engine{}, err
	}
	if err := os.Chmod(archive, 0700); err != nil {
		return Engine{}, err
	}
	// AppImage's built-in extraction needs no FUSE. Only the digest-verified
	// fixed archive executable reaches this point.
	if _, err := execute(ctx, staging, archive, "--appimage-extract"); err != nil {
		return Engine{}, err
	}
	extracted := filepath.Join(staging, "squashfs-root")
	binary := filepath.Join(extracted, "usr", "bin", "rawtherapee-cli")
	realBinary, err := filepath.EvalSymlinks(binary)
	if err != nil || realBinary != binary {
		return Engine{}, errors.New("unexpected engine archive layout")
	}
	engine, err := Probe(ctx, binary)
	if err != nil {
		return Engine{}, err
	}
	if engine.Version != pkg.Version {
		return Engine{}, errors.New("engine package version disagrees with its manifest")
	}
	smokeTest.Directory = filepath.Join(staging, "smoke")
	if _, err := engine.Render(ctx, smokeTest); err != nil {
		return Engine{}, fmt.Errorf("engine sample render failed: %w", err)
	}
	if err := os.WriteFile(filepath.Join(extracted, managedDigestName), []byte(engine.BinarySHA256+"\n"), 0600); err != nil {
		return Engine{}, err
	}
	if err := fsyncTree(ctx, extracted); err != nil {
		return Engine{}, err
	}
	generation := "rawtherapee-5.13-" + strings.TrimPrefix(filepath.Base(staging), ".install-")
	destination := filepath.Join(managedRoot, generation)
	if err := os.Rename(extracted, destination); err != nil {
		return Engine{}, err
	}
	promoted := false
	defer func() {
		if !promoted {
			os.RemoveAll(destination)
		}
	}()
	root, err := os.OpenRoot(managedRoot)
	if err != nil {
		return Engine{}, err
	}
	defer root.Close()
	if err := syncDirectory(root); err != nil {
		return Engine{}, err
	}
	pointer, err := os.CreateTemp(managedRoot, ".engine-current-")
	if err != nil {
		return Engine{}, err
	}
	defer os.Remove(pointer.Name())
	_, writeErr := pointer.WriteString(generation + "\n")
	if err := errors.Join(writeErr, pointer.Sync(), pointer.Close()); err != nil {
		return Engine{}, err
	}
	if err := ctx.Err(); err != nil {
		return Engine{}, err
	}
	if err := os.Rename(pointer.Name(), filepath.Join(managedRoot, "current")); err != nil {
		return Engine{}, err
	}
	promoted = true
	if err := syncDirectory(root); err != nil {
		return Engine{}, err
	}
	engine.Path = filepath.Join(destination, "usr", "bin", "rawtherapee-cli")
	return engine, nil
}

func downloadPackage(ctx context.Context, pkg Package, target string) error {
	client := http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if len(via) > 5 || request.URL.Scheme != "https" || (request.URL.Host != "github.com" && request.URL.Host != "release-assets.githubusercontent.com") {
			return errors.New("engine download redirected to an unapproved host")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.URL, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || (response.ContentLength != -1 && response.ContentLength != pkg.DownloadBytes) {
		return errors.New("engine download size or status differs from manifest")
	}
	return storeVerifiedDownload(response.Body, pkg, target)
}

func storeVerifiedDownload(body io.Reader, pkg Package, target string) error {
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, pkg.DownloadBytes+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if size != pkg.DownloadBytes || hex.EncodeToString(hash.Sum(nil)) != pkg.SHA256 {
		return errors.New("engine download differs from manifest digest or size")
	}
	return nil
}

func fsyncTree(ctx context.Context, dir string) error {
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			value, err := os.Readlink(path)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(dir, filepath.Join(filepath.Dir(path), value))
			if err != nil || filepath.IsAbs(value) || !filepath.IsLocal(relative) {
				return errors.New("engine archive has a symlink outside the extracted package")
			}
			return nil
		}
		if !entry.Type().IsRegular() && !entry.IsDir() {
			return errors.New("unsupported engine archive entry")
		}
		fd, err := os.Open(path)
		if err != nil {
			return err
		}
		return errors.Join(fd.Sync(), fd.Close())
	})
}

func managedExecutable(managedRoot string) (string, error) {
	if !filepath.IsAbs(managedRoot) {
		return "", errors.New("managed engine directory must be absolute")
	}
	root, err := os.OpenRoot(managedRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := root.OpenFile("current", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return "", errors.New("invalid managed engine selection")
	}
	data, err := io.ReadAll(io.LimitReader(file, 129))
	if err != nil {
		return "", err
	}
	generation := strings.TrimSpace(string(data))
	if !managedGeneration.MatchString(generation) {
		return "", errors.New("invalid engine generation")
	}
	relative := filepath.Join(generation, "usr", "bin", "rawtherapee-cli")
	info, err = root.Lstat(relative)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("invalid managed executable")
	}
	path := filepath.Join(managedRoot, relative)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if resolved != path {
		return "", errors.New("invalid managed executable path")
	}
	return path, nil
}

func lockManaged(directory string) (func(), error) {
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory || directory == "/" {
		return nil, errors.New("managed engine directory must be an absolute application directory")
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(directory)
	if err != nil {
		return nil, err
	}
	if real != directory || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("invalid application engine directory ownership or permissions")
	}
	return acquireEngineLock(directory, true)
}

func managedGenerationDir(binary string) string {
	bin := filepath.Dir(binary)
	usr := filepath.Dir(bin)
	generation := filepath.Dir(usr)
	if filepath.Base(binary) != "rawtherapee-cli" || filepath.Base(bin) != "bin" ||
		filepath.Base(usr) != "usr" || !managedGeneration.MatchString(filepath.Base(generation)) {
		return ""
	}
	for _, marker := range []string{
		filepath.Join(generation, managedDigestName),
		filepath.Join(filepath.Dir(generation), ".engine-lock"),
	} {
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			return generation
		}
	}
	return ""
}

func lockEngineUse(binary string) (func(), error) {
	generation := managedGenerationDir(binary)
	if generation == "" {
		return func() {}, nil
	}
	return acquireEngineLock(filepath.Dir(generation), false)
}

func checkManagedDigest(binary, digest string) error {
	generation := managedGenerationDir(binary)
	if generation == "" {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(generation, managedDigestName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ErrEngineChanged
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != 65 {
		return ErrEngineChanged
	}
	want, err := io.ReadAll(io.LimitReader(file, 65))
	if err != nil || string(want) != digest+"\n" {
		return ErrEngineChanged
	}
	return nil
}

func acquireEngineLock(directory string, exclusive bool) (func(), error) {
	flags := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	mode := syscall.LOCK_SH
	if exclusive {
		flags = os.O_CREATE | os.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
		mode = syscall.LOCK_EX
	}
	lock, err := os.OpenFile(filepath.Join(directory, ".engine-lock"), flags, 0600)
	if err != nil {
		return nil, err
	}
	info, err := lock.Stat()
	if err != nil || !info.Mode().IsRegular() {
		lock.Close()
		return nil, errors.New("invalid managed engine lock")
	}
	if err := syscall.Flock(int(lock.Fd()), mode|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrEngineBusy
		}
		return nil, err
	}
	return func() { lock.Close() }, nil
}

// Uninstall removes entries belonging to the managed engine directory.
func Uninstall(managedRoot string) error {
	unlock, err := lockManaged(managedRoot)
	if err != nil {
		return err
	}
	defer unlock()
	root, err := os.OpenRoot(managedRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := clearInterruptedInstalls(managedRoot); err != nil {
		return err
	}
	if err := root.Remove("current"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := syncDirectory(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(managedRoot)
	if err != nil {
		return err
	}
	var result error
	for _, entry := range entries {
		if managedGeneration.MatchString(entry.Name()) {
			result = errors.Join(result, root.RemoveAll(entry.Name()))
		}
	}
	return errors.Join(result, syncDirectory(root))
}

// The caller holds the management lock, so these entries belong to an
// interrupted installation.
func clearInterruptedInstalls(directory string) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	var result error
	for _, entry := range entries {
		if interruptedInstall.MatchString(entry.Name()) {
			result = errors.Join(result, root.RemoveAll(entry.Name()))
		}
	}
	return result
}
