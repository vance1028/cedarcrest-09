package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"autofund/internal/domain"
	"autofund/internal/service"
)

// Handler wires HTTP requests to the application, review, and finance services.
type Handler struct {
	apps    *service.ApplicationService
	reviews *service.ReviewService
	finance *service.FinanceService
}

func NewHandler(apps *service.ApplicationService, reviews *service.ReviewService, finance *service.FinanceService) *Handler {
	return &Handler{apps: apps, reviews: reviews, finance: finance}
}

// ---------------- JSON helpers ----------------

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func readJSON(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func errorStatus(err error) int {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrInvalidState),
		errors.Is(err, domain.ErrDuplicateReview),
		errors.Is(err, domain.ErrReviewWindowClosed),
		errors.Is(err, domain.ErrCorrectionOverdue),
		errors.Is(err, domain.ErrAlreadyExists),
		errors.Is(err, domain.ErrMaxRetries):
		return http.StatusConflict
	case errors.Is(err, domain.ErrInvalidInput):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrInsufficientBudget),
		errors.Is(err, domain.ErrBudgetExhausted):
		return http.StatusPaymentRequired
	default:
		return http.StatusInternalServerError
	}
}

func writeError(w http.ResponseWriter, err error) {
	status := errorStatus(err)
	writeJSON(w, status, map[string]string{
		"error":  err.Error(),
		"status": http.StatusText(status),
	})
}

// ---------------- Application handlers ----------------

func (h *Handler) SubmitApplication(w http.ResponseWriter, r *http.Request) {
	var req service.SubmitRequest
	if err := readJSON(r, &req); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	app, err := h.apps.Submit(req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, app)
}

func (h *Handler) ListApplications(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.apps.List())
}

func (h *Handler) GetApplication(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, err := h.apps.Get(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, app)
}

func (h *Handler) RequestCorrection(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		ReviewerID string `json:"reviewer_id"`
		DeadlineS  int    `json:"deadline_seconds"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.apps.RequestCorrection(appID, body.ReviewerID, time.Duration(body.DeadlineS)*time.Second); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "correction_required"})
}

func (h *Handler) Resubmit(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		EnterpriseID string            `json:"enterprise_id"`
		Materials    []domain.Material `json:"materials"`
		FundPlan     domain.FundPlan   `json:"fund_plan"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.apps.Resubmit(appID, body.EnterpriseID, body.Materials, body.FundPlan); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "submitted"})
}

func (h *Handler) RaiseObjection(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		EnterpriseID string `json:"enterprise_id"`
		Reason       string `json:"reason"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.apps.RaiseObjection(appID, body.EnterpriseID, body.Reason); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "objection"})
}

// ---------------- Review handlers ----------------

func (h *Handler) StartReview(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		ReviewerID string `json:"reviewer_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	review, err := h.reviews.StartReview(appID, body.ReviewerID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, review)
}

func (h *Handler) ListReviews(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	writeJSON(w, http.StatusOK, h.reviews.ListReviews(appID))
}

func (h *Handler) SubmitScore(w http.ResponseWriter, r *http.Request) {
	reviewID := r.PathValue("id")
	var body struct {
		TechnicalScore  int    `json:"technical_score"`
		EmploymentScore int    `json:"employment_score"`
		Comment         string `json:"comment"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.reviews.SubmitScore(reviewID, body.TechnicalScore, body.EmploymentScore, body.Comment); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "submitted"})
}

func (h *Handler) CloseReviewWindow(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	if err := h.reviews.CloseReviewWindow(appID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "scored"})
}

// ---------------- Finance handlers ----------------

func (h *Handler) Allocate(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		BudgetID      string `json:"budget_id"`
		FinanceUserID string `json:"finance_user_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	app, err := h.finance.Allocate(appID, body.BudgetID, body.FinanceUserID)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if app.Status == domain.StatusRejected {
		status = http.StatusPaymentRequired
	}
	writeJSON(w, status, app)
}

func (h *Handler) InitiateDisbursement(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		FinanceUserID string `json:"finance_user_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	d, err := h.finance.InitiateDisbursement(appID, body.FinanceUserID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (h *Handler) CompleteDisbursement(w http.ResponseWriter, r *http.Request) {
	disbursementID := r.PathValue("id")
	var body struct {
		Success       bool   `json:"success"`
		Reason        string `json:"reason"`
		FinanceUserID string `json:"finance_user_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.finance.CompleteDisbursement(disbursementID, body.Success, body.Reason, body.FinanceUserID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "completed"})
}

func (h *Handler) ProcessReturn(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	var body struct {
		EnterpriseID string `json:"enterprise_id"`
		Amount       int64  `json:"amount"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.finance.ProcessReturn(appID, body.EnterpriseID, body.Amount); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "returned"})
}

// ---------------- Budget handlers ----------------

func (h *Handler) CreateBudget(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Period      string `json:"period"`
		TotalAmount int64  `json:"total_amount"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	budget, err := h.finance.CreateBudget(body.Period, body.TotalAmount)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, budget)
}

func (h *Handler) ListBudgets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.finance.ListBudgets())
}

func (h *Handler) CloseBudget(w http.ResponseWriter, r *http.Request) {
	budgetID := r.PathValue("id")
	var body struct {
		FinanceUserID string `json:"finance_user_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.finance.CloseBudget(budgetID, body.FinanceUserID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "closed"})
}

func (h *Handler) CarryoverBudget(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FromBudgetID  string `json:"from_budget_id"`
		ToBudgetID    string `json:"to_budget_id"`
		FinanceUserID string `json:"finance_user_id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, errors.Join(domain.ErrInvalidInput, err))
		return
	}
	if err := h.finance.CarryoverBudget(body.FromBudgetID, body.ToBudgetID, body.FinanceUserID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "carried_over"})
}

// ---------------- Audit handler ----------------

func (h *Handler) GetAudit(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("id")
	audit := h.finance.GetAuditTrail(appID)
	writeJSON(w, http.StatusOK, audit)
}

// ---------------- Health handler ----------------

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// recoverer catches panics and logs them.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rv := recover(); rv != nil {
				log.Printf("panic: %v", rv)
				writeJSON(w, http.StatusInternalServerError, map[string]string{
					"error": "internal server error",
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// parseIntQuery parses an integer query parameter with a fallback default.
func parseIntQuery(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
