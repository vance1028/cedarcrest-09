package domain

import (
	"errors"
	"time"
)

// EnterpriseType identifies the category of enterprise in the fund program.
type EnterpriseType string

const (
	EnterpriseVehicleManufacturer EnterpriseType = "vehicle_manufacturer"
	EnterpriseBatterySupplier     EnterpriseType = "battery_supplier"
	EnterprisePartsSupplier       EnterpriseType = "parts_supplier"
)

// ApplicationStatus represents the lifecycle state of a fund application.
type ApplicationStatus string

const (
	StatusDraft              ApplicationStatus = "draft"
	StatusSubmitted          ApplicationStatus = "submitted"
	StatusUnderReview        ApplicationStatus = "under_review"
	StatusCorrectionRequired ApplicationStatus = "correction_required"
	StatusScored             ApplicationStatus = "scored"
	StatusObjection          ApplicationStatus = "objection"
	StatusAllocated          ApplicationStatus = "allocated"
	StatusDisbursing         ApplicationStatus = "disbursing"
	StatusDisbursed          ApplicationStatus = "disbursed"
	StatusDisbursementFailed ApplicationStatus = "disbursement_failed"
	StatusReturned           ApplicationStatus = "returned"
	StatusRejected           ApplicationStatus = "rejected"
	StatusClosed             ApplicationStatus = "closed"
)

// ReviewStatus represents the state of an individual review.
type ReviewStatus string

const (
	ReviewInProgress ReviewStatus = "in_progress"
	ReviewSubmitted  ReviewStatus = "submitted"
	ReviewWithdrawn  ReviewStatus = "withdrawn"
)

// DisbursementStatus represents the state of a fund disbursement attempt.
type DisbursementStatus string

const (
	DisbursementPending   DisbursementStatus = "pending"
	DisbursementSucceeded DisbursementStatus = "succeeded"
	DisbursementFailed    DisbursementStatus = "failed"
	DisbursementReturned  DisbursementStatus = "returned"
)

// BudgetStatus represents whether a budget pool accepts new allocations.
type BudgetStatus string

const (
	BudgetOpen   BudgetStatus = "open"
	BudgetClosed BudgetStatus = "closed"
)

// Material represents a supporting document submitted with an application.
type Material struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	Checksum string `json:"checksum"`
}

// Milestone represents a planned use of funds within a fund plan.
type Milestone struct {
	Name        string `json:"name"`
	Amount      int64  `json:"amount"`
	Description string `json:"description"`
}

// FundPlan describes how the enterprise intends to use the requested funds.
type FundPlan struct {
	RequestedAmount int64       `json:"requested_amount"`
	Milestones      []Milestone `json:"milestones"`
	Description     string      `json:"description"`
}

// Application is the central entity linking enterprises, reviews, and disbursements.
type Application struct {
	ID                 string            `json:"id"`
	EnterpriseID       string            `json:"enterprise_id"`
	EnterpriseType     EnterpriseType    `json:"enterprise_type"`
	ProjectName        string            `json:"project_name"`
	Materials          []Material        `json:"materials"`
	FundPlan           FundPlan          `json:"fund_plan"`
	Status             ApplicationStatus `json:"status"`
	AllocatedAmount    int64             `json:"allocated_amount"`
	BudgetID           string            `json:"budget_id,omitempty"`
	ReviewWindowEnd    *time.Time        `json:"review_window_end,omitempty"`
	CorrectionDeadline *time.Time        `json:"correction_deadline,omitempty"`
	ObjectionReason    string            `json:"objection_reason,omitempty"`
	RejectionReason    string            `json:"rejection_reason,omitempty"`
	MinReviewers       int               `json:"min_reviewers"`
	DisbursementCount  int               `json:"disbursement_count"`
	Version            int               `json:"version"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// Clone returns a deep copy of the application.
func (a Application) Clone() Application {
	cp := a
	if a.Materials != nil {
		cp.Materials = make([]Material, len(a.Materials))
		copy(cp.Materials, a.Materials)
	}
	if a.FundPlan.Milestones != nil {
		cp.FundPlan.Milestones = make([]Milestone, len(a.FundPlan.Milestones))
		copy(cp.FundPlan.Milestones, a.FundPlan.Milestones)
	}
	if a.ReviewWindowEnd != nil {
		t := *a.ReviewWindowEnd
		cp.ReviewWindowEnd = &t
	}
	if a.CorrectionDeadline != nil {
		t := *a.CorrectionDeadline
		cp.CorrectionDeadline = &t
	}
	return cp
}

// Review represents a reviewer's assessment of an application.
type Review struct {
	ID              string       `json:"id"`
	ApplicationID   string       `json:"application_id"`
	ReviewerID      string       `json:"reviewer_id"`
	TechnicalScore  int          `json:"technical_score"`
	EmploymentScore int          `json:"employment_score"`
	Comment         string       `json:"comment"`
	Status          ReviewStatus `json:"status"`
	CreatedAt       time.Time    `json:"created_at"`
	SubmittedAt     *time.Time   `json:"submitted_at,omitempty"`
}

// Disbursement represents a single attempt to transfer allocated funds.
type Disbursement struct {
	ID            string             `json:"id"`
	ApplicationID string             `json:"application_id"`
	BudgetID      string             `json:"budget_id"`
	Amount        int64              `json:"amount"`
	Attempt       int                `json:"attempt"`
	Status        DisbursementStatus `json:"status"`
	FailureReason string             `json:"failure_reason,omitempty"`
	CreatedAt     time.Time          `json:"created_at"`
	CompletedAt   *time.Time         `json:"completed_at,omitempty"`
}

// BudgetPool represents the funds available for a given budget period.
type BudgetPool struct {
	ID               string       `json:"id"`
	Period           string       `json:"period"`
	TotalAmount      int64        `json:"total_amount"`
	HeldAmount       int64        `json:"held_amount"`
	DisbursedAmount  int64        `json:"disbursed_amount"`
	CarryoverAmount  int64        `json:"carryover_amount"`
	CarriedOutAmount int64        `json:"carried_out_amount"`
	Status           BudgetStatus `json:"status"`
	CreatedAt        time.Time    `json:"created_at"`
}

// Available returns the amount still available for new allocations.
func (b BudgetPool) Available() int64 {
	return b.TotalAmount + b.CarryoverAmount - b.HeldAmount - b.DisbursedAmount - b.CarriedOutAmount
}

// AuditEntry records a state change for traceability.
type AuditEntry struct {
	ID            string    `json:"id"`
	ApplicationID string    `json:"application_id"`
	Action        string    `json:"action"`
	Actor         string    `json:"actor"`
	Detail        string    `json:"detail"`
	Timestamp     time.Time `json:"timestamp"`
}

// Sentinel errors for domain-level failure conditions.
var (
	ErrNotFound           = errors.New("entity not found")
	ErrInvalidState       = errors.New("invalid state transition")
	ErrInvalidInput       = errors.New("invalid input")
	ErrInsufficientBudget = errors.New("insufficient budget")
	ErrBudgetExhausted    = errors.New("budget pool exhausted")
	ErrDuplicateReview    = errors.New("duplicate review by same reviewer")
	ErrReviewWindowClosed = errors.New("review window has closed")
	ErrCorrectionOverdue  = errors.New("correction deadline has passed")
	ErrAlreadyExists      = errors.New("entity already exists")
	ErrMaxRetries         = errors.New("maximum disbursement retries exceeded")
)
