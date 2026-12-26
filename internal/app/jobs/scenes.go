package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"time"
)

func (s *Service) selectGroup(ctx context.Context, j *Job) error {
	if err := s.prepareScenes(ctx, j); err != nil {
		return err
	}
	if j.LocalOnly {
		for k := range j.Items {
			i := &j.Items[k]
			i.State = Done
			i.Group = fmt.Sprintf("连拍与相似画面 %d", i.Scene)
			i.Rank = "待复核"
			if i.Reason == "" {
				i.Reason = "低分辨率预览未发现明显曝光或纹理异常。"
			}
		}
		j.State = Done
		j.Stage = ""
		return nil
	}
	for _, batch := range sceneBatches(j.Items) {
		group := make([]Item, len(batch))
		var hints strings.Builder
		for n, index := range batch {
			group[n] = j.Items[index]
			if group[n].Reason != "" {
				fmt.Fprintf(&hints, "图%d：%s。", n+1, group[n].Reason)
			}
		}
		j.Stage = fmt.Sprintf("组内比较 · 场景 %d · %d 张", group[0].Scene, len(group))
		b, err := s.ask(ctx, j, Vision, fmt.Sprintf(`将 %d 张照片按叙事和相似帧分组，按附图顺序每张返回一个对象，使用从 1 开始的 id。rank 只能是首选、备选、待复核、未推荐。可无首选，不凑数。说明清晰度、表情、动作、主体突出程度、构图和叙事差异，区分虚化与失焦，看不清时提示放大。格式 [{"id":1,"group":"远景","rank":"备选","reason":"理由"}]。本机初筛只供参考，不得据此直接淘汰：%s。用户要求：%s`, len(group), hints.String(), j.Prompt), group...)
		if err != nil {
			return err
		}
		var data []struct {
			ID                  int
			Group, Rank, Reason string
		}
		if strict(b, &data) != nil || len(data) != len(group) {
			return errors.New("选片结果与名单不符")
		}
		for k, v := range data {
			if v.ID != k+1 || v.Group == "" || v.Reason == "" || (v.Rank != "首选" && v.Rank != "备选" && v.Rank != "待复核" && v.Rank != "未推荐") {
				return errors.New("选片分组或顺序无效")
			}
		}
		for k, v := range data {
			group[k].State = Done
			group[k].Rank = v.Rank
			group[k].Group = v.Group
			group[k].Reason += v.Reason
			j.Items[batch[k]] = group[k]
		}
		if err = s.checkpoint(ctx, j); err != nil {
			return err
		}
	}
	if err := s.reconcileBursts(ctx, j); err != nil {
		return err
	}
	j.State = Done
	j.Stage = ""
	return nil
}

// Group names are local to the scene. Older journals had independent
// 12-frame requests with no scene IDs.
func (j Job) GroupKey(k int) string {
	i := j.Items[k]
	scene := i.Scene
	if scene == 0 {
		scene = -(k/12 + 1)
	}
	return fmt.Sprintf("%d/%s", scene, i.Group)
}

type signature struct {
	at      time.Time
	tiles   [64]int
	warning string
}

func analyze(img image.Image) signature {
	var f signature
	b := img.Bounds()
	var counts [64]int
	dark, bright, detail := 0, 0, 0
	prev := make([]int, b.Dx())
	for y := 0; y < b.Dy(); y++ {
		left := 0
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(x+b.Min.X, y+b.Min.Y).RGBA()
			l := int((r*77 + g*150 + bl*29) >> 16)
			k := y*8/b.Dy()*8 + x*8/b.Dx()
			f.tiles[k] += l
			counts[k]++
			if l <= 8 {
				dark++
			}
			if l >= 247 {
				bright++
			}
			if y > 0 && x > 0 {
				detail += max(l-left, left-l) + max(l-prev[x], prev[x]-l)
			}
			left = l
			prev[x] = l
		}
	}
	for k := range f.tiles {
		f.tiles[k] /= max(1, counts[k])
	}
	n := b.Dx() * b.Dy()
	if detail < 4*n {
		f.warning += "纹理较少，放大核对焦点。"
	}
	if dark*3 > n {
		f.warning += "暗部占比较高。"
	}
	if bright*3 > n {
		f.warning += "亮部占比较高。"
	}
	return f
}
func near(a, b signature) bool {
	var diff int
	for k, v := range a.tiles {
		delta := v - b.tiles[k]
		diff += max(delta, -delta)
	}
	if !a.at.IsZero() && !b.at.IsZero() {
		dt := a.at.Sub(b.at).Abs()
		if dt > 2*time.Minute {
			return false
		}
		if dt <= 3*time.Second {
			return diff <= 64*48
		}
	}
	return diff <= 64*19
}

func assignScenes(features []signature) []int {
	order := make([]int, len(features))
	for k := range order {
		order[k] = k
	}
	slices.SortStableFunc(order, func(i, j int) int { return features[i].at.Compare(features[j].at) })
	ids := make([]int, len(features))
	next := 0
	for pos, k := range order {
		for prev := pos - 1; prev >= max(0, pos-48); prev-- {
			other := order[prev]
			if near(features[k], features[other]) {
				ids[k] = ids[other]
				break
			}
		}
		if ids[k] == 0 {
			next++
			ids[k] = next
		}
	}
	return ids
}

func (s *Service) prepareScenes(ctx context.Context, j *Job) error {
	features := make([]signature, len(j.Items))
	indices := make([]int, 0, len(j.Items))
	for k, i := range j.Items {
		if i.State == Done || i.Scene != 0 {
			continue
		}
		p, err := s.Library.Verify(ctx, i.ID, i.Revision)
		if err != nil {
			return err
		}
		data, err := s.Library.VerifiedUploadJPEG(ctx, i.ID, i.Revision, 192)
		if err != nil {
			return err
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return err
		}
		f := analyze(img)
		f.at = p.TakenAt
		features[len(indices)] = f
		indices = append(indices, k)
		if len(indices)%20 == 0 {
			j.Stage = fmt.Sprintf("本地初筛 · %d / %d", len(indices), len(j.Items))
			if err := s.checkpoint(ctx, j); err != nil {
				return err
			}
		}
	}
	if len(indices) == 0 {
		return nil
	}
	for n, id := range assignScenes(features[:len(indices)]) {
		i := &j.Items[indices[n]]
		i.Scene = id
		i.Reason = features[n].warning
	}
	return s.checkpoint(ctx, j)
}

// A large burst can span several model requests. Keep the immutable input
// order in the journal, including when resuming a partially completed burst.
func sceneBatches(items []Item) [][]int {
	var groups [][]int
	active := map[int]int{}
	for k, i := range items {
		if i.State == Done {
			continue
		}
		pos, ok := active[i.Scene]
		if !ok || len(groups[pos]) >= 12 {
			pos = len(groups)
			active[i.Scene] = pos
			groups = append(groups, nil)
		}
		groups[pos] = append(groups[pos], k)
	}
	return groups
}

// Compare first choices from different windows of one large scene. Each
// round retires at least one contender, so resuming from the saved ranks
// requires neither a second scope nor a replay of completed comparisons.
func (s *Service) reconcileBursts(ctx context.Context, j *Job) error {
	sizes := map[int]int{}
	for _, i := range j.Items {
		sizes[i.Scene]++
	}
	byGroup := map[string][]int{}
	var order []string
	for k, i := range j.Items {
		if i.Scene <= 0 || sizes[i.Scene] <= 12 || i.Rank != "首选" {
			continue
		}
		key := j.GroupKey(k)
		if _, ok := byGroup[key]; !ok {
			order = append(order, key)
		}
		byGroup[key] = append(byGroup[key], k)
	}
	for _, key := range order {
		indices := byGroup[key]
		for len(indices) > 1 {
			batch := indices[:min(12, len(indices))]
			contenders := make([]Item, len(batch))
			for n, k := range batch {
				contenders[n] = j.Items[k]
			}
			j.Stage = fmt.Sprintf("连拍复选 · 场景 %d", contenders[0].Scene)
			b, err := s.ask(ctx, j, Vision, fmt.Sprintf(`同场景的 %d 张分段首选，请按表情、动作、清晰度和构图比较。仅返回 {"best":1,"reason":"理由"}，按附图顺序从 1 开始，全不合适可返回 0。用户要求：%s`, len(batch), j.Prompt), contenders...)
			if err != nil {
				return err
			}
			var result struct {
				Best   *int
				Reason string
			}
			if strict(b, &result) != nil || result.Best == nil || *result.Best < 0 || *result.Best > len(batch) || strings.TrimSpace(result.Reason) == "" {
				return errors.New("连拍复选结果无效")
			}
			for n, k := range batch {
				j.Items[k].Reason = contenders[n].Reason + " · 连拍复选：" + result.Reason
				if n+1 != *result.Best {
					j.Items[k].Rank = "备选"
				}
			}
			indices = indices[len(batch):]
			if *result.Best > 0 {
				indices = append([]int{batch[*result.Best-1]}, indices...)
			}
			if err := s.checkpoint(ctx, j); err != nil {
				return err
			}
		}
	}
	return nil
}
