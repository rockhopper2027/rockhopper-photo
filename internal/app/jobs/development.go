package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	rt "autophoto/internal/adapters/rawtherapee"
)

func neutralPlan() rt.Plan {
	return rt.Plan{Intent: "本地基准显影"}
}

func checkBaseline(candidate rt.Candidate, protection rt.Protection) error {
	protection.LockFrame = true
	verified, err := rt.Check(candidate.Path, neutralPlan(), protection)
	if err != nil {
		return err
	}
	if verified.SHA256 != candidate.SHA256 || verified.Width != candidate.Width || verified.Height != candidate.Height {
		return errors.New("本地基准已变化，请重新创建版本")
	}
	return nil
}

func (s *Service) reusableBaseline(ctx context.Context, j Job, i Item, protection rt.Protection) (rt.Candidate, bool) {
	seen := map[int64]bool{}
	for parent := j.Parent; parent != 0 && !seen[parent] && ctx.Err() == nil; {
		seen[parent] = true
		old, err := s.Get(parent)
		if err != nil {
			break
		}
		parent = old.Parent
		if old.EngineVersion != j.EngineVersion || old.EngineDigest != j.EngineDigest ||
			old.ProfileVersion != j.ProfileVersion || j.EngineDigest == "" {
			continue
		}
		for _, oldItem := range old.Items {
			candidate := oldItem.Baseline
			if oldItem.ID == i.ID && oldItem.Revision == i.Revision && candidate.EngineVersion == j.EngineVersion &&
				candidate.ProfileVersion == j.ProfileVersion && checkBaseline(candidate, protection) == nil {
				return candidate, true
			}
		}
	}
	return rt.Candidate{}, false
}

// GroupReference chooses the same distinct comparison photo for manual and AI review.
func (j *Job) GroupReference(photoID int64) (VersionRef, bool) {
	if j.Representative != nil && j.Representative.PhotoID != photoID {
		return *j.Representative, true
	}
	for _, ref := range j.StyleVersions {
		if ref.PhotoID != photoID {
			return ref, true
		}
	}
	return VersionRef{}, false
}

func (s *Service) groupReference(j *Job, photoID int64) (*Version, error) {
	ref, ok := j.GroupReference(photoID)
	if !ok {
		return nil, nil
	}
	v, err := s.version(ref)
	if err != nil {
		return nil, err
	}
	if !v.Adopted {
		return nil, errors.New("代表图版本未采用")
	}
	return &v, nil
}

func (s *Service) planReference(j *Job, i *Item) (string, error) {
	var reference strings.Builder
	writePlan := func(prefix string, plan rt.Plan) {
		data, _ := json.Marshal(plan)
		reference.WriteString(prefix)
		reference.Write(data)
		reference.WriteByte('\n')
	}
	if i.FromVersion != nil {
		v, err := s.version(*i.FromVersion)
		if err != nil {
			return "", err
		}
		writePlan("第二张为本次修订所选版本。以其参数为起点，对照当前要求更新：", v.Plan)
	} else if !j.explicitEdits() && j.Parent != 0 {
		if old, err := s.Get(j.Parent); err == nil {
			for _, x := range old.Items {
				if x.ID == i.ID && x.Revision == i.Revision && x.Plan.Intent != "" {
					writePlan("上版参数：", x.Plan)
					break
				}
			}
		}
	}
	if j.Representative != nil {
		v, err := s.version(*j.Representative)
		if err != nil {
			return "", err
		}
		writePlan("已采用的组照代表图风格。仅参考色调、色彩关系和反差，逐张适配曝光及白平衡，不沿用取景和镜头调整：", stylePlan(v.Plan))
	}
	if j.Approved {
		for _, plan := range j.ApprovedPlans {
			writePlan("已采用的组照试色方向，逐张适配曝光与白平衡：", stylePlan(plan))
		}
	}
	if j.Style != "" {
		reference.WriteString("采用的风格方向：" + j.Style + "\n")
	}
	return reference.String(), nil
}

func stylePlan(plan rt.Plan) rt.Plan {
	plan.Crop = nil
	plan.Straighten = 0
	plan.LensCorrection = false
	return plan
}

var legacyPlanFields = map[string]bool{
	"intent": true, "exposure": true, "contrast": true, "saturation": true,
	"highlights": true, "shadows": true, "temperature": true, "crop": true,
}

func editPlanSchema(profile string) json.RawMessage {
	schema := rt.PlanSchema()
	if profile != rt.LegacyProfileVersion {
		return schema
	}
	var spec struct {
		Type                 string                     `json:"type"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Required             []string                   `json:"required"`
		Properties           map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema, &spec); err != nil {
		return schema
	}
	for name := range spec.Properties {
		if !legacyPlanFields[name] {
			delete(spec.Properties, name)
		}
	}
	encoded, _ := json.Marshal(spec)
	return encoded
}

func decodeEditPlan(data []byte, protection rt.Protection, profile string) (rt.Plan, error) {
	if profile == rt.LegacyProfileVersion {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return rt.Plan{}, err
		}
		for name := range fields {
			if !legacyPlanFields[name] {
				return rt.Plan{}, errors.New("恢复旧任务只支持第一代显影参数")
			}
		}
	}
	return rt.DecodePlan(data, protection)
}

func finishReview(j *Job, i *Item, pass bool) {
	if !pass {
		i.State = Manual
		return
	}
	i.State = Reviewed
	if j.explicitEdits() && j.Approved {
		i.AdoptedSHA256 = i.Output.SHA256
	}
}
