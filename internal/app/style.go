package app

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"math"
	"slices"
	"strings"

	"autophoto/internal/domain"
)

var Styles = []string{"自然还原", "清透通透", "电影氛围", "人像柔和", "风光层次", "胶片质感"}
var Strengths = []string{"轻微", "标准", "鲜明"}
var DeliveryPresets = []string{"原尺寸", "分享 2560", "预览 1280"}

type StyleProfile struct {
	Style, Strength, Notes, Delivery string
	Learn                            bool
	Votes                            map[string]Vote
}
type Vote struct {
	Style   string
	Adopted bool
}

func (p StyleProfile) Feedback(digest, style string, adopted bool) StyleProfile {
	if !p.Learn || digest == "" || !slices.Contains(Styles, style) {
		return p
	}
	votes := make(map[string]Vote, len(p.Votes)+1)
	for k, v := range p.Votes {
		votes[k] = v
	}
	votes[digest] = Vote{style, adopted}
	p.Votes = votes
	return p
}
func (p StyleProfile) Summary() string {
	var parts []string
	for _, style := range Styles {
		yes, no := 0, 0
		for _, v := range p.Votes {
			if v.Style == style {
				if v.Adopted {
					yes++
				} else {
					no++
				}
			}
		}
		if yes+no > 0 {
			parts = append(parts, fmt.Sprintf("%s采用%d次、拒绝%d次", style, yes, no))
		}
	}
	return strings.Join(parts, "，")
}
func (p StyleProfile) Instruction(input, reference string) string {
	var parts []string
	if p.Notes != "" {
		parts = append(parts, "个人偏好："+p.Notes)
	}
	if p.Learn && len(p.Votes) > 0 {
		parts = append(parts, "以往反馈（仅供参考）："+p.Summary())
	}
	if p.Style != "" {
		parts = append(parts, "风格方向："+p.Style+"，调整强度："+p.Strength+"，依场景适配，避免生硬滤镜")
	}
	if reference != "" {
		parts = append(parts, "参考片的本地色彩统计："+reference+"。借鉴明暗分布和冷暖关系，按当前主体与光线调整")
	}
	parts = append(parts, "本次要求优先，始终遵守保护要求："+input)
	return strings.Join(parts, "。")
}

// Only these aggregate tone statistics enter the planning prompt. No source
// path, camera data, original pixels or reference preview leave this method.
func (w *Workspace) ReferenceStyle(ctx context.Context, ref domain.Ref) (string, error) {
	b, err := w.Library.VerifiedUploadJPEG(ctx, ref.ID, ref.Revision, 384)
	if err != nil {
		return "", err
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	var bins [3][4]int64
	var gray [256]int
	var sat float64
	rect := img.Bounds()
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			l := int((r*77 + g*150 + b*29) >> 16)
			gray[l]++
			sat += float64(max(r, g, b)-min(r, g, b)) / float64(max(1, r, g, b))
			bin := &bins[l*3/256]
			bin[0] += int64(r >> 8)
			bin[1] += int64(g >> 8)
			bin[2] += int64(b >> 8)
			bin[3]++
		}
	}
	n := rect.Dx() * rect.Dy()
	percentile := func(p int) int {
		sum := 0
		for k, count := range gray {
			sum += count
			if sum*100 >= p*n {
				return k
			}
		}
		return 255
	}
	result := fmt.Sprintf("亮度P10/P50/P90为%d/%d/%d，平均饱和度%.0f%%", percentile(10), percentile(50), percentile(90), math.Round(sat*100/float64(n)))
	for k, bin := range bins {
		if count := bin[3]; count > 0 {
			result += fmt.Sprintf("，%s均值RGB(%d,%d,%d)", []string{"暗部", "中间调", "高光"}[k], bin[0]/count, bin[1]/count, bin[2]/count)
		}
	}
	return result, nil
}
