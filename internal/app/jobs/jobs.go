// Package jobs coordinates immutable request scopes and durable per-image checkpoints.
// Each step commits before another external side effect can begin.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/domain"
)

const (
	Inspect     = "识别"
	Select      = "选片"
	LocalSelect = "本地初筛"
	Edit        = "修图"
	Base        = "本地基准"
	Consent     = "等待授权"
	Trial       = "等待试色确认"
	Ready       = "等待导出"
	Manual      = "待复核"
	Paused      = "已暂停"
	Canceled    = "已取消"
	Done        = "已完成"
	Partial     = "部分完成"
	Failed      = "失败"
	Running     = "运行中"
	Queued      = "排队"
	Delivered   = "已交付"
	Reviewed    = "复审通过"
	Skip        = "跳过"
	Vision      = "vision"
	Planner     = "plan"
	Reviewer    = "review"
	Chat        = "chat"
)

type Journal interface {
	domain.Journal
	Each(context.Context, string, int, func([]byte) error) error
}
type Library interface {
	Verify(context.Context, int64, string) (cat.Photo, error)
	VerifiedUploadJPEG(context.Context, int64, string, int) ([]byte, error)
	FindRecognition(context.Context, cat.Recognition) (cat.Recognition, error)
	SaveRecognition(context.Context, cat.Recognition) error
	SetExported(context.Context, int64, string) error
}
type Resolve func(context.Context, string) (api.Connection, string, error)
type Service struct {
	Journal  Journal
	Library  Library
	Root     string
	Engine   func(context.Context) (rt.Engine, error)
	Resolve  Resolve
	Client   *api.Client
	Notify   func()
	createMu sync.Mutex
	mu       sync.Mutex
	active   map[int64]context.CancelFunc
	lane     chan struct{}
}
type Item struct {
	PendingRecognition *cat.Recognition `json:",omitempty"`
	domain.Ref
	State, Reason, Group, Rank string
	Baseline, Output           rt.Candidate
	Plan                       rt.Plan
	Review, Guidance           string
	Consistency                string `json:",omitempty"`
	DeliveryStyle              string `json:",omitempty"`
	Previous                   []rt.Candidate
	Intent                     *rt.PublishIntent
	Target                     string
	Receipt                    rt.Receipt
	Bytes                      int64
	Reused                     bool
	Scene                      int
	FromVersion                *VersionRef `json:",omitempty"`
	VersionNumber              int         `json:",omitempty"`
	BaselineReused             bool        `json:",omitempty"`
	AdoptedSHA256              string      `json:",omitempty"`
	ConfirmedSHA256            string      `json:",omitempty"`
	PriorVersions              []Version   `json:",omitempty"`
}
type Job struct {
	Sequence                     uint64
	EngineDigest, ProfileVersion string
	ApprovedPlans                []rt.Plan
	StyleVersions                []VersionRef

	Request                                     string
	PriorGrants                                 []domain.Grant
	ID, Parent                                  int64
	Created                                     time.Time
	Kind, Prompt, State, Stage, Reason, Session string
	Items                                       []Item
	Grants                                      map[string]domain.Grant
	EngineVersion                               string
	Calls, Tokens, Trials, Attempts             int
	UnknownUsage, InFlight, Approved, Exporting bool
	Destination                                 string
	WorkID                                      int64
	ReviewMode                                  ReviewMode
	Style, Preservation                         string
	Representative                              *VersionRef
	Delivery                                    rt.DeliveryOptions
	DeliveryOnly                                bool
	LocalOnly                                   bool
	RevisionAuthorizationID                     int64
	InheritedAuthorization                      bool
	RevisionAuthorization                       *RevisionAuthorizationStatus `json:"-"`
}

func (j Job) Counts() (complete, delivered, failed int) {
	for _, i := range j.Items {
		switch i.State {
		case Delivered:
			delivered++
			complete++
		case Failed:
			failed++
		case Done, Skip:
			complete++
		}
	}
	return
}
func (j Job) Summary() string {
	c, d, f := j.Counts()
	return fmt.Sprintf("%s · %s · 完成 %d/%d · 已交付 %d · 失败 %d", j.Kind, j.State, c, len(j.Items), d, f)
}
func (j Job) Refs() []domain.Ref {
	r := make([]domain.Ref, len(j.Items))
	for k, i := range j.Items {
		r[k] = i.Ref
	}
	return r
}
func (s *Service) List(ctx context.Context) ([]Job, error) {
	var out []Job
	err := s.Journal.Each(ctx, "jobs", -1, func(b []byte) error {
		var j Job
		if err := json.Unmarshal(b, &j); err != nil {
			return err
		}
		out = append(out, j)
		return nil
	})
	if err == nil {
		for k := range out {
			s.readAuthorization(&out[k])
		}
	}
	return out, err
}
func (s *Service) Get(id int64) (Job, error) {
	var j Job
	err := s.Journal.Get("jobs", id, &j)
	if err == nil {
		s.readAuthorization(&j)
	}
	return j, err
}
func (s *Service) save(j *Job) error {
	j.Sequence++
	if err := s.Journal.Put("jobs", j.ID, j); err != nil {
		return err
	}
	if s.Notify != nil {
		s.Notify()
	}
	return nil
}
func recipient(c api.Connection, role, kind string) domain.Grant {
	g := domain.Grant{Connection: c.ID, URL: c.BaseURL, Protocol: string(c.Protocol), Version: c.Version, Model: c.Model, Role: role, Purpose: kind, Preview: "相机预览"}
	switch role {
	case Planner:
		g.Purpose = "逐张规划"
		g.Preview = "本地基准"
	case Reviewer:
		g.Purpose = "成片复审"
		g.Preview = "基准与候选对比"
	}
	return g
}
func (j Job) recognition(i Item) cat.Recognition {
	g := j.Grants[Vision]
	return cat.Recognition{PhotoID: i.ID, Revision: i.Revision, Model: g.Model, Connection: fmt.Sprintf("%s/%d", g.Connection, g.Version), Requirement: j.Prompt, PromptVersion: "photo-2", RuleVersion: "1"}
}

// Create freezes the exact selection. Nothing is sent while building a proposal.
func (s *Service) Create(ctx context.Context, kind, prompt string, refs []domain.Ref, parent int64, trials int) (Job, error) {
	return s.CreateOnce(ctx, kind, prompt, refs, parent, trials, "")
}
func (s *Service) CreateOnce(ctx context.Context, kind, prompt string, refs []domain.Ref, parent int64, trials int, request string) (Job, error) {
	return s.createOnce(ctx, kind, prompt, refs, parent, trials, request, nil)
}
func (s *Service) createOnce(ctx context.Context, kind, prompt string, refs []domain.Ref, parent int64, trials int, request string, options *EditOptions) (Job, error) {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	var jobs []Job
	if request != "" || options != nil {
		var err error
		jobs, err = s.List(ctx)
		if err != nil {
			return Job{}, err
		}
		for _, j := range jobs {
			if request != "" && j.Request == request {
				return j, nil
			}
		}
	}
	j := Job{ID: time.Now().UnixNano(), Request: request, Created: time.Now(), Parent: parent, Kind: kind, Prompt: strings.TrimSpace(prompt), Session: "工作区", Trials: trials, State: Consent, Grants: map[string]domain.Grant{}}
	if options != nil {
		if err := s.configureEdit(ctx, &j, refs, options); err != nil {
			return j, err
		}
	}
	if request != "" {
		j.Session = "创作对话"
	}
	if len(refs) == 0 || len(refs) > 10000 || len(prompt) > 4096 {
		return j, errors.New("请指定 1–10000 张和简短要求")
	}
	var roles []string
	switch kind {
	case LocalSelect:
		j.Kind = Select
		j.State = Queued
		j.LocalOnly = true
		j.Session = LocalSelect
	case Inspect, Select:
		roles = []string{Vision}
	case Edit:
		roles = []string{Planner}
		if j.ReviewMode != ReviewManual {
			roles = append(roles, Reviewer)
		}
	case Base:
		j.State = Queued
	default:
		return j, errors.New("未知任务")
	}
	for _, role := range roles {
		c, _, err := s.Resolve(ctx, role)
		if err != nil {
			return j, err
		}
		if !c.Capabilities.Vision {
			return j, fmt.Errorf("请在设置测试 %s 的视觉能力", c.Name)
		}
		j.Grants[role] = j.recipient(c, role)
	}
	seen := map[int64]bool{}
	previous := map[int64]Item{}
	var old Job
	if parent != 0 {
		var err error
		old, err = s.Get(parent)
		if err != nil {
			return j, err
		}
		if kind == Edit && old.Kind == Edit && !strings.HasPrefix(j.Prompt, old.Prompt) {
			j.Prompt = old.Prompt + "。本次修订：" + j.Prompt
			if len(j.Prompt) > 8192 {
				return j, errors.New("修订要求过长，请精简后新建版本")
			}
		}
		if options != nil && old.DeliveryOnly {
			return j, errors.New("请从具体成片版本创建修订")
		}
		if options != nil && old.Kind == Edit {
			j.WorkID = s.inheritedWorkID(old)
			if j.Preservation == "" {
				j.Preservation = old.Preservation
			} else if old.Preservation != "" && old.Preservation != j.Preservation {
				j.Preservation = old.Preservation + "；" + j.Preservation
				if len(j.Preservation) > 2048 {
					return j, errors.New("请缩短保留要求")
				}
			}
			if j.Style == "" {
				j.Style = old.Style
			}
		}
		for _, i := range old.Items {
			previous[i.ID] = i
		}
	}
	available := 0
	for _, r := range refs {
		if seen[r.ID] || r.Revision == "" {
			return j, errors.New("名单重复或原片缺少摘要")
		}
		seen[r.ID] = true
		if old, ok := previous[r.ID]; ok && old.Revision == r.Revision {
			r.Protect = r.Protect || old.Protect
		}
		r.Protect = r.Protect || domain.Protected(j.Prompt) || domain.Protected(j.Preservation)
		i := Item{Ref: r, State: Queued}
		if options != nil {
			i.VersionNumber = nextVersionNumber(jobs, r)
			if options.FromVersion != nil {
				ref := *options.FromVersion
				i.FromVersion = &ref
			} else if prior, ok := previous[r.ID]; ok && prior.Revision == r.Revision && prior.Output.SHA256 != "" && prior.Plan.Intent != "" {
				ref := old.version(prior).Ref
				i.FromVersion = &ref
			}
		}
		if kind == Edit && r.Pick == "排除" {
			i.State = Skip
		} else if kind == Inspect {
			if rec, err := s.Library.FindRecognition(ctx, j.recognition(i)); err == nil && rec.Error == "" {
				i.State = Done
				i.Reused = true
				i.Reason = rec.Description
			}
		}
		if i.State == Queued {
			available++
		}
		j.Items = append(j.Items, i)
	}
	if available == 0 {
		if kind == Edit {
			return j, errors.New("照片均已排除")
		}
		j.State = Done
	}
	if j.Trials < 0 || j.Trials > 3 {
		return j, errors.New("试色限 1–3 张或明确跳过")
	}
	j.Trials = min(j.Trials, available)
	if options != nil {
		s.offerRevisionAuthorization(&j, old)
	}
	return j, s.save(&j)
}
func (s *Service) Recover(ctx context.Context) error {
	list, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, j := range list {
		dirty := false
		if j.State == Running || j.State == Queued {
			j.State = Paused
			j.Reason = "上次中断，继续将复用已验证步骤"
			dirty = true
		}
		if j.InFlight {
			j.Reason = "上次请求结果未知，重试可能重复计费"
			dirty = true
		}
		for k := range j.Items {
			i := &j.Items[k]
			if i.Intent == nil {
				continue
			}
			r, e := rt.Recover(*i.Intent)
			if e == nil {
				if i.State != Delivered {
					if err := s.commitReceipt(ctx, i, r); err != nil {
						return err
					}
					dirty = true
				}
			} else if i.State == Delivered {
				i.State = Failed
				i.Reason = "回执校验失败，请检查交付文件"
				j.State = Partial
				dirty = true
			}
		}
		if dirty {
			if n, d, _ := j.Counts(); n == len(j.Items) && d > 0 {
				j.State = Done
				j.Reason = ""
			}
			if err = s.save(&j); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Service) Stop(id int64, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.Get(id)
	if err != nil {
		return err
	}
	if (j.State == Done || j.State == Canceled) && (action != "撤销授权" || j.RevisionAuthorizationID == 0) {
		return errors.New("任务已结束")
	}
	switch action {
	case "暂停":
		if j.State != Running {
			return errors.New("任务未在运行")
		}
		j.State = Paused
	case "取消":
		j.State = Canceled
	case "撤销授权":
		if j.RevisionAuthorizationID != 0 {
			if err := s.revokeRevisionAuthorization(j.RevisionAuthorizationID); err != nil {
				return err
			}
			if j.State == Done || j.State == Canceled {
				return nil
			}
			j, err = s.Get(id)
			if err != nil {
				return err
			}
		}
		j.State = Consent
		j.Exporting = false
		j.InheritedAuthorization = false
		j.RevisionAuthorizationID = 0
		for role, g := range j.Grants {
			g.Revoked = time.Now()
			j.Grants[role] = g
		}
	default:
		return errors.New("未知操作")
	}
	if cancel := s.active[id]; cancel != nil {
		cancel()
	}
	j.Reason = "已停止后续请求，已发请求可能仍计费"
	if j.InFlight {
		j.Reason += "。结果未知，重试可能重复计费"
	}
	return s.save(&j)
}
func (s *Service) checkpoint(ctx context.Context, j *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.save(j)
}
func (s *Service) claim(ctx context.Context, id int64, expected uint64, action, target string, index int, authorization *RevisionAuthorization) (context.Context, *Job, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = map[int64]context.CancelFunc{}
		s.lane = make(chan struct{}, 1)
	}
	fail := func(err error) (context.Context, *Job, func(), error) { return nil, nil, nil, err }
	if _, ok := s.active[id]; ok {
		return fail(errors.New("任务正在执行"))
	}
	j, err := s.Get(id)
	if err != nil {
		return fail(err)
	}
	invalid := errors.New("任务状态已变化，请刷新后重试")
	if expected != j.Sequence {
		return fail(invalid)
	}
	if action == "采用此版并复审" {
		if j.State == Trial {
			action = "采用"
		} else {
			action = "采用版本"
		}
	}
	if j.explicitEdits() && (action == "接受复核" || action == "采用版本") {
		return nil, nil, nil, s.acceptVersion(ctx, &j, action, index)
	}
	switch action {
	case "授权":
		if j.State != Consent {
			return fail(invalid)
		}
		for role, g := range j.Grants {
			if !g.Approved.IsZero() {
				j.PriorGrants = append(j.PriorGrants, g)
			}
			g.Approved = time.Now()
			g.Revoked = time.Time{}
			j.Grants[role] = g
		}
		j.InheritedAuthorization = false
		j.RevisionAuthorizationID = 0
		if authorization != nil {
			if err := s.createRevisionAuthorization(&j, *authorization); err != nil {
				return fail(err)
			}
		}
	case "采用":
		if j.State != Trial || j.Approved {
			return fail(invalid)
		}
		for k := range j.Items {
			i := &j.Items[k]
			if i.State == Trial {
				if i.Output.SHA256 == "" || i.Plan.Intent == "" {
					return fail(invalid)
				}
				if j.explicitEdits() {
					if err := checkVersion(j.version(*i)); err != nil {
						return fail(err)
					}
					i.AdoptedSHA256 = i.Output.SHA256
					j.StyleVersions = append(j.StyleVersions, j.version(*i).Ref)
				}
				j.ApprovedPlans = append(j.ApprovedPlans, i.Plan)
			}
		}
		if len(j.ApprovedPlans) != j.Trials || len(j.ApprovedPlans) == 0 {
			return fail(invalid)
		}
		j.Approved = true
	case "接受复核":
		if j.State != Manual || index < 0 || index >= len(j.Items) || j.Items[index].State != Manual {
			return fail(invalid)
		}
		j.Items[index].State = Reviewed
		j.Items[index].Review += " · 用户确认"
	case "导出":
		if (j.State != Ready && j.State != Manual) || !filepath.IsAbs(target) {
			return fail(invalid)
		}
		if j.Destination != "" && j.Destination != target {
			return fail(errors.New("原交付目录已锁定"))
		}
		if j.explicitEdits() && !slices.ContainsFunc(j.Items, j.CanPublish) {
			return fail(errors.New("请先复核并采用待交付版本"))
		}
		j.Destination = target
		j.Exporting = true
	case "继续":
		if j.State != Paused && j.State != Failed && j.State != Partial && j.State != Queued {
			return fail(invalid)
		}
		for k, i := range j.Items {
			if i.State == Failed {
				j.Items[k].State = Queued
				if j.DeliveryOnly || i.Review != "" && i.Output.SHA256 != "" && i.Target != "" {
					j.Items[k].State = Reviewed
				}
				j.Items[k].Reason = ""
			}
		}
	default:
		return fail(invalid)
	}
	if j.InheritedAuthorization && !j.Exporting && (action == "继续" || action == "采用") {
		if err := s.consumeRevisionAuthorization(ctx, &j); err != nil {
			if errors.Is(err, errRevisionAuthorization) {
				// Preserve checkpoints, but do not persist decisions made by a failed claim.
				j, err = s.Get(id)
				if err != nil {
					return fail(err)
				}
				resetAuthorization(&j, errRevisionAuthorization.Error())
				if err := s.save(&j); err != nil {
					return fail(err)
				}
				return fail(errRevisionAuthorization)
			}
			return fail(err)
		}
	}
	j.Attempts++
	j.State = Running
	j.Reason = ""
	j.InFlight = false
	if err = s.save(&j); err != nil {
		return fail(err)
	}
	run, cancel := context.WithCancel(ctx)
	s.active[id] = cancel
	release := func() { cancel(); s.mu.Lock(); delete(s.active, id); s.mu.Unlock() }
	return run, &j, release, nil
}

// Run is called from a background worker only. The lane serializes memory-heavy RAW work.
func (s *Service) Run(parent context.Context, id int64, action, target string, index int) error {
	shown, err := s.Get(id)
	if err != nil {
		return err
	}
	return s.RunShown(parent, shown, action, target, index)
}

// RunShown checks the precise revision the user saw. A confirmation waiting
// on a dialog cannot authorize a rebound recipient or a changed export list.
func (s *Service) RunShown(parent context.Context, shown Job, action, target string, index int) error {
	return s.runShown(parent, shown, action, target, index, nil)
}

func (s *Service) runShown(parent context.Context, shown Job, action, target string, index int, authorization *RevisionAuthorization) error {
	ctx, j, release, err := s.claim(parent, shown.ID, shown.Sequence, action, target, index, authorization)
	if j == nil {
		return err
	}
	defer func() {
		if ctx.Err() != nil {
			s.pauseCanceledRun(j.ID)
		}
		release()
	}()
	select {
	case s.lane <- struct{}{}:
		defer func() { <-s.lane }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err = s.process(ctx, j); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		j.State = Paused
		j.Reason = err.Error()
		if errors.Is(err, errRevisionAuthorization) {
			resetAuthorization(j, err.Error())
		}
		if j.InFlight {
			j.Reason += " · 结果未知，重试可能重复计费"
		}
	}
	if e := s.checkpoint(ctx, j); e != nil {
		return e
	}
	return err
}

func (s *Service) pauseCanceledRun(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.Get(id)
	if err != nil || j.State != Running {
		return
	}
	j.State = Paused
	j.Reason = "任务中断，继续将复用已验证步骤"
	if j.InFlight {
		j.Reason += "。上次请求结果未知，重试可能重复计费"
	}
	_ = s.save(&j)
}

func (s *Service) process(ctx context.Context, j *Job) error {
	var engine rt.Engine
	needsRender := false
	for _, i := range j.Items {
		if i.State == Trial || i.State == Queued {
			needsRender = true
			break
		}
	}
	if (j.Kind == Edit || j.Kind == Base) && !j.Exporting && needsRender {
		var err error
		engine, err = s.Engine(ctx)
		if err != nil {
			return fmt.Errorf("请在设置中安装或选择显影器：%w", err)
		}
		if j.EngineVersion != "" && (engine.Version != j.EngineVersion || j.EngineDigest != engine.BinarySHA256 ||
			j.ProfileVersion != rt.ProfileVersion && j.ProfileVersion != rt.LegacyProfileVersion) {
			return errors.New("显影器版本已变化，请恢复原版本或新建修订")
		}
		j.EngineVersion = engine.Version
		j.EngineDigest = engine.BinarySHA256
		if j.ProfileVersion == "" {
			j.ProfileVersion = rt.ProfileVersion
		}
	}
	trial := j.Kind == Edit && !j.Approved && j.Trials > 0
	left := j.Trials
	if j.Kind == Select {
		return s.selectGroup(ctx, j)
	}
	for k := range j.Items {
		i := &j.Items[k]
		if i.State == Skip || i.State == Delivered || i.State == Done || i.State == Manual || i.State == Failed {
			continue
		}
		if j.Exporting && j.explicitEdits() && !j.CanPublish(*i) {
			continue
		}
		if trial {
			if left == 0 {
				break
			}
			left--
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := s.Library.Verify(ctx, i.ID, i.Revision)
		if err != nil {
			return fmt.Errorf("第 %d 张原片不可用或已变化，请重新确认", k+1)
		}
		stage := j.Kind
		switch {
		case j.Exporting:
			stage = "正在导出"
		case j.Kind == Base || j.Kind == Edit:
			stage = "准备本地基准"
		case j.Kind == Inspect:
			stage = "正在识别"
		}
		j.Stage = fmt.Sprintf("%d / %d  ·  %s", k+1, len(j.Items), stage)
		if err = s.checkpoint(ctx, j); err != nil {
			return err
		}
		switch j.Kind {
		case Inspect:
			err = s.inspect(ctx, j, i)
		case Base, Edit:
			if j.Exporting && i.State != Reviewed {
				return errors.New("待交付版本不匹配，请重新确认")
			}
			if i.State != Reviewed {
				err = s.develop(ctx, j, i, p, engine, trial)
			}
			if err == nil && i.State == Reviewed && j.Exporting {
				err = s.publish(ctx, j, i, p)
			}
		}
		if err != nil {
			if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
				return errors.New("磁盘空间不足，请清理缓存或释放空间后继续")
			}
			if j.InFlight || errors.Is(err, errPause) || errors.Is(err, errRevisionAuthorization) || ctx.Err() != nil {
				return err
			}
			i.State = Failed
			i.Reason = err.Error()
		}
		if err = s.checkpoint(ctx, j); err != nil {
			return err
		}
	}
	j.Stage = ""
	j.Exporting = false
	ready, manual, count := 0, 0, 0
	for _, i := range j.Items {
		switch i.State {
		case Reviewed:
			ready++
		case Manual:
			manual++
		case Trial:
			count++
		}
	}
	complete, _, failed := j.Counts()
	switch {
	case trial && count > 0 && failed == 0:
		j.State = Trial
	case manual > 0:
		j.State = Manual
	case ready > 0:
		j.State = Ready
	case failed > 0 && complete == 0:
		j.State = Failed
	case failed > 0:
		j.State = Partial
	case complete == len(j.Items):
		j.State = Done
	default:
		j.State = Paused
	}
	return nil
}
func (s *Service) commitReceipt(ctx context.Context, i *Item, r rt.Receipt) error {
	if err := s.Library.SetExported(ctx, i.ID, i.Revision); err != nil {
		return err
	}
	i.Receipt = r
	i.State = Delivered
	return nil
}
func (j Job) Filename(i Item, p cat.Photo) string {
	if j.explicitEdits() {
		name, err := rt.DeliveryName(p.Name, j.deliveryStyle(i), max(1, i.VersionNumber))
		if err == nil {
			return name
		}
	}
	return fmt.Sprintf("%s-%d-v%d.jpg", strings.TrimSuffix(p.Name, filepath.Ext(p.Name)), p.ID, j.ID)
}
func (s *Service) publish(ctx context.Context, j *Job, i *Item, p cat.Photo) error {
	j.Stage = "回读交付"
	if j.explicitEdits() {
		return s.publishAdopted(ctx, j, i, p)
	}
	if err := checkCandidate(i.Output); err != nil {
		return err
	}
	if i.Intent == nil {
		i.Target = filepath.Join(j.Destination, j.Filename(*i, p))
		if err := s.checkpoint(ctx, j); err != nil {
			return err
		}
		intent, err := rt.Prepare(i.Output, i.Target)
		if err != nil {
			return err
		}
		i.Intent = &intent
		if err = s.checkpoint(ctx, j); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := rt.Recover(*i.Intent)
	if err != nil {
		if _, e := os.Lstat(i.Target); !errors.Is(e, os.ErrNotExist) {
			return errors.New("目标冲突，未覆盖已有文件")
		}
		r, err = rt.Publish(*i.Intent)
	}
	if err != nil {
		return err
	}
	return s.commitReceipt(ctx, i, r)
}

// Rebind only prepares a fresh consent card. Completed items keep their
// reviews, receipts and original grant history, and cannot be resent here.
func (s *Service) Rebind(ctx context.Context, id int64) error {
	previous, err := s.Get(id)
	if err != nil {
		return err
	}
	next := map[string]domain.Grant{}
	for role := range previous.Grants {
		c, _, err := s.Resolve(ctx, role)
		if err != nil {
			return err
		}
		if !c.Capabilities.Vision {
			return errors.New("请先验证新连接的视觉能力")
		}
		next[role] = previous.recipient(c, role)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.Get(id)
	if err != nil {
		return err
	}
	if j.Sequence != previous.Sequence || s.active[id] != nil || j.State != Paused && j.State != Consent || len(next) == 0 {
		return errors.New("请先暂停待授权任务")
	}
	for _, g := range j.Grants {
		if g.Revoked.IsZero() {
			g.Revoked = time.Now()
		}
		j.PriorGrants = append(j.PriorGrants, g)
	}
	j.Grants = next
	j.State = Consent
	j.Exporting = false
	j.InheritedAuthorization = false
	j.RevisionAuthorizationID = 0
	j.Reason = "已更新接收方，请重新核对授权"
	if j.InFlight {
		j.Reason += "，上次请求结果未知，重试可能重复计费"
	}
	return s.save(&j)
}
