package api

import "net/http"

// NewRouter builds the HTTP mux with all routes registered.
func NewRouter(h *Handler) http.Handler {
	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /health", h.Health)

	// Applications
	mux.HandleFunc("POST /api/applications", h.SubmitApplication)
	mux.HandleFunc("GET /api/applications", h.ListApplications)
	mux.HandleFunc("GET /api/applications/{id}", h.GetApplication)
	mux.HandleFunc("POST /api/applications/{id}/correction", h.RequestCorrection)
	mux.HandleFunc("POST /api/applications/{id}/resubmit", h.Resubmit)
	mux.HandleFunc("POST /api/applications/{id}/objection", h.RaiseObjection)
	mux.HandleFunc("GET /api/applications/{id}/audit", h.GetAudit)

	// Reviews
	mux.HandleFunc("POST /api/applications/{id}/reviews", h.StartReview)
	mux.HandleFunc("GET /api/applications/{id}/reviews", h.ListReviews)
	mux.HandleFunc("POST /api/reviews/{id}/score", h.SubmitScore)
	mux.HandleFunc("POST /api/applications/{id}/close-review", h.CloseReviewWindow)

	// Finance
	mux.HandleFunc("POST /api/applications/{id}/allocate", h.Allocate)
	mux.HandleFunc("POST /api/applications/{id}/disburse", h.InitiateDisbursement)
	mux.HandleFunc("POST /api/disbursements/{id}/complete", h.CompleteDisbursement)
	mux.HandleFunc("POST /api/applications/{id}/return", h.ProcessReturn)

	// Budgets
	mux.HandleFunc("POST /api/budgets", h.CreateBudget)
	mux.HandleFunc("GET /api/budgets", h.ListBudgets)
	mux.HandleFunc("POST /api/budgets/{id}/close", h.CloseBudget)
	mux.HandleFunc("POST /api/budgets/carryover", h.CarryoverBudget)

	return recoverer(mux)
}
