package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/domain"
)

type ReviewMode string

const (
	ReviewAI     ReviewMode = "ai"
	ReviewManual ReviewMode = "manual"
)

type VersionRef struct {
	JobID, PhotoID int64
	SHA256         string
	Attempt        int
}

type EditOptions struct {
	Parent         int64
	Request        string
	Trials         int
	ReviewMode     ReviewMode
	Style          string
	Preservation   string
	FromVersion    *VersionRef
	Representative *VersionRef
	Delivery       rt.DeliveryOptions
}

type Version struct {
	Ref            VersionRef
	Revision       string
	Baseline       rt.Candidate
	Output         rt.Candidate
	Plan           rt.Plan
	Number         int
	State          string
	Style          string
	FromVersion    *VersionRef
	Review         string
	Receipt        rt.Receipt
	Adopted        bool
	FrameProtected bool
}

func (s *Service) CreateEdit(ctx context.Context, prompt string, refs []domain.Ref, options EditOptions) (Job, error) {
	if options.FromVersion != nil {
		if options.Parent != 0 && options.Parent != options.FromVersion.JobID {
			return Job{}, errors.New("所选版本与修订来源不符")
		}
		options.Parent = options.FromVersion.JobID
	}
	return s.createOnce(ctx, Edit, prompt, refs, options.Parent, options.Trials, options.Request, &options)
}

func (j Job) workID() int64 {
	if j.WorkID != 0 {
		return j.WorkID
	}
	return j.ID
}

func (s *Service) inheritedWorkID(j Job) int64 {
	seen := map[int64]bool{}
	for j.WorkID == 0 && j.Parent != 0 && !seen[j.Parent] {
		seen[j.ID] = true
		parent, err := s.Get(j.Parent)
		if err != nil || parent.Kind != Edit || parent.DeliveryOnly {
			break
		}
		j = parent
	}
	return j.workID()
}

func (j Job) explicitEdits() bool { return j.ReviewMode != "" }

func (s *Service) configureEdit(ctx context.Context, j *Job, refs []domain.Ref, options *EditOptions) error {
	j.WorkID = j.ID
	j.ReviewMode = options.ReviewMode
	if j.ReviewMode == "" {
		j.ReviewMode = ReviewAI
	}
	if j.ReviewMode != ReviewAI && j.ReviewMode != ReviewManual {
		return errors.New("未知复审方式")
	}
	j.Style = strings.TrimSpace(options.Style)
	j.Preservation = strings.TrimSpace(options.Preservation)
	j.Delivery = options.Delivery
	if err := j.Delivery.Validate(); err != nil {
		return err
	}
	if j.Style == "" {
		j.Style = strings.TrimSpace(j.Delivery.Style)
	}
	if len(j.Style) > 128 || len(j.Preservation) > 2048 {
		return errors.New("请缩短风格名称或保留要求")
	}
	if options.FromVersion != nil {
		if len(refs) != 1 || options.FromVersion.PhotoID != refs[0].ID {
			return errors.New("修订范围必须与所选版本的照片一致")
		}
		v, err := s.version(*options.FromVersion)
		if err != nil {
			return err
		}
		if v.Revision != refs[0].Revision {
			return errors.New("所选版本的原片修订已变化")
		}
		if err := checkOutput(v); err != nil {
			return err
		}
		options.FromVersion = &v.Ref
	}
	if options.Representative != nil {
		v, err := s.version(*options.Representative)
		if err != nil {
			return err
		}
		if !v.Adopted {
			return errors.New("请先采用代表图版本")
		}
		if _, err := s.Library.Verify(ctx, v.Ref.PhotoID, v.Revision); err != nil {
			return errors.New("代表图原片已变化，请重新选择")
		}
		if err := checkOutput(v); err != nil {
			return err
		}
		j.Representative = &v.Ref
		if j.Style == "" {
			j.Style = v.Style
		}
	}
	return nil
}

func (j Job) version(i Item) Version {
	adopted := i.AdoptedSHA256 != "" && i.AdoptedSHA256 == i.Output.SHA256
	if !j.explicitEdits() {
		adopted = i.State == Delivered || j.Approved && i.State == Trial
	}
	return Version{
		Ref:      VersionRef{JobID: j.ID, PhotoID: i.ID, SHA256: i.Output.SHA256, Attempt: len(i.PriorVersions) + 1},
		Revision: i.Revision, Baseline: i.Baseline, Output: i.Output, Plan: i.Plan,
		Number: i.VersionNumber, State: i.State, Style: j.Style, FromVersion: i.FromVersion,
		Review: i.Review, Receipt: i.Receipt, Adopted: adopted, FrameProtected: i.Protect,
	}
}

func (s *Service) version(ref VersionRef) (Version, error) {
	if ref.JobID == 0 || ref.PhotoID == 0 || ref.SHA256 == "" {
		return Version{}, errors.New("版本标识不完整")
	}
	j, err := s.Get(ref.JobID)
	if err != nil {
		return Version{}, err
	}
	if j.Kind == Edit && !j.DeliveryOnly {
		for _, i := range j.Items {
			if i.ID != ref.PhotoID {
				continue
			}
			current := j.version(i)
			if current.Ref.SHA256 == ref.SHA256 && (ref.Attempt == 0 || current.Ref.Attempt == ref.Attempt) && i.Plan.Intent != "" {
				return current, nil
			}
			for _, v := range i.PriorVersions {
				if v.Ref.SHA256 == ref.SHA256 && (ref.Attempt == 0 || v.Ref.Attempt == ref.Attempt) {
					return v, nil
				}
			}
		}
	}
	return Version{}, errors.New("未找到所选成片版本")
}

func (s *Service) Versions(ctx context.Context, photoID int64, revision string) ([]Version, error) {
	jobs, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(jobs, func(a, b Job) int { return a.Created.Compare(b.Created) })
	var versions []Version
	var referenceNumber int
	for _, j := range jobs {
		if j.Kind != Edit || j.DeliveryOnly {
			continue
		}
		for _, i := range j.Items {
			if i.ID != photoID || i.Revision != revision {
				continue
			}
			referenceNumber = max(referenceNumber+1, i.VersionNumber)
			for _, v := range i.PriorVersions {
				v.Number = referenceNumber
				versions = append(versions, v)
			}
			if i.Output.SHA256 != "" && i.Plan.Intent != "" {
				v := j.version(i)
				v.Number = referenceNumber
				versions = append(versions, v)
			}
		}
	}
	slices.Reverse(versions)
	return versions, nil
}

func nextVersionNumber(jobs []Job, ref domain.Ref) int {
	number, maximum := 0, 0
	for _, j := range jobs {
		if j.Kind != Edit || j.DeliveryOnly {
			continue
		}
		for _, i := range j.Items {
			if i.ID == ref.ID && i.Revision == ref.Revision {
				number++
				maximum = max(maximum, i.VersionNumber)
				break
			}
		}
	}
	return max(number, maximum) + 1
}

func checkVersion(v Version) error {
	if err := checkBaseline(v.Baseline, rt.Protection{
		Width: v.Baseline.Width, Height: v.Baseline.Height, LockFrame: true, ExactDimensions: true,
	}); err != nil {
		return err
	}
	return checkOutput(v)
}

func checkOutput(v Version) error {
	if v.Plan.Intent == "" {
		return errors.New("成片缺少已验证计划")
	}
	protection := rt.Protection{Width: v.Baseline.Width, Height: v.Baseline.Height, LockFrame: v.FrameProtected, ExactDimensions: true}
	product, err := rt.Check(v.Output.Path, v.Plan, protection)
	if err != nil {
		return err
	}
	if product.SHA256 != v.Output.SHA256 || product.Width != v.Output.Width || product.Height != v.Output.Height {
		return errors.New("成片已变化，请重新生成或选择版本")
	}
	return nil
}

func (s *Service) acceptVersion(ctx context.Context, j *Job, action string, index int) error {
	if index < 0 || index >= len(j.Items) || j.Kind != Edit || j.Exporting ||
		(j.State != Manual && j.State != Ready && j.State != Trial) {
		return errors.New("任务状态已变化，请刷新后重试")
	}
	i := &j.Items[index]
	switch action {
	case "接受复核":
		if i.State != Manual && i.State != Trial {
			return errors.New("此版本无需人工复核")
		}
	case "采用版本":
		if i.State != Reviewed && i.State != Trial {
			return errors.New("请先完成此版本的复核")
		}
		if (j.ReviewMode == ReviewManual || j.Preservation != "") && i.ConfirmedSHA256 != i.Output.SHA256 {
			return errors.New("请先确认此版本的人工复核与保留要求")
		}
	default:
		return fmt.Errorf("未知版本操作 %q", action)
	}
	if err := checkVersion(j.version(*i)); err != nil {
		return err
	}
	if _, err := s.Library.Verify(ctx, i.ID, i.Revision); err != nil {
		return err
	}
	if action == "采用版本" {
		i.AdoptedSHA256 = i.Output.SHA256
	} else {
		if i.ConfirmedSHA256 != i.Output.SHA256 {
			if i.Review != "" {
				i.Review += " · "
			}
			i.Review += "用户确认"
		}
		i.ConfirmedSHA256 = i.Output.SHA256
		if i.State == Manual {
			i.State = Reviewed
		}
		if j.State == Manual && !slices.ContainsFunc(j.Items, func(item Item) bool { return item.State == Manual }) {
			j.State = Ready
		}
	}
	return s.save(j)
}
