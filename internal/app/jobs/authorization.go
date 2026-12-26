package jobs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	api "autophoto/internal/adapters/modelapi"
	"autophoto/internal/domain"
)

const revisionAuthorizationBucket = "revision-authorizations"

var errRevisionAuthorization = errors.New("有限修订授权已失效，请重新确认")

type RevisionAuthorization struct {
	Rounds    int
	ExpiresAt time.Time
}

type RevisionAuthorizationStatus struct {
	RevisionAuthorization
	Remaining int
	Revoked   time.Time
}

type revisionAuthorizationRecord struct {
	RevisionAuthorization
	Origin, WorkID int64
	Scope          []domain.Ref
	Grants         map[string]domain.Grant
	Representative *VersionRef
	Revoked        time.Time
	UsedBy         map[int64]bool
}

func (j Job) recipient(c api.Connection, role string) domain.Grant {
	g := recipient(c, role, j.Kind)
	if !j.explicitEdits() {
		return g
	}
	switch role {
	case Planner:
		g.Preview = fmt.Sprintf("本地基准；修订含同一原片所选版本 · JPEG %dpx", previewEdge)
		if j.Representative != nil {
			g.Preview += fmt.Sprintf("；代表图 #%d 的已采用显影参数", j.Representative.PhotoID)
		}
	case Reviewer:
		g.Preview = fmt.Sprintf("基准与候选对比；组照含已采用代表图 · JPEG %dpx", previewEdge)
		if j.Representative != nil {
			g.Preview += fmt.Sprintf("；代表图 #%d 版本 %s", j.Representative.PhotoID, j.Representative.SHA256)
		}
	}
	return g
}

func (s *Service) AuthorizeShown(ctx context.Context, shown Job, authorization RevisionAuthorization) error {
	return s.runShown(ctx, shown, "授权", "", 0, &authorization)
}

func (s *Service) readAuthorization(j *Job) {
	if j.RevisionAuthorizationID == 0 {
		return
	}
	var a revisionAuthorizationRecord
	if s.Journal.Get(revisionAuthorizationBucket, j.RevisionAuthorizationID, &a) == nil {
		j.RevisionAuthorization = &RevisionAuthorizationStatus{
			RevisionAuthorization: a.RevisionAuthorization,
			Remaining:             max(0, a.Rounds-len(a.UsedBy)),
			Revoked:               a.Revoked,
		}
	}
}

func (s *Service) createRevisionAuthorization(j *Job, options RevisionAuthorization) error {
	now := time.Now()
	if !j.explicitEdits() || j.DeliveryOnly || options.Rounds < 1 || options.Rounds > 5 ||
		!options.ExpiresAt.After(now) || options.ExpiresAt.After(now.Add(24*time.Hour)) {
		return errors.New("有限授权须为 1–5 轮，到期时间须在 24 小时内")
	}
	id := now.UnixNano()
	a := revisionAuthorizationRecord{
		RevisionAuthorization: options, Origin: j.ID, WorkID: j.workID(),
		Scope: authorizationScope(*j), Grants: maps.Clone(j.Grants), Representative: j.Representative,
		UsedBy: map[int64]bool{},
	}
	if err := s.Journal.Put(revisionAuthorizationBucket, id, a); err != nil {
		return err
	}
	j.RevisionAuthorizationID = id
	return nil
}

func authorizationScope(j Job) []domain.Ref {
	var scope []domain.Ref
	for _, i := range j.Items {
		if i.State != Skip {
			scope = append(scope, i.Ref)
		}
	}
	slices.SortFunc(scope, func(a, b domain.Ref) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return scope
}

func sameVersion(a, b *VersionRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (a revisionAuthorizationRecord) allows(j Job, now time.Time) bool {
	if j.Kind != Edit || j.Parent == 0 || j.ID == a.Origin || a.WorkID != j.workID() ||
		!a.Revoked.IsZero() || !now.Before(a.ExpiresAt) ||
		!slices.Equal(a.Scope, authorizationScope(j)) || !sameVersion(a.Representative, j.Representative) ||
		len(a.Grants) != len(j.Grants) || len(a.UsedBy) >= a.Rounds && !a.UsedBy[j.ID] {
		return false
	}
	for _, i := range j.Items {
		if i.State != Skip && (i.FromVersion == nil || i.FromVersion.JobID != j.Parent || i.FromVersion.PhotoID != i.ID) {
			return false
		}
	}
	for role, g := range j.Grants {
		if !a.Grants[role].Allows(g) {
			return false
		}
	}
	return true
}

func (s *Service) offerRevisionAuthorization(j *Job, parent Job) {
	if parent.RevisionAuthorizationID == 0 {
		return
	}
	var a revisionAuthorizationRecord
	if s.Journal.Get(revisionAuthorizationBucket, parent.RevisionAuthorizationID, &a) != nil || !a.allows(*j, time.Now()) {
		return
	}
	j.RevisionAuthorizationID = parent.RevisionAuthorizationID
	j.InheritedAuthorization = true
	j.State = Queued
	s.readAuthorization(j)
}

// The journal is written before any network call. A retry of the same job
// reuses its own reservation, even if the process exited before it ran.
func (s *Service) consumeRevisionAuthorization(ctx context.Context, j *Job) error {
	var a revisionAuthorizationRecord
	if err := s.Journal.Get(revisionAuthorizationBucket, j.RevisionAuthorizationID, &a); err != nil {
		return errRevisionAuthorization
	}
	now := time.Now()
	if !a.allows(*j, now) {
		return errRevisionAuthorization
	}
	for role, g := range a.Grants {
		c, _, err := s.Resolve(ctx, role)
		if err != nil || !g.Allows(j.recipient(c, role)) || !c.Capabilities.Vision {
			return errRevisionAuthorization
		}
	}
	if !a.UsedBy[j.ID] {
		if a.UsedBy == nil {
			a.UsedBy = map[int64]bool{}
		}
		a.UsedBy[j.ID] = true
		if err := s.Journal.Put(revisionAuthorizationBucket, j.RevisionAuthorizationID, a); err != nil {
			return err
		}
	}
	for role, g := range j.Grants {
		if g.Approved.IsZero() {
			g.Approved = now
			j.Grants[role] = g
		}
	}
	return nil
}

func (s *Service) checkRevisionAuthorization(j *Job) error {
	if !j.InheritedAuthorization {
		return nil
	}
	var a revisionAuthorizationRecord
	if s.Journal.Get(revisionAuthorizationBucket, j.RevisionAuthorizationID, &a) != nil ||
		!a.UsedBy[j.ID] || !a.allows(*j, time.Now()) {
		return errRevisionAuthorization
	}
	return nil
}

func resetAuthorization(j *Job, reason string) {
	j.State = Consent
	j.Reason = reason
	if j.InFlight {
		j.Reason += "。上次请求结果未知，重试可能重复计费"
	}
	j.Exporting = false
	j.InheritedAuthorization = false
	j.RevisionAuthorizationID = 0
	j.RevisionAuthorization = nil
	now := time.Now()
	for role, g := range j.Grants {
		g.Revoked = now
		j.Grants[role] = g
	}
}

func (s *Service) RevokeRevisionAuthorization(shown Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.Get(shown.ID)
	if err != nil {
		return err
	}
	if shown.RevisionAuthorizationID == 0 || shown.RevisionAuthorizationID != current.RevisionAuthorizationID {
		return errors.New("有限授权已变化，请刷新后重试")
	}
	return s.revokeRevisionAuthorization(shown.RevisionAuthorizationID)
}

// s.mu is held by the caller. In-flight inherited sends observe revocation
// through their context and all later sends check the persisted grant.
func (s *Service) revokeRevisionAuthorization(id int64) error {
	var a revisionAuthorizationRecord
	if err := s.Journal.Get(revisionAuthorizationBucket, id, &a); err != nil {
		return err
	}
	if a.Revoked.IsZero() {
		a.Revoked = time.Now()
		if err := s.Journal.Put(revisionAuthorizationBucket, id, a); err != nil {
			return err
		}
	}
	for jobID, cancel := range s.active {
		var j Job
		if err := s.Journal.Get("jobs", jobID, &j); err != nil ||
			!j.InheritedAuthorization || j.RevisionAuthorizationID != id || j.Exporting {
			continue
		}
		resetAuthorization(&j, errRevisionAuthorization.Error())
		if err := s.save(&j); err != nil {
			return err
		}
		cancel()
	}
	if s.Notify != nil {
		s.Notify()
	}
	return nil
}
