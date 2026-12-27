package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	u "github.com/egoist/mygo/ui"
	"slices"
	"strings"
)

func (a *Desktop) loadSmartAlbums() {
	if a.smartLoaded {
		return
	}
	a.smartLoaded = true
	a.work(func() error {
		albums, err := a.w.Library.ListSmartAlbums(a.ctx)
		if err != nil {
			a.post(func() { a.smartLoaded = false })
			return err
		}
		a.post(func() { a.smartAlbums = albums })
		return nil
	})
}
func (a *Desktop) saveSmartAlbum() {
	q, name := a.query, a.smartName
	a.work(func() error {
		if err := a.w.Library.SaveSmartAlbum(a.ctx, name, q); err != nil {
			return err
		}
		a.post(func() { a.smartLoaded = false; a.loadSmartAlbums(); a.flash("已保存智能相册「" + name + "」") })
		return nil
	})
}
func (a *Desktop) loadExtraHits(kind cat.Evidence, offset int) {
	if a.extraLoading {
		return
	}
	a.extraLoading = true
	gen := a.generation
	q := a.query
	q.Limit = 12
	q.Supplement = kind
	q.Offset = offset
	q.MatchesOnly = false
	a.work(func() error {
		r, err := a.w.Library.Search(a.ctx, q)
		if err != nil {
			a.post(func() { a.extraLoading = false })
			return err
		}
		hits := r.Hits
		for n, h := range hits {
			if h.Evidence != cat.Insufficient {
				continue
			}
			hits[n].Basis = "暂无足够匹配证据"
			if rec, e := a.w.Library.Latest(a.ctx, h.Photo.ID); e == nil {
				hits[n].Basis = supplementReason(rec, append([]string{q.Text}, q.Terms...))
			}
		}
		a.post(func() {
			if a.generation == gen {
				a.extraHits = hits
				a.extraKind = kind
				a.extraOffset = offset
				a.extraGeneration = gen
			}
			a.extraLoading = false
		})
		return nil
	})
}
func (a *Desktop) cameraInfo(c *u.Context, p cat.Photo) {
	if p.ID == 0 {
		return
	}
	if a.infoID != p.ID || a.infoRevision != p.Revision {
		a.infoID = p.ID
		a.infoRevision = p.Revision
		a.info = media.CameraInfo{}
		a.infoStatus = "正在读取摄影信息…"
		a.work(func() error {
			_, err := a.w.Library.Verify(a.ctx, p.ID, p.Revision)
			if err != nil {
				a.post(func() {
					if a.infoID == p.ID && a.infoRevision == p.Revision {
						a.infoStatus = "原片不可用"
					}
				})
				return nil
			}
			info, err := media.ReadCameraInfo(p.Path)
			if err == nil {
				var preview media.Result
				preview, err = a.w.Cache.Load(a.ctx, p.Path, p.Revision, media.Thumbnail, 352, nil)
				if err == nil {
					info.AddHistogram(preview.Image)
				}
			}
			if _, verifyErr := a.w.Library.Verify(a.ctx, p.ID, p.Revision); verifyErr != nil {
				err = verifyErr
			}
			a.post(func() {
				if a.infoID == p.ID && a.infoRevision == p.Revision {
					if err != nil {
						a.infoStatus = "摄影信息或预览不可用"
					} else {
						a.info = info
						a.infoStatus = ""
					}
				}
			})
			return nil
		})
	}
	if a.infoStatus != "" {
		label(c, a.infoStatus)
		return
	}
	i := a.info
	value := func(s string) string {
		if s == "" {
			return "未知"
		}
		return s
	}
	if i.Aperture != "" || i.Shutter != "" || i.ISO != "" || i.FocalLength != "" {
		row(c).Children(func() {
			for _, field := range []struct{ key, text string }{{"光圈", i.Aperture}, {"快门", i.Shutter}, {"ISO", i.ISO}, {"焦距", i.FocalLength}} {
				u.Column(c).Gap(3).Children(func() { label(c, field.key); u.Text(c, value(field.text)).FontSize(12).SingleLine() })
				spacer(c)
			}
		})
	}
	if i.Lens != "" {
		label(c, i.Lens)
	}
	if i.HistogramPixels > 0 {
		var peak uint64
		for _, n := range i.Histogram {
			peak = max(peak, n)
		}
		row(c).Gap(1).Height(44).AlignItems(u.End).Children(func() {
			for _, n := range i.Histogram {
				height := float32(n) * 40 / float32(peak)
				u.Box(c).Grow(1).Height(max(height, 1)).Background(secondary)
			}
		})
		label(c, "亮度直方图 · 本地预览")
	}
}

func (a *Desktop) loadGroups() {
	if a.groupsLoaded {
		return
	}
	a.groupsLoaded = true
	a.groupGeneration++
	gen := a.groupGeneration
	a.work(func() error {
		dates, events, err := a.w.Library.OrganizationGroups(a.ctx)
		if err != nil {
			a.post(func() {
				if a.groupGeneration == gen {
					a.groupsLoaded = false
				}
			})
			return err
		}
		a.post(func() {
			if a.groupGeneration == gen {
				a.dates = dates
				a.events = events
			}
		})
		return nil
	})
}

func supplementReason(r cat.Recognition, terms []string) string {
	text := r.Description + " " + strings.Join(r.Tags, " ")
	for _, term := range terms {
		related := map[string][]string{"夜景": {"路灯", "月亮", "低光", "夜色", "灯光", "蓝调"}, "动物": {"猫", "鸟", "昆虫", "鸭", "狗"}, "水面": {"河", "湖", "溪", "海", "瀑布"}, "人物": {"行人", "人像", "人群"}, "花朵": {"花瓣", "花蕊"}}
		for _, word := range related[term] {
			if strings.Contains(text, word) {
				return "可见「" + word + "」，未确认「" + term + "」"
			}
		}
		if term != "" && (slices.Contains(r.Uncertain, term) || r.Evidence[term] == cat.Insufficient) {
			return "模型无法确认「" + term + "」 · " + short(r.Description, 30)
		}
	}
	return "需核对 · " + short(r.Description, 40)
}
