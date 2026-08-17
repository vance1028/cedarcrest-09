package service

import (
	"fmt"
	"time"

	"autofund/internal/domain"
	"autofund/internal/store"
)

const (
	// MinScoreForAllocation is the minimum average score required to receive funding.
	MinScoreForAllocation = 40.0
	// MaxDisbursementRetries caps automatic re-disbursement attempts.
	MaxDisbursementRetries = 3
)

// FinanceService manages budget pools, fund allocation, disbursement, and re-disbursement.
type FinanceService struct {
	store *store.Store
	clock Clock
	idGen IDGenerator
}

func NewFinanceService(s *store.Store, clock Clock, idGen IDGenerator) *FinanceService {
	return &FinanceService{store: s, clock: clock, idGen: idGen}
}

func (s *FinanceService) now() time.Time {
	return s.clock()
}

func (s *FinanceService) audit(appID, action, actor, detail string) domain.AuditEntry {
	return domain.AuditEntry{
		ID:            s.idGen(),
		ApplicationID: appID,
		Action:        action,
		Actor:         actor,
		Detail:        detail,
		Timestamp:     s.now(),
	}
}

// CreateBudget creates a new open budget pool for a period.
func (s *FinanceService) CreateBudget(period string, totalAmount int64) (*domain.BudgetPool, error) {
	if period == "" {
		return nil, fmt.Errorf("%w: period is required", domain.ErrInvalidInput)
	}
	if totalAmount <= 0 {
		return nil, fmt.Errorf("%w: total_amount must be positive", domain.ErrInvalidInput)
	}
	budget := domain.BudgetPool{
		ID:          s.idGen(),
		Period:      period,
		TotalAmount: totalAmount,
		Status:      domain.BudgetOpen,
		CreatedAt:   s.now(),
	}
	if err := s.store.SaveBudget(budget); err != nil {
		return nil, err
	}
	return &budget, nil
}

// ListBudgets returns all budget pools.
func (s *FinanceService) ListBudgets() []domain.BudgetPool {
	return s.store.ListBudgets()
}

// GetBudget retrieves a single budget pool.
func (s *FinanceService) GetBudget(id string) (*domain.BudgetPool, error) {
	b, err := s.store.GetBudget(id)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// CloseBudget closes a budget pool, preventing new allocations.
func (s *FinanceService) CloseBudget(budgetID, financeUserID string) error {
	return s.store.Update(func(u *store.Updater) error {
		b, ok := u.Budget(budgetID)
		if !ok {
			return domain.ErrNotFound
		}
		if b.Status != domain.BudgetOpen {
			return fmt.Errorf("%w: budget is not open", domain.ErrInvalidState)
		}
		b.Status = domain.BudgetClosed
		u.SetBudget(b)
		u.AppendAudit(s.audit("", "budget_closed", financeUserID, budgetID))
		return nil
	})
}

// CarryoverBudget transfers remaining available funds from a closed budget to an open one.
func (s *FinanceService) CarryoverBudget(fromID, toID, financeUserID string) error {
	return s.store.Update(func(u *store.Updater) error {
		from, ok := u.Budget(fromID)
		if !ok {
			return domain.ErrNotFound
		}
		to, ok := u.Budget(toID)
		if !ok {
			return domain.ErrNotFound
		}
		if from.Status != domain.BudgetClosed {
			return fmt.Errorf("%w: source budget must be closed first", domain.ErrInvalidState)
		}
		if to.Status != domain.BudgetOpen {
			return fmt.Errorf("%w: target budget must be open", domain.ErrInvalidState)
		}
		remaining := from.Available()
		if remaining <= 0 {
			return nil
		}
		from.CarriedOutAmount += remaining
		to.CarryoverAmount += remaining
		u.SetBudget(from)
		u.SetBudget(to)
		u.AppendAudit(s.audit("", "budget_carryover", financeUserID,
			fmt.Sprintf("carried over %d cents from %s to %s", remaining, fromID, toID)))
		return nil
	})
}

// Allocate computes the allocation amount from review scores and reserves it from the budget.
// Applications with scores below the threshold or when the budget is exhausted are rejected.
func (s *FinanceService) Allocate(appID, budgetID, financeUserID string) (*domain.Application, error) {
	now := s.now()
	var resultApp domain.Application
	err := s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusAllocated); err != nil {
			return err
		}
		budget, ok := u.Budget(budgetID)
		if !ok {
			return domain.ErrNotFound
		}
		if budget.Status != domain.BudgetOpen {
			return fmt.Errorf("%w: budget pool is closed", domain.ErrInvalidState)
		}
		reviews := u.ListReviewsByApplication(appID)
		avgScore := AverageScore(reviews)
		if avgScore < MinScoreForAllocation {
			if err := domain.ValidateTransition(app.Status, domain.StatusRejected); err != nil {
				return err
			}
			app.Status = domain.StatusRejected
			app.RejectionReason = fmt.Sprintf("average score %.1f below threshold %.1f", avgScore, MinScoreForAllocation)
			touch(&app, now)
			u.SetApplication(app)
			u.AppendAudit(s.audit(appID, "rejected", financeUserID, app.RejectionReason))
			resultApp = app
			return nil
		}
		allocAmount := app.FundPlan.RequestedAmount * int64(avgScore) / 100
		if allocAmount < 1 {
			allocAmount = 1
		}
		available := budget.Available()
		if available <= 0 {
			if err := domain.ValidateTransition(app.Status, domain.StatusRejected); err != nil {
				return err
			}
			app.Status = domain.StatusRejected
			app.RejectionReason = domain.ErrBudgetExhausted.Error()
			touch(&app, now)
			u.SetApplication(app)
			u.AppendAudit(s.audit(appID, "rejected", financeUserID, "budget pool exhausted"))
			resultApp = app
			return nil
		}
		if allocAmount > available {
			allocAmount = available
		}
		budget.HeldAmount += allocAmount
		u.SetBudget(budget)
		app.AllocatedAmount = allocAmount
		app.BudgetID = budgetID
		app.Status = domain.StatusAllocated
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "allocated", financeUserID,
			fmt.Sprintf("allocated %d cents from budget %s (score %.1f)", allocAmount, budgetID, avgScore)))
		resultApp = app
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &resultApp, nil
}

// InitiateDisbursement starts the first disbursement attempt for an allocated application.
func (s *FinanceService) InitiateDisbursement(appID, financeUserID string) (*domain.Disbursement, error) {
	now := s.now()
	var result domain.Disbursement
	err := s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusDisbursing); err != nil {
			return err
		}
		app.DisbursementCount++
		app.Status = domain.StatusDisbursing
		touch(&app, now)
		u.SetApplication(app)
		d := domain.Disbursement{
			ID:            s.idGen(),
			ApplicationID: appID,
			BudgetID:      app.BudgetID,
			Amount:        app.AllocatedAmount,
			Attempt:       app.DisbursementCount,
			Status:        domain.DisbursementPending,
			CreatedAt:     now,
		}
		u.SetDisbursement(d)
		u.AppendAudit(s.audit(appID, "disbursement_initiated", financeUserID,
			fmt.Sprintf("attempt %d, amount %d", d.Attempt, d.Amount)))
		result = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// CompleteDisbursement marks a pending disbursement as succeeded or failed and updates
// the budget and application accordingly.
func (s *FinanceService) CompleteDisbursement(disbursementID string, success bool, reason, financeUserID string) error {
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		d, ok := u.Disbursement(disbursementID)
		if !ok {
			return domain.ErrNotFound
		}
		if d.Status != domain.DisbursementPending {
			return fmt.Errorf("%w: disbursement is not pending", domain.ErrInvalidState)
		}
		app, ok := u.Application(d.ApplicationID)
		if !ok {
			return domain.ErrNotFound
		}
		budget, ok := u.Budget(d.BudgetID)
		if !ok {
			return domain.ErrNotFound
		}
		if success {
			d.Status = domain.DisbursementSucceeded
			d.CompletedAt = &now
			u.SetDisbursement(d)
			budget.HeldAmount -= d.Amount
			budget.DisbursedAmount += d.Amount
			u.SetBudget(budget)
			if err := domain.ValidateTransition(app.Status, domain.StatusDisbursed); err != nil {
				return err
			}
			app.Status = domain.StatusDisbursed
			touch(&app, now)
			u.SetApplication(app)
			u.AppendAudit(s.audit(app.ID, "disbursement_succeeded", financeUserID,
				fmt.Sprintf("amount %d cents", d.Amount)))
		} else {
			d.Status = domain.DisbursementFailed
			d.FailureReason = reason
			d.CompletedAt = &now
			u.SetDisbursement(d)
			if err := domain.ValidateTransition(app.Status, domain.StatusDisbursementFailed); err != nil {
				return err
			}
			app.Status = domain.StatusDisbursementFailed
			touch(&app, now)
			u.SetApplication(app)
			u.AppendAudit(s.audit(app.ID, "disbursement_failed", financeUserID, reason))
		}
		return nil
	})
}

// RetryDisbursement creates a new disbursement attempt for a failed or returned application.
// After MaxDisbursementRetries the application is automatically rejected.
func (s *FinanceService) RetryDisbursement(appID, financeUserID string) (*domain.Disbursement, error) {
	now := s.now()
	var result domain.Disbursement
	err := s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if app.Status != domain.StatusDisbursementFailed && app.Status != domain.StatusReturned {
			return fmt.Errorf("%w: application is not in a retryable state", domain.ErrInvalidState)
		}
		if app.DisbursementCount >= MaxDisbursementRetries {
			if err := domain.ValidateTransition(app.Status, domain.StatusRejected); err != nil {
				return err
			}
			app.Status = domain.StatusRejected
			app.RejectionReason = "max disbursement retries exceeded"
			touch(&app, now)
			u.SetApplication(app)
			u.AppendAudit(s.audit(appID, "rejected", financeUserID, app.RejectionReason))
			return domain.ErrMaxRetries
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusDisbursing); err != nil {
			return err
		}
		app.DisbursementCount++
		app.Status = domain.StatusDisbursing
		touch(&app, now)
		u.SetApplication(app)
		d := domain.Disbursement{
			ID:            s.idGen(),
			ApplicationID: appID,
			BudgetID:      app.BudgetID,
			Amount:        app.AllocatedAmount,
			Attempt:       app.DisbursementCount,
			Status:        domain.DisbursementPending,
			CreatedAt:     now,
		}
		u.SetDisbursement(d)
		u.AppendAudit(s.audit(appID, "disbursement_retry", financeUserID,
			fmt.Sprintf("attempt %d", d.Attempt)))
		result = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ProcessReturn handles an enterprise returning disbursed funds, triggering re-disbursement.
func (s *FinanceService) ProcessReturn(appID, enterpriseID string, amount int64) error {
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusReturned); err != nil {
			return err
		}
		if amount <= 0 || amount > app.AllocatedAmount {
			return fmt.Errorf("%w: invalid return amount", domain.ErrInvalidInput)
		}
		budget, ok := u.Budget(app.BudgetID)
		if !ok {
			return domain.ErrNotFound
		}
		budget.DisbursedAmount -= amount
		budget.HeldAmount += amount
		u.SetBudget(budget)
		app.Status = domain.StatusReturned
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "funds_returned", enterpriseID,
			fmt.Sprintf("returned %d cents", amount)))
		return nil
	})
}

// GetAuditTrail returns the audit log for an application.
func (s *FinanceService) GetAuditTrail(appID string) []domain.AuditEntry {
	return s.store.ListAudit(appID)
}
