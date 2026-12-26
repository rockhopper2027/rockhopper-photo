package rawtherapee

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var ErrConflict = errors.New("delivery conflicts with a file at the target")
var ErrRecovery = errors.New("delivery ownership cannot be established")

const publishPrefix = ".autophoto-publish-"

// Prepare creates and synchronizes a staging file without creating the target.
// Persist the original export request before calling Prepare and the returned
// intent before calling Publish.
func Prepare(candidate Candidate, target string) (PublishIntent, error) {
	return prepareCopy(context.Background(), candidate, target)
}

func prepareCopy(ctx context.Context, candidate Candidate, target string) (PublishIntent, error) {
	if !validSHA(candidate.SHA256) {
		return PublishIntent{}, errors.New("delivery requires a checked JPEG and an absolute JPEG target")
	}
	return prepare(target, func(temp *os.File) (string, error) {
		source, err := os.OpenFile(candidate.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", err
		}
		defer source.Close()
		info, err := source.Stat()
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 {
			return "", errors.New("candidate is not a supported regular file")
		}
		hash := sha256.New()
		if _, err := io.Copy(io.MultiWriter(temp, hash), io.LimitReader(contextReader{ctx, source}, (128<<20)+1)); err != nil {
			return "", err
		}
		if hex.EncodeToString(hash.Sum(nil)) != candidate.SHA256 {
			return "", errors.New("candidate changed after checking")
		}
		return candidate.SHA256, nil
	})
}

func prepare(target string, write func(*os.File) (string, error)) (PublishIntent, error) {
	if !filepath.IsAbs(target) || !jpegExtension(target) {
		return PublishIntent{}, errors.New("delivery requires an absolute JPEG target")
	}
	target = filepath.Clean(target)
	directory, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return PublishIntent{}, err
	}
	target = filepath.Join(directory, filepath.Base(target))
	root, err := os.OpenRoot(directory)
	if err != nil {
		return PublishIntent{}, err
	}
	defer root.Close()
	if _, err := root.Lstat(filepath.Base(target)); err == nil {
		return PublishIntent{}, ErrConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return PublishIntent{}, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return PublishIntent{}, err
	}
	name := publishPrefix + hex.EncodeToString(random[:]) + ".tmp"
	temp, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return PublishIntent{}, err
	}
	keep := false
	defer func() {
		temp.Close()
		if !keep {
			root.Remove(name)
		}
	}()
	digest, err := write(temp)
	if err != nil {
		return PublishIntent{}, err
	}
	if err := temp.Sync(); err != nil {
		return PublishIntent{}, err
	}
	stat, err := temp.Stat()
	if err != nil {
		return PublishIntent{}, err
	}
	if err := temp.Close(); err != nil {
		return PublishIntent{}, err
	}
	if err := syncDirectory(root); err != nil {
		return PublishIntent{}, err
	}
	id := stat.Sys().(*syscall.Stat_t)
	keep = true
	return PublishIntent{Target: target, Temporary: filepath.Join(directory, name), SHA256: digest, Device: uint64(id.Dev), Inode: id.Ino}, nil
}

// Publish uses an atomic no-overwrite directory operation and rereads the
// target identity and content before reporting success.
func Publish(intent PublishIntent) (Receipt, error) {
	return reconcile(intent, true)
}

// Recover verifies a previously published target without creating one. A
// missing target can be published on explicit task resumption with Publish.
func Recover(intent PublishIntent) (Receipt, error) {
	return reconcile(intent, false)
}

func reconcile(intent PublishIntent, publish bool) (Receipt, error) {
	if !filepath.IsAbs(intent.Target) || !jpegExtension(intent.Target) || !validSHA(intent.SHA256) || intent.Inode == 0 ||
		filepath.Clean(intent.Target) != intent.Target || filepath.Clean(intent.Temporary) != intent.Temporary ||
		filepath.Dir(intent.Target) != filepath.Dir(intent.Temporary) ||
		!strings.HasPrefix(filepath.Base(intent.Temporary), publishPrefix) || !strings.HasSuffix(intent.Temporary, ".tmp") {
		return Receipt{}, ErrRecovery
	}
	root, err := os.OpenRoot(filepath.Dir(intent.Target))
	if err != nil {
		return Receipt{}, err
	}
	defer root.Close()
	target, temp := filepath.Base(intent.Target), filepath.Base(intent.Temporary)
	err = verifyPublished(root, target, intent)
	if publish && errors.Is(err, os.ErrNotExist) {
		source, openErr := openVerified(root, temp, intent)
		if openErr != nil {
			return Receipt{}, fmt.Errorf("%w: staging file verification failed (%v)", ErrRecovery, openErr)
		}
		linkErr := linkVerified(root, source, target)
		source.Close()
		if linkErr != nil && !errors.Is(linkErr, os.ErrExist) {
			return Receipt{}, fmt.Errorf("filesystem cannot safely publish this delivery: %w", linkErr)
		}
		err = verifyPublished(root, target, intent)
	}
	if err != nil {
		return Receipt{}, err
	}
	if err := syncDirectory(root); err != nil {
		return Receipt{}, err
	}
	if sameIdentity(root, temp, intent) {
		// A crash before or after cleanup can be recovered from the target.
		_ = root.Remove(temp)
	}
	return Receipt{Path: intent.Target, SHA256: intent.SHA256}, nil
}

func sameIdentity(root *os.Root, name string, intent PublishIntent) bool {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	stat := info.Sys().(*syscall.Stat_t)
	return uint64(stat.Dev) == intent.Device && stat.Ino == intent.Inode
}

func verifyPublished(root *os.Root, name string, intent PublishIntent) error {
	file, err := openVerified(root, name, intent)
	if err != nil {
		return err
	}
	return file.Close()
}

func openVerified(root *os.Root, name string, intent PublishIntent) (*os.File, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, err
	}
	verified := false
	defer func() {
		if !verified {
			file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	id := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 || uint64(id.Dev) != intent.Device || id.Ino != intent.Inode {
		return nil, ErrConflict
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(file, (128<<20)+1)); err != nil {
		return nil, err
	}
	if hex.EncodeToString(hash.Sum(nil)) != intent.SHA256 || !sameIdentity(root, name, intent) {
		return nil, ErrConflict
	}
	verified = true
	return file, nil
}

func linkVerified(root *os.Root, source *os.File, target string) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	// Keep both files open and link the exact verified inode through procfs.
	// AT_SYMLINK_FOLLOW applies to the procfs descriptor, not the target.
	procPath, err := syscall.BytePtrFromString("/proc/self/fd/" + strconv.FormatUint(uint64(source.Fd()), 10))
	if err != nil {
		return err
	}
	targetName, err := syscall.BytePtrFromString(target)
	if err != nil {
		return err
	}
	const atSymlinkFollow = 0x400
	const atFDCWD = -100
	cwd := atFDCWD
	_, _, errno := syscall.Syscall6(syscall.SYS_LINKAT, uintptr(cwd), uintptr(unsafe.Pointer(procPath)),
		directory.Fd(), uintptr(unsafe.Pointer(targetName)), atSymlinkFollow, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

func syncDirectory(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func jpegExtension(path string) bool {
	extension := strings.ToLower(filepath.Ext(path))
	return extension == ".jpeg" || extension == ".jpg"
}
