package service

import (
	"fmt"
	"time"

	"autofund/internal/domain"
	"autofund/internal/store"
)

// ApplicationService handles the application lifecycle: submission, correction,
// resubmission, and objection handling.
type ApplicationService struct {
	store *store.Store
	clock Clock
	idGen IDGenerator
}

func NewApplicationService(s *store.Store, clock Clock, idGen IDGenerator) *ApplicationService {
	return &ApplicationService{store: s, clock: clock, idGen: idGen}
}

func (s *ApplicationService) now() time.Time {
	return s.clock()
}

func (s *ApplicationService) audit(appID, action, actor, detail string) domain.AuditEntry {
	return domain.AuditEntry{
		ID:            s.idGen(),
		ApplicationID: appID,
		Action:        action,
		Actor:         actor,
		Detail:        detail,
		Timestamp:     s.now(),
	}
}

// SubmitRequest holds the data for a new application submission.
type SubmitRequest struct {
	EnterpriseID        string                `json:"enterprise_id"`
	EnterpriseType      domain.EnterpriseType `json:"enterprise_type"`
	ProjectName         string                `json:"project_name"`
	Materials           []domain.Material     `json:"materials"`
	FundPlan            domain.FundPlan       `json:"fund_plan"`
	ReviewWindowSeconds int64                 `json:"review_window_seconds"`
	MinReviewers        int                   `json:"min_reviewers"`
}

// Submit creates a new application in the submitted state.
func (s *ApplicationService) Submit(req SubmitRequest) (*domain.Application, error) {
	if req.EnterpriseID == "" {
		return nil, fmt.Errorf("%w: enterprise_id is required", domain.ErrInvalidInput)
	}
	if req.ProjectName == "" {
		return nil, fmt.Errorf("%w: project_name is required", domain.ErrInvalidInput)
	}
	if err := domain.ValidateEnterpriseType(req.EnterpriseType); err != nil {
		return nil, err
	}
	if req.FundPlan.RequestedAmount <= 0 {
		return nil, fmt.Errorf("%w: requested_amount must be positive", domain.ErrInvalidInput)
	}
	if len(req.Materials) == 0 {
		return nil, fmt.Errorf("%w: at least one material is required", domain.ErrInvalidInput)
	}
	minReviewers := req.MinReviewers
	if minReviewers <= 0 {
		minReviewers = 2
	}
	windowSeconds := req.ReviewWindowSeconds
	if windowSeconds <= 0 {
		windowSeconds = 7 * 24 * 60 * 60
	}
	window := time.Duration(windowSeconds) * time.Second
	now := s.now()
	windowEnd := now.Add(window)
	app := domain.Application{
		ID:              s.idGen(),
		EnterpriseID:    req.EnterpriseID,
		EnterpriseType:  req.EnterpriseType,
		ProjectName:     req.ProjectName,
		Materials:       req.Materials,
		FundPlan:        req.FundPlan,
		Status:          domain.StatusSubmitted,
		MinReviewers:    minReviewers,
		ReviewWindowEnd: &windowEnd,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.store.SaveApplication(app); err != nil {
		return nil, err
	}
	s.store.AppendAudit(s.audit(app.ID, "submit", req.EnterpriseID, "application submitted"))
	return &app, nil
}

// Get retrieves a single application by ID.
func (s *ApplicationService) Get(id string) (*domain.Application, error) {
	app, err := s.store.GetApplication(id)
	if err != nil {
		return nil, err
	}
	return &app, nil
}

// List returns all applications.
func (s *ApplicationService) List() []domain.Application {
	return s.store.ListApplications()
}

// RequestCorrection moves an application into the correction_required state with a deadline.
func (s *ApplicationService) RequestCorrection(appID, reviewerID string, deadline time.Duration) error {
	if deadline <= 0 {
		return fmt.Errorf("%w: correction deadline must be positive", domain.ErrInvalidInput)
	}
	now := s.now()
	dl := now.Add(deadline)
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusCorrectionRequired); err != nil {
			return err
		}
		app.Status = domain.StatusCorrectionRequired
		app.CorrectionDeadline = &dl
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "correction_requested", reviewerID, "materials need correction"))
		return nil
	})
}

// Resubmit submits corrected materials for an application in correction_required state.
func (s *ApplicationService) Resubmit(appID, enterpriseID string, materials []domain.Material, plan domain.FundPlan) error {
	if len(materials) == 0 {
		return fmt.Errorf("%w: materials required for resubmission", domain.ErrInvalidInput)
	}
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if app.Status != domain.StatusCorrectionRequired {
			return fmt.Errorf("%w: application is not in correction_required state", domain.ErrInvalidState)
		}
		if app.CorrectionDeadline != nil && now.After(*app.CorrectionDeadline) {
			return domain.ErrCorrectionOverdue
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusSubmitted); err != nil {
			return err
		}
		app.Materials = materials
		app.FundPlan = plan
		app.Status = domain.StatusSubmitted
		app.CorrectionDeadline = nil
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "resubmitted", enterpriseID, "corrected materials resubmitted"))
		return nil
	})
}

// RaiseObjection moves a scored application into the objection state.
func (s *ApplicationService) RaiseObjection(appID, enterpriseID, reason string) error {
	if reason == "" {
		return fmt.Errorf("%w: objection reason is required", domain.ErrInvalidInput)
	}
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusObjection); err != nil {
			return err
		}
		app.Status = domain.StatusObjection
		app.ObjectionReason = reason
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "objection_raised", enterpriseID, reason))
		return nil
	})
}

// RejectOverdue auto-rejects an application whose correction deadline has passed.
func (s *ApplicationService) RejectOverdue(appID string) error {
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if app.Status != domain.StatusCorrectionRequired {
			return fmt.Errorf("%w: application is not pending correction", domain.ErrInvalidState)
		}
		if app.CorrectionDeadline == nil || !now.After(*app.CorrectionDeadline) {
			return fmt.Errorf("%w: correction is not yet overdue", domain.ErrInvalidInput)
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusRejected); err != nil {
			return err
		}
		app.Status = domain.StatusRejected
		app.RejectionReason = "correction deadline expired"
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "auto_rejected", "system", "correction deadline expired"))
		return nil
	})
}

// ListOverdueCorrections returns all applications past their correction deadline.
func (s *ApplicationService) ListOverdueCorrections() []domain.Application {
	return s.store.ListOverdueCorrections(s.now())
}
