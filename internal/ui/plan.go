package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"autophoto/internal/app/agent"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
)

type planStep struct {
	request string
	parent  int64
	refs    []domain.Ref
	prompt  string
	open    jobs.Job
}

func editProposal(n string) bool {
	return n == "create_edit_plan" || n == "render_preview" || n == "render_photos"
}

// Resolve each proposal against the original turn, never the grid that happens
// to be visible. Selecting an already-dispatched step opens its exact version.
func (a *Desktop) resolveStep(p agent.Proposal, index int) (planStep, error) {
	step := planStep{request: fmt.Sprintf("%d/%d", a.planID, index), refs: slices.Clone(a.proposed), prompt: p.Instruction, parent: a.planParent}
	if index < 0 || index >= len(a.proposals) || a.proposals[index].Name != p.Name || a.proposals[index].Instruction != p.Instruction {
		return step, errors.New("计划已变化，请重新打开")
	}
	requests := map[string]jobs.Job{}
	for _, j := range a.jobs {
		if j.Request == step.request {
			step.open = j
			return step, nil
		}
		if j.Request != "" {
			requests[j.Request] = j
		}
	}
	var candidate jobs.Job
	for k, prior := range a.proposals[:index] {
		previous := requests[fmt.Sprintf("%d/%d", a.planID, k)]
		switch prior.Name {
		case "inspect_photos", "classify_photos", "select_photos":
			if previous.ID == 0 || previous.State != jobs.Done {
				return step, fmt.Errorf("请先完成第 %d 步「%s」并确认结果", k+1, actionName(prior.Name))
			}
			if prior.Name == "select_photos" {
				sheet := a.choices(previous.ID)
				step.refs = sheet.Final(previous)
				step.parent = previous.ID
				step.prompt = sheet.Prompt(step.prompt)
			}
		case "create_edit_plan", "render_preview", "render_photos":
			if previous.ID == 0 {
				return step, fmt.Errorf("请先打开第 %d 步的修图方案", k+1)
			}
			candidate = previous
		}
	}
	if len(step.refs) == 0 {
		return step, errors.New("当前没有入选照片，请先核对范围或在选片中标为必选")
	}
	// The edit job owns preview, final render and review. Never silently
	// replace it with a newer job that happens to have a similar list.
	if p.Name == "review_photos" || p.Name == "export_photos" || editProposal(p.Name) && candidate.ID != 0 {
		if candidate.ID != 0 {
			step.open = candidate
			return step, nil
		}
		for _, j := range a.jobs {
			if j.ID == step.parent && j.Kind == jobs.Edit && slices.Equal(refIDs(j.Refs()), refIDs(step.refs)) {
				step.open = j
				return step, nil
			}
		}
		for _, j := range a.jobs {
			if j.Kind != jobs.Edit || j.State == jobs.Canceled || !slices.Equal(refIDs(j.Refs()), refIDs(step.refs)) {
				continue
			}
			if step.open.ID != 0 {
				return step, errors.New("此名单有多个版本，请在创作空间选择要复审或交付的版本")
			}
			step.open = j
		}
		if step.open.ID == 0 {
			return step, errors.New("请先创建并采用修图版本")
		}
		return step, nil
	}
	if editProposal(p.Name) {
		for _, j := range a.jobs {
			if j.ID != step.parent || j.Kind != jobs.Select {
				continue
			}
			sheet := a.choices(j.ID)
			// A direct chat edit from a culling task may narrow the picks but
			// cannot silently include the rejected alternatives.
			selected := sheet.Final(j)
			allowed := map[int64]bool{}
			for _, r := range step.refs {
				allowed[r.ID] = true
			}
			step.refs = slices.DeleteFunc(selected, func(r domain.Ref) bool { return !allowed[r.ID] })
			if len(step.refs) == 0 {
				return step, errors.New("范围内没有已选首选，请在选片中确认名单")
			}
			if sheet.Requirements != "" && !strings.Contains(step.prompt, sheet.Requirements) {
				step.prompt = sheet.Prompt(step.prompt)
			}
			break
		}
	}
	for k := range step.refs {
		step.refs[k].Protect = step.refs[k].Protect || domain.Protected(a.planText)
	}
	return step, nil
}
