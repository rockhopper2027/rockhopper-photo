package media

import (
	"bufio"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Cache struct {
	dir         string
	maxBytes    int64
	mu          sync.Mutex
	active      map[string]*cacheRequest
	memoryOrder list.List
	memory      map[string]*list.Element
	memoryBytes int64
	diskBytes   int64
	generation  uint64
}

type memoryEntry struct {
	key     string
	result  Result
	bytes   int64
	touched time.Time
}

const maxMemoryCache = 32 << 20

type cacheRequest struct {
	done   chan struct{}
	result Result
	err    error
}

type cachedMetadata struct {
	Source   string
	Metadata Metadata
}

const cacheSuffix = ".preview"
const cacheNamespace = "autophoto-media-v1"

func NewCache(dir string, maxBytes int64) (*Cache, error) {
	if maxBytes < 0 {
		return nil, errors.New("negative preview cache limit")
	}
	storage := filepath.Join(dir, cacheNamespace)
	if err := os.MkdirAll(storage, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(storage)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("preview cache must be a directory")
	}
	cache := &Cache{dir: storage, maxBytes: maxBytes, active: map[string]*cacheRequest{}, memory: map[string]*list.Element{}}
	if err = cache.evict(); err != nil {
		return nil, err
	}
	return cache, nil
}

func (c *Cache) Load(ctx context.Context, path, revision string, kind Kind, maxEdge int, develop Developer) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if kind == Full || revision == "" {
		return Load(ctx, path, kind, maxEdge, develop)
	}
	// An offline or replaced original is checked by the catalog independently.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s", revision, kind, maxEdge, colorCacheKey())))
	key := fmt.Sprintf("%x%s", digest, cacheSuffix)
	c.mu.Lock()
	generation := c.generation
	if existing := c.memory[key]; existing != nil {
		c.memoryOrder.MoveToFront(existing)
		entry := existing.Value.(memoryEntry)
		now := time.Now()
		if now.Sub(entry.touched) >= time.Second {
			_ = os.Chtimes(filepath.Join(c.dir, key), now, now)
			entry.touched = now
			existing.Value = entry
		}
		c.mu.Unlock()
		return entry.result, nil
	}
	if existing := c.active[key]; existing != nil {
		c.mu.Unlock()
		select {
		case <-existing.done:
			if (errors.Is(existing.err, context.Canceled) || errors.Is(existing.err, context.DeadlineExceeded)) && ctx.Err() == nil {
				return c.Load(ctx, path, revision, kind, maxEdge, develop)
			}
			return existing.result, existing.err
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	request := &cacheRequest{done: make(chan struct{})}
	c.active[key] = request
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.active, key)
		close(request.done)
		c.mu.Unlock()
	}()
	cachePath := filepath.Join(c.dir, key)
	request.result, request.err = readCached(ctx, cachePath)
	if request.err == nil {
		now := time.Now()
		_ = os.Chtimes(cachePath, now, now)
		c.mu.Lock()
		if generation == c.generation {
			c.remember(key, request.result)
		}
		c.mu.Unlock()
		return request.result, nil
	}
	request.result, request.err = Load(ctx, path, kind, maxEdge, develop)
	if request.err == nil {
		c.mu.Lock()
		if generation == c.generation {
			c.remember(key, request.result)
			if c.maxBytes > 0 {
				var previous int64
				if info, err := os.Lstat(cachePath); err == nil && info.Mode().IsRegular() {
					previous = info.Size()
				}
				if size, err := writeCached(cachePath, request.result); err == nil {
					c.diskBytes += size - previous
					if c.diskBytes > c.maxBytes {
						_ = c.evict()
					}
				}
			}
		}
		c.mu.Unlock()
	}
	return request.result, request.err
}

func readCached(ctx context.Context, path string) (Result, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Result{}, err
	}
	if !info.Mode().IsRegular() {
		return Result{}, errors.New("invalid cached preview")
	}
	f, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	r := bufio.NewReader(contextReader{ctx, f})
	line, err := r.ReadSlice('\n')
	if err != nil {
		return Result{}, err
	}
	var meta cachedMetadata
	if err = json.Unmarshal(line, &meta); err != nil {
		return Result{}, err
	}
	payload := io.NewSectionReader(f, int64(len(line)), min(info.Size(), 128<<20))
	cfg, err := jpeg.DecodeConfig(contextReader{ctx, payload})
	if err != nil {
		return Result{}, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxDecodedPixels {
		return Result{}, errors.New("cached preview exceeds decode pixel budget")
	}
	if _, err = payload.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	select {
	case decodeSlot <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	defer func() { <-decodeSlot }()
	img, err := jpeg.Decode(contextReader{ctx, payload})
	if err != nil {
		return Result{}, err
	}
	return Result{Image: img, Source: meta.Source, Metadata: meta.Metadata}, nil
}

func writeCached(path string, result Result) (int64, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".preview-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(cachedMetadata{Source: result.Source, Metadata: result.Metadata}); err == nil {
		err = jpeg.Encode(f, result.Image, &jpeg.Options{Quality: 94})
	}
	if err != nil {
		f.Close()
		return 0, err
	}
	info, err := f.Stat()
	closeErr := f.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return info.Size(), os.Rename(f.Name(), path)
}

func (c *Cache) remember(key string, result Result) {
	bytes := decodedBytes(result.Image)
	limit := min(c.maxBytes, maxMemoryCache)
	if bytes == 0 || bytes > limit {
		return
	}
	e := c.memoryOrder.PushFront(memoryEntry{key: key, result: result, bytes: bytes, touched: time.Now()})
	c.memory[key] = e
	c.memoryBytes += bytes
	c.trimMemory(limit)
}

func (c *Cache) trimMemory(limit int64) {
	for c.memoryBytes > limit {
		e := c.memoryOrder.Back()
		if e == nil {
			break
		}
		entry := e.Value.(memoryEntry)
		delete(c.memory, entry.key)
		c.memoryBytes -= entry.bytes
		c.memoryOrder.Remove(e)
	}
}

func decodedBytes(img image.Image) int64 {
	switch src := img.(type) {
	case *image.RGBA:
		return int64(len(src.Pix))
	case *image.NRGBA:
		return int64(len(src.Pix))
	case *image.Gray:
		return int64(len(src.Pix))
	case *image.YCbCr:
		return int64(len(src.Y) + len(src.Cb) + len(src.Cr))
	case *image.CMYK:
		return int64(len(src.Pix))
	default:
		return 0
	}
}

type cacheEntry struct {
	name string
	size int64
	time time.Time
}

func (c *Cache) entries() ([]cacheEntry, int64, error) {
	files, err := os.ReadDir(c.dir)
	if err != nil {
		return nil, 0, err
	}
	var entries []cacheEntry
	var total int64
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), cacheSuffix) {
			continue
		}
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		entries = append(entries, cacheEntry{name: file.Name(), size: info.Size(), time: info.ModTime()})
		total += info.Size()
	}
	return entries, total, nil
}

func (c *Cache) evict() error {
	entries, total, err := c.entries()
	if err != nil {
		return err
	}
	c.diskBytes = total
	sort.Slice(entries, func(i, j int) bool { return entries[i].time.Before(entries[j].time) })
	for _, entry := range entries {
		if total <= c.maxBytes {
			break
		}
		if err = os.Remove(filepath.Join(c.dir, entry.name)); err != nil && !os.IsNotExist(err) {
			return err
		}
		total -= entry.size
		c.diskBytes = total
	}
	return nil
}

func (c *Cache) Usage() (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, total, err := c.entries()
	return total, err
}

func (c *Cache) SetLimit(maxBytes int64) error {
	if maxBytes < 0 {
		return errors.New("negative preview cache limit")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBytes = maxBytes
	c.trimMemory(min(maxBytes, maxMemoryCache))
	return c.evict()
}

func (c *Cache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.trimMemory(0)
	entries, _, err := c.entries()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err = os.Remove(filepath.Join(c.dir, entry.name)); err != nil && !os.IsNotExist(err) {
			return err
		}
		c.diskBytes -= entry.size
	}
	c.diskBytes = 0
	return nil
}
