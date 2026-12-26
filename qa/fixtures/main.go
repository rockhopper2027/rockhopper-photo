// Command fixtures materializes the attributed photography study locally.
// It downloads only when -download is explicitly passed. No model requests.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"autophoto/internal/adapters/media"
	rt "autophoto/internal/adapters/rawtherapee"
)

type Asset struct {
	File, Title, Author, Handle, Source, License, Raw, Model, SHA256 string
}

func main() {
	allow := flag.Bool("download", false, "fetch missing photographs from their authors' published attachments")
	local := flag.String("from", "", "existing approved fixture folder")
	flag.Parse()
	if e := materialize(*local, *allow); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func materialize(local string, allow bool) error {
	var assets []Asset
	input, e := os.ReadFile("qa/fixtures/sources.json")
	if e != nil {
		return e
	}
	if e = json.Unmarshal(input, &assets); e != nil {
		return e
	}
	if len(assets) != 24 {
		return errors.New("incomplete manifest")
	}
	if e = os.MkdirAll("docs/samples", 0755); e != nil {
		return e
	}
	if e = os.MkdirAll("dist/Color24", 0755); e != nil {
		return e
	}
	var credits, checks strings.Builder
	credits.WriteString("# Color 24 · 摄影样片与许可\n\n以下原作由各自的摄影师在 [PIXLS.US Play Raw](https://discuss.pixls.us/c/processing/playraw/30) 发表。每一份作品均按 [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) 提供。ARW 原始字节保持不变，只重命名文件。预览取自内嵌 JPEG，按方向、色彩配置转换并缩小、去除元数据。本项目生成的这些预览和相应的调整版沿用相同许可。\n\n")
	authors := map[string]bool{}
	sums := map[string]bool{}
	for _, a := range assets {
		if filepath.Base(a.File) != a.File || !strings.HasSuffix(a.File, ".ARW") || a.License != "https://creativecommons.org/licenses/by-sa/4.0/" || a.Handle == "" || authors[a.Handle] || sums[a.SHA256] {
			return errors.New("invalid or duplicate asset")
		}
		authors[a.Handle] = true
		sums[a.SHA256] = true
		dst := filepath.Join("dist/Color24", a.File)
		if _, e := os.Lstat(dst); os.IsNotExist(e) {
			if e = stage(a, dst, local, allow); e != nil {
				return e
			}
		}
		sum, e := rt.Hash(dst)
		if e != nil || sum != a.SHA256 {
			return fmt.Errorf("%s: original hash mismatch", a.File)
		}
		preview, e := media.UploadJPEG(context.Background(), dst, 720)
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join("docs/samples", strings.TrimSuffix(a.File, ".ARW")+".jpg"), preview, 0644); e != nil {
			return e
		}
		fmt.Fprintf(&credits, "- %s · [%s](%s) · %s (@%s) · %s · [CC BY-SA 4.0](%s)\n", a.File, a.Title, a.Source, a.Author, a.Handle, a.Model, a.License)
		fmt.Fprintf(&checks, "%s  %s\n", sum, a.File)
	}
	if e = os.WriteFile("dist/Color24/ATTRIBUTION.md", []byte(credits.String()), 0644); e != nil {
		return e
	}
	if e = os.WriteFile("docs/samples/ATTRIBUTION.md", []byte(credits.String()), 0644); e != nil {
		return e
	}
	return os.WriteFile("dist/Color24/SHA256SUMS", []byte(checks.String()), 0644)
}
func stage(a Asset, dst, local string, allow bool) error {
	var in io.ReadCloser
	if local != "" {
		f, e := os.Open(filepath.Join(local, a.File))
		if e != nil {
			return e
		}
		in = f
	} else if allow {
		u, e := url.Parse(a.Raw)
		if e != nil || u.Scheme != "https" || u.Host != "discuss.pixls.us" || !strings.HasPrefix(u.Path, "/uploads/short-url/") {
			return errors.New("unexpected attachment URL")
		}
		client := &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 4 || r.URL.Scheme != "https" {
				return errors.New("invalid redirect")
			}
			return nil
		}}
		resp, e := client.Get(a.Raw)
		if e != nil {
			return e
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return errors.New(resp.Status)
		}
		in = resp.Body
	} else {
		return fmt.Errorf("missing %s; provide -from or -download", a.File)
	}
	defer in.Close()
	f, e := os.CreateTemp(filepath.Dir(dst), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	digest := sha256.New()
	_, e = io.Copy(io.MultiWriter(f, digest), io.LimitReader(in, 145000000))
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	if fmt.Sprintf("%x", digest.Sum(nil)) != a.SHA256 {
		return errors.New("attachment verification failed")
	}
	return os.Link(f.Name(), dst)
}
