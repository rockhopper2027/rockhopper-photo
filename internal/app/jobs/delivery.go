package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	cat "autophoto/internal/adapters/catalog"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/domain"
)

// CanPublish reports whether this exact candidate was reviewed and selected for delivery.
func (j Job) CanPublish(i Item) bool {
	if i.State != Reviewed {
		return false
	}
	if !j.explicitEdits() {
		return true
	}
	return i.Output.SHA256 != "" && i.AdoptedSHA256 == i.Output.SHA256 &&
		(j.ReviewMode != ReviewManual && j.Preservation == "" || i.ConfirmedSHA256 == i.Output.SHA256)
}

func (j Job) deliveryStyle(item Item) string {
	if item.DeliveryStyle != "" {
		return item.DeliveryStyle
	}
	if j.Style != "" {
		return j.Style
	}
	return j.Delivery.Style
}

// Assemble freezes a delivery of adopted, reviewed versions across edit jobs.
func (s *Service) Assemble(ctx context.Context, refs []VersionRef, delivery rt.DeliveryOptions) (Job, error) {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	if len(refs) == 0 || len(refs) > 10000 {
		return Job{}, errors.New("请选择 1–10000 张已采用作品")
	}
	if err := delivery.Validate(); err != nil {
		return Job{}, err
	}
	now := time.Now()
	job := Job{
		ID: now.UnixNano(), Created: now, Kind: Edit, State: Ready, Prompt: "汇集已采用版本",
		Session: "工作区", ReviewMode: ReviewAI, WorkID: now.UnixNano(), Delivery: delivery, DeliveryOnly: true,
	}
	seen := make(map[int64]bool, len(refs))
	for _, ref := range refs {
		if seen[ref.PhotoID] {
			return Job{}, errors.New("同一照片只能交付一个版本")
		}
		seen[ref.PhotoID] = true
		v, err := s.version(ref)
		if err != nil {
			return Job{}, err
		}
		if !v.Adopted || v.State != Reviewed && v.State != Delivered {
			return Job{}, errors.New("请先复核并采用所选版本")
		}
		if _, err := s.Library.Verify(ctx, ref.PhotoID, v.Revision); err != nil {
			return Job{}, err
		}
		if err := checkOutput(v); err != nil {
			return Job{}, err
		}
		info, err := os.Stat(v.Output.Path)
		if err != nil {
			return Job{}, err
		}
		if v.Number == 0 {
			history, err := s.Versions(ctx, ref.PhotoID, v.Revision)
			if err != nil {
				return Job{}, err
			}
			for _, version := range history {
				if version.Ref == v.Ref {
					v.Number = version.Number
					break
				}
			}
		}
		job.Items = append(job.Items, Item{
			Ref:   domain.Ref{ID: ref.PhotoID, Revision: v.Revision, Protect: v.FrameProtected},
			State: Reviewed, Baseline: v.Baseline, Output: v.Output, Plan: v.Plan, Review: v.Review,
			Bytes: info.Size(), FromVersion: &v.Ref, VersionNumber: v.Number, DeliveryStyle: v.Style,
			AdoptedSHA256: v.Output.SHA256,
		})
	}
	return job, s.save(&job)
}

func (s *Service) publishAdopted(ctx context.Context, j *Job, i *Item, p cat.Photo) error {
	if !j.CanPublish(*i) {
		return errors.New("待交付版本未经确认采用")
	}
	if err := checkOutput(j.version(*i)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := j.Filename(*i, p)
	if i.Intent != nil {
		r, err := rt.Publish(*i.Intent)
		if err == nil {
			return s.commitReceipt(ctx, i, r)
		}
		if !errors.Is(err, rt.ErrConflict) {
			return err
		}
	}
	for serial := 1; serial <= 1000; serial++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := filepath.Join(j.Destination, deliveryFilename(name, serial))
		if i.Intent != nil && i.Target == target {
			continue
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				continue
			}
			return err
		}
		if i.Intent == nil {
			i.Target = target
			if err := s.checkpoint(ctx, j); err != nil {
				return err
			}
			opts := j.Delivery
			opts.Style = j.deliveryStyle(*i)
			opts.Version = max(1, i.VersionNumber)
			intent, err := rt.PrepareDelivery(ctx, i.Output, target, opts)
			if errors.Is(err, rt.ErrConflict) {
				continue
			}
			if err != nil {
				return err
			}
			i.Intent = &intent
		} else {
			// The staging inode and its digest are unchanged when a competing
			// writer wins the target name. Only the new target is persisted.
			i.Intent.Target = filepath.Join(filepath.Dir(i.Intent.Target), filepath.Base(target))
			i.Target = target
		}
		if err := s.checkpoint(ctx, j); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		r, err := rt.Publish(*i.Intent)
		if err == nil {
			return s.commitReceipt(ctx, i, r)
		}
		if !errors.Is(err, rt.ErrConflict) {
			return err
		}
	}
	return errors.New("交付目录已有太多同名文件")
}

func deliveryFilename(name string, serial int) string {
	if serial == 1 {
		return name
	}
	ext := filepath.Ext(name)
	suffix := fmt.Sprintf("-%d%s", serial, ext)
	base := strings.TrimSuffix(name, ext)
	for len(base)+len(suffix) > 255 {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	return base + suffix
}
