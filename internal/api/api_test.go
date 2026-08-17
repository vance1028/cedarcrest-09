package api

import (
	"autofund/internal/domain"
	"autofund/internal/service"
	"autofund/internal/store"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestHandler(t *testing.T) (*Handler, *service.ApplicationService, *service.ReviewService, *service.FinanceService) {
	t.Helper()
	s, err := store.New("")
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	clk := service.DefaultClock()
	idGen := service.DefaultIDGenerator("t")
	apps := service.NewApplicationService(s, clk, idGen)
	reviews := service.NewReviewService(s, clk, idGen)
	finance := service.NewFinanceService(s, clk, idGen)
	h := NewHandler(apps, reviews, finance)
	return h, apps, reviews, finance
}

func doRequest(t *testing.T, h http.Handler, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != nil {
		data, _ := json.Marshal(body)
		r = httptest.NewRequest(method, path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder, v interface{}) {
	t.Helper()
	if err := json.NewDecoder(w.Body).Decode(v); err != nil {
		t.Fatalf("decode body: %v (body=%s)", err, w.Body.String())
	}
}

func TestAPI_Health(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)
	w := doRequest(t, router, "GET", "/health", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	var resp map[string]string
	decodeBody(t, w, &resp)
	if resp["status"] != "ok" {
		t.Fatalf("status = %q, want ok", resp["status"])
	}
}

func TestAPI_FullFlow(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)

	// Create budget
	w := doRequest(t, router, "POST", "/api/budgets", map[string]interface{}{
		"period": "2026-Q3", "total_amount": 500_000_00,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create budget: %d %s", w.Code, w.Body.String())
	}
	var budget domain.BudgetPool
	decodeBody(t, w, &budget)

	// Submit application
	w = doRequest(t, router, "POST", "/api/applications", map[string]interface{}{
		"enterprise_id":         "ent-1",
		"enterprise_type":       "vehicle_manufacturer",
		"project_name":          "EV Platform",
		"materials":             []map[string]string{{"name": "spec.pdf", "type": "pdf"}},
		"fund_plan":             map[string]interface{}{"requested_amount": 100_000_00},
		"review_window_seconds": 86400,
		"min_reviewers":         2,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("submit app: %d %s", w.Code, w.Body.String())
	}
	var app domain.Application
	decodeBody(t, w, &app)

	// Start reviews
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/reviews", map[string]string{"reviewer_id": "rev-A"})
	if w.Code != http.StatusCreated {
		t.Fatalf("start review A: %d %s", w.Code, w.Body.String())
	}
	var r1 domain.Review
	decodeBody(t, w, &r1)

	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/reviews", map[string]string{"reviewer_id": "rev-B"})
	if w.Code != http.StatusCreated {
		t.Fatalf("start review B: %d %s", w.Code, w.Body.String())
	}
	var r2 domain.Review
	decodeBody(t, w, &r2)

	// Submit scores
	w = doRequest(t, router, "POST", "/api/reviews/"+r1.ID+"/score", map[string]interface{}{
		"technical_score": 90, "employment_score": 85, "comment": "good",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("score r1: %d %s", w.Code, w.Body.String())
	}
	w = doRequest(t, router, "POST", "/api/reviews/"+r2.ID+"/score", map[string]interface{}{
		"technical_score": 80, "employment_score": 75, "comment": "ok",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("score r2: %d %s", w.Code, w.Body.String())
	}

	// Check app is scored
	w = doRequest(t, router, "GET", "/api/applications/"+app.ID, nil)
	decodeBody(t, w, &app)
	if app.Status != domain.StatusScored {
		t.Fatalf("status = %s, want scored", app.Status)
	}

	// Allocate
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/allocate", map[string]string{
		"budget_id": budget.ID, "finance_user_id": "fin-user",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("allocate: %d %s", w.Code, w.Body.String())
	}
	decodeBody(t, w, &app)
	if app.Status != domain.StatusAllocated {
		t.Fatalf("status = %s, want allocated", app.Status)
	}

	// Disburse
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/disburse", map[string]string{"finance_user_id": "fin-user"})
	if w.Code != http.StatusCreated {
		t.Fatalf("disburse: %d %s", w.Code, w.Body.String())
	}
	var disb domain.Disbursement
	decodeBody(t, w, &disb)

	// Complete disbursement (success)
	w = doRequest(t, router, "POST", "/api/disbursements/"+disb.ID+"/complete", map[string]interface{}{
		"success": true, "reason": "", "finance_user_id": "fin-user",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("complete disb: %d %s", w.Code, w.Body.String())
	}

	// Verify disbursed
	w = doRequest(t, router, "GET", "/api/applications/"+app.ID, nil)
	decodeBody(t, w, &app)
	if app.Status != domain.StatusDisbursed {
		t.Fatalf("status = %s, want disbursed", app.Status)
	}

	// Check audit trail
	w = doRequest(t, router, "GET", "/api/applications/"+app.ID+"/audit", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("audit: %d %s", w.Code, w.Body.String())
	}
	var entries []domain.AuditEntry
	decodeBody(t, w, &entries)
	if len(entries) < 5 {
		t.Fatalf("audit entries = %d, want >= 5", len(entries))
	}
}

func TestAPI_StateTransitionErrors(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)

	// Submit app
	w := doRequest(t, router, "POST", "/api/applications", map[string]interface{}{
		"enterprise_id": "ent-1", "enterprise_type": "vehicle_manufacturer",
		"project_name": "Test", "materials": []map[string]string{{"name": "spec"}},
		"fund_plan":             map[string]interface{}{"requested_amount": 100_00},
		"review_window_seconds": 86400, "min_reviewers": 2,
	})
	var app domain.Application
	decodeBody(t, w, &app)

	// Try to allocate before scoring → conflict
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/allocate", map[string]string{
		"budget_id": "x", "finance_user_id": "f",
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("allocate before score: %d, want %d", w.Code, http.StatusConflict)
	}

	// Get non-existent app → 404
	w = doRequest(t, router, "GET", "/api/applications/nope", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("get missing: %d, want %d", w.Code, http.StatusNotFound)
	}

	// Invalid input (missing enterprise_id)
	w = doRequest(t, router, "POST", "/api/applications", map[string]interface{}{
		"project_name": "NoEnt", "enterprise_type": "vehicle_manufacturer",
		"materials": []map[string]string{{"name": "spec"}},
		"fund_plan": map[string]interface{}{"requested_amount": 100_00},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad input: %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestAPI_CorrectionAndReturnFlow(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)

	// Create budget
	w := doRequest(t, router, "POST", "/api/budgets", map[string]interface{}{
		"period": "2026-Q3", "total_amount": 500_000_00,
	})
	var budget domain.BudgetPool
	decodeBody(t, w, &budget)

	// Submit app
	w = doRequest(t, router, "POST", "/api/applications", map[string]interface{}{
		"enterprise_id": "ent-1", "enterprise_type": "battery_supplier",
		"project_name": "Battery", "materials": []map[string]string{{"name": "spec"}},
		"fund_plan":             map[string]interface{}{"requested_amount": 50_000_00},
		"review_window_seconds": int64(86400), "min_reviewers": 1,
	})
	var app domain.Application
	decodeBody(t, w, &app)

	// Request correction
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/correction", map[string]interface{}{
		"reviewer_id": "rev-1", "deadline_seconds": 3600,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("correction: %d %s", w.Code, w.Body.String())
	}

	// Resubmit corrected materials
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/resubmit", map[string]interface{}{
		"enterprise_id": "ent-1",
		"materials":     []map[string]string{{"name": "v2.pdf", "type": "pdf"}},
		"fund_plan":     map[string]interface{}{"requested_amount": 50_000_00},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("resubmit: %d %s", w.Code, w.Body.String())
	}

	// Review and score
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/reviews", map[string]string{"reviewer_id": "rev-A"})
	var rev domain.Review
	decodeBody(t, w, &rev)
	w = doRequest(t, router, "POST", "/api/reviews/"+rev.ID+"/score", map[string]interface{}{
		"technical_score": 85, "employment_score": 80,
	})

	// Allocate, disburse, complete
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/allocate", map[string]string{
		"budget_id": budget.ID, "finance_user_id": "f",
	})
	decodeBody(t, w, &app)
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/disburse", map[string]string{"finance_user_id": "f"})
	var disb domain.Disbursement
	decodeBody(t, w, &disb)
	w = doRequest(t, router, "POST", "/api/disbursements/"+disb.ID+"/complete", map[string]interface{}{
		"success": true, "finance_user_id": "f",
	})

	// Return funds
	w = doRequest(t, router, "POST", "/api/applications/"+app.ID+"/return", map[string]interface{}{
		"enterprise_id": "ent-1", "amount": app.AllocatedAmount,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("return: %d %s", w.Code, w.Body.String())
	}

	// Verify status is returned
	w = doRequest(t, router, "GET", "/api/applications/"+app.ID, nil)
	decodeBody(t, w, &app)
	if app.Status != domain.StatusReturned {
		t.Fatalf("status = %s, want returned", app.Status)
	}
}

func TestAPI_PanicRecovery(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)

	// Send malformed JSON to trigger a potential panic in decode
	w := doRequestRaw(t, router, "POST", "/api/applications", strings.NewReader("{bad json"))
	if w.Code != http.StatusBadRequest && w.Code != http.StatusInternalServerError {
		t.Fatalf("malformed: %d, want 400 or 500", w.Code)
	}
}

func doRequestRaw(t *testing.T, h http.Handler, method, path string, body *strings.Reader) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAPI_BudgetCarryover(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	router := NewRouter(h)

	w := doRequest(t, router, "POST", "/api/budgets", map[string]interface{}{"period": "2026-Q3", "total_amount": 100_000_00})
	var b1 domain.BudgetPool
	decodeBody(t, w, &b1)

	w = doRequest(t, router, "POST", "/api/budgets", map[string]interface{}{"period": "2026-Q4", "total_amount": 50_000_00})
	var b2 domain.BudgetPool
	decodeBody(t, w, &b2)

	// Close b1 then carryover
	w = doRequest(t, router, "POST", "/api/budgets/"+b1.ID+"/close", map[string]string{"finance_user_id": "f"})
	if w.Code != http.StatusOK {
		t.Fatalf("close: %d %s", w.Code, w.Body.String())
	}
	w = doRequest(t, router, "POST", "/api/budgets/carryover", map[string]string{
		"from_budget_id": b1.ID, "to_budget_id": b2.ID, "finance_user_id": "f",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("carryover: %d %s", w.Code, w.Body.String())
	}

	// Verify b2 has carryover
	w = doRequest(t, router, "GET", "/api/budgets", nil)
	var budgets []domain.BudgetPool
	decodeBody(t, w, &budgets)
	for _, b := range budgets {
		if b.ID == b2.ID && b.CarryoverAmount != 100_000_00 {
			t.Fatalf("b2 carryover = %d, want %d", b.CarryoverAmount, 100_000_00)
		}
	}
}
