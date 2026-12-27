// Package app connects the desktop use cases. No UI state is needed to resume a task.
package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/app/agent"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

type State interface {
	jobs.Journal
	Clear(string) error
}
type Preferences struct {
	Profile             StyleProfile
	Guided              bool
	Folders             []string
	RecursiveFolders    []string
	ThumbnailSize       string
	ManualReview        bool
	Engine, Destination string
	CacheMB             int64
}
type Workspace struct {
	Root    string
	DB      State
	Library *cat.Catalog
	Cache   *media.Cache
	Models  api.Store
	Client  *api.Client
	Jobs    *jobs.Service
	Session api.SessionStore
	Secure  api.CredentialStore
	mu      sync.RWMutex
	prefs   Preferences
}

func (w *Workspace) Init(ctx context.Context) error {
	w.prefs.CacheMB = 512
	w.prefs.Profile = StyleProfile{Style: Styles[0], Strength: Strengths[1], Delivery: DeliveryPresets[0]}
	if err := w.DB.Get("preferences", 1, &w.prefs); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var err error
	w.Cache, err = media.NewCache(filepath.Join(w.Root, "cache"), w.prefs.CacheMB*1000000)
	if err != nil {
		return err
	}
	w.Client = api.NewClient()
	w.Client.Meter, err = api.OpenMeter(w.DB)
	if err != nil {
		return err
	}
	w.Secure = api.SystemStore{}
	if err = w.Models.Init(ctx); err != nil {
		return err
	}
	w.Jobs = &jobs.Service{Journal: w.DB, Root: w.Root, Library: w.Library, Engine: w.Engine, Resolve: w.Resolve, Client: w.Client}
	return w.Jobs.Recover(ctx)
}
func (w *Workspace) Preferences() Preferences { w.mu.RLock(); defer w.mu.RUnlock(); return w.prefs }
func (w *Workspace) Set(p Preferences) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p.CacheMB < 1 || p.CacheMB > 100000 {
		return errors.New("缓存范围为 1–100000 MB")
	}
	if p.CacheMB != w.prefs.CacheMB {
		if err := w.Cache.SetLimit(p.CacheMB * 1000000); err != nil {
			return err
		}
	}
	if err := w.DB.Put("preferences", 1, p); err != nil {
		return err
	}
	w.prefs = p
	return nil
}
func (w *Workspace) Managed() string { return filepath.Join(w.Root, "engine") }
func (w *Workspace) Engine(ctx context.Context) (rt.Engine, error) {
	return rt.Detect(ctx, w.Preferences().Engine, w.Managed())
}
func (w *Workspace) Resolve(ctx context.Context, role string) (api.Connection, string, error) {
	c, err := w.Models.Role(ctx, role)
	if err != nil {
		return c, "", errors.New("请先在设置中测试模型并分配对应角色")
	}
	if c.KeyRef == "" {
		return c, "", nil
	}
	if k, e := w.Session.Get(ctx, c.KeyRef); e == nil {
		return c, k, nil
	}
	k, e := w.Secure.Get(ctx, c.KeyRef)
	if e != nil {
		return c, "", errors.New("密钥不可用，请重新输入并测试连接")
	}
	return c, k, nil
}
func (w *Workspace) DeleteConnection(ctx context.Context, c api.Connection) error {
	if err := w.Models.Delete(ctx, c.ID); err != nil {
		return err
	}
	if c.KeyRef != "" {
		if _, e := w.Session.Get(ctx, c.KeyRef); e == nil {
			return w.Session.Delete(ctx, c.KeyRef)
		}
		return w.Secure.Delete(ctx, c.KeyRef)
	}
	return nil
}
func (w *Workspace) TestAndSave(ctx context.Context, c api.Connection, key string, roles []string) (string, error) {
	if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Model) == "" || c.Timeout < time.Second || c.Timeout > 600*time.Second || c.Concurrency < 1 || c.Concurrency > 16 {
		return "", errors.New("请检查名称、模型、超时（1–600 秒）与并发（1–16）")
	}
	if c.ID == "" {
		c.ID = fmt.Sprintf("%x", rand.Uint64())
	}
	c.Version = time.Now().UnixNano()
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 96; x++ {
			img.SetRGBA(x, y, color.RGBA{230, 95, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		return "", err
	}
	picture, err := api.NewImage(buf.Bytes())
	if err != nil {
		return "", err
	}
	caps, issues := w.Client.Probe(ctx, c, key, &picture)
	if e := issues["text"]; e != nil {
		return "", fmt.Errorf("鉴权或文字测试失败：%w", e)
	}
	c.Capabilities = caps
	old, _ := w.Models.Get(ctx, c.ID)
	c.KeyRef = ""
	storage := "无密钥"
	if key != "" {
		c.KeyRef = fmt.Sprintf("%s.%d", c.ID, c.Version)
		storage = "系统密钥环"
		if e := w.Secure.Set(ctx, c.KeyRef, key); e != nil {
			if err = w.Session.Set(ctx, c.KeyRef, key); err != nil {
				return "", err
			}
			storage = "仅本次会话，重启需重填密钥"
		}
	}
	if err = w.Models.Save(ctx, c); err != nil {
		return "", err
	}
	if roles == nil {
		if caps.Tools {
			roles = append(roles, jobs.Chat)
		}
		if caps.Vision {
			roles = append(roles, jobs.Vision, jobs.Planner, jobs.Reviewer)
		}
	}
	for _, role := range roles {
		if err = w.Models.SetRole(ctx, role, c.ID, c.Version); err != nil {
			return "", err
		}
	}
	if old.KeyRef != "" {
		_ = w.Session.Delete(ctx, old.KeyRef)
		_ = w.Secure.Delete(ctx, old.KeyRef)
	}
	msg := "鉴权和文字通过 · " + storage + fmt.Sprintf(" · 已分配 %d 个角色", len(roles))
	for _, k := range []string{"vision", "tools", "streaming"} {
		if e := issues[k]; e != nil {
			msg += " · " + k + " 未通过 " + e.Error()
		}
	}
	return msg, nil
}

func (w *Workspace) Refs(photos []cat.Photo) []domain.Ref {
	refs := make([]domain.Ref, 0, len(photos))
	for _, p := range photos {
		refs = append(refs, domain.Ref{ID: p.ID, Revision: p.Revision, Pick: p.Flag, Protect: p.EditStatus == "保护画幅"})
	}
	return refs
}

type Message struct {
	Number                int
	Request               string
	Parent                int64
	Plan                  []agent.Proposal
	ID, Job               int64
	Role, Text, Recipient string
	Scope                 []domain.Ref
}

func (w *Workspace) Messages(ctx context.Context) ([]Message, error) {
	var out []Message
	err := w.DB.Each(ctx, "messages", 120, func(b []byte) error {
		var m Message
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
		out = append(out, m)
		return nil
	})
	return out, err
}
func (w *Workspace) Record(m Message) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if m.ID == 0 {
		m.ID = time.Now().UnixNano()
	}
	if len(m.Scope) > 0 {
		var sequence int
		if err := w.DB.Get("sequence", 1, &sequence); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		m.Number = sequence + 1
		if err := w.DB.Put("sequence", 1, m.Number); err != nil {
			return err
		}
	}
	return w.DB.Put("messages", m.ID, m)
}
func (w *Workspace) Preflight(ctx context.Context, j jobs.Job, dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("请选择交付目录")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", errors.New("交付目录不存在或无法打开，请选择其他目录")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return "", err
	}
	free := int64(st.Bavail) * int64(st.Bsize)
	var required int64
	count, conflicts := 0, 0
	var names []string
	seen := map[string]bool{}
	for _, i := range j.Items {
		if !j.CanPublish(i) {
			continue
		}
		p, err := w.Library.Get(ctx, i.ID)
		if err != nil {
			return "", err
		}
		name := j.Filename(i, p)
		if len(names) < 3 {
			names = append(names, name)
		}
		if _, err = os.Lstat(filepath.Join(dir, name)); seen[name] || !os.IsNotExist(err) {
			conflicts++
		}
		seen[name] = true
		required += i.Bytes
		count++
	}
	if count > len(names) {
		names = append(names, fmt.Sprintf("以及另外 %d 张", count-len(names)))
	}
	sizeLabel := "预计"
	if j.Delivery.MaxEdge > 0 || j.Delivery.JPEGQuality != 0 {
		sizeLabel = "按原尺寸预留"
	}
	summary := fmt.Sprintf("%s %.1f MB   ·   可用 %.1f GB   ·   重名 %d\n%s", sizeLabel, float64(required)/1e6, float64(free)/1e9, conflicts, strings.Join(names, "\n"))
	if (conflicts > 0 && j.ReviewMode == "") || count == 0 || required > free {
		return "", errors.New(summary + "\n请检查空间、名单或选择其他目录")
	}
	return summary, nil
}
