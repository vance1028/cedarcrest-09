package service

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"autofund/internal/domain"
	"autofund/internal/store"
)

func testClock() Clock {
	t0 := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	var ticks int64
	return func() time.Time {
		ticks++
		return t0.Add(time.Duration(ticks) * time.Second)
	}
}

func testIDGen(prefix string) IDGenerator {
	var n int64
	return func() string {
		n++
		return fmt.Sprintf("%s-%d", prefix, n)
	}
}

func newTestServices(t *testing.T) (*store.Store, *ApplicationService, *ReviewService, *FinanceService) {
	t.Helper()
	s, err := store.New("")
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	clk := testClock()
	apps := NewApplicationService(s, clk, testIDGen("app"))
	reviews := NewReviewService(s, clk, testIDGen("rev"))
	finance := NewFinanceService(s, clk, testIDGen("fin"))
	return s, apps, reviews, finance
}

func submitApp(t *testing.T, apps *ApplicationService) *domain.Application {
	t.Helper()
	app, err := apps.Submit(SubmitRequest{
		EnterpriseID:        "ent-1",
		EnterpriseType:      domain.EnterpriseVehicleManufacturer,
		ProjectName:         "EV Platform",
		Materials:           []domain.Material{{Name: "spec.pdf", Type: "pdf"}},
		FundPlan:            domain.FundPlan{RequestedAmount: 1_000_00, Description: "battery line"},
		ReviewWindowSeconds: 86400,
		MinReviewers:        2,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	return app
}

func TestApplicationService_SubmitValidation(t *testing.T) {
	_, apps, _, _ := newTestServices(t)
	tests := []struct {
		name string
		req  SubmitRequest
		err  error
	}{
		{"missing enterprise", SubmitRequest{ProjectName: "x", EnterpriseType: domain.EnterpriseVehicleManufacturer, Materials: []domain.Material{{}}, FundPlan: domain.FundPlan{RequestedAmount: 100}}, domain.ErrInvalidInput},
		{"missing project", SubmitRequest{EnterpriseID: "e", EnterpriseType: domain.EnterpriseVehicleManufacturer, Materials: []domain.Material{{}}, FundPlan: domain.FundPlan{RequestedAmount: 100}}, domain.ErrInvalidInput},
		{"bad type", SubmitRequest{EnterpriseID: "e", ProjectName: "x", EnterpriseType: "bogus", Materials: []domain.Material{{}}, FundPlan: domain.FundPlan{RequestedAmount: 100}}, domain.ErrInvalidInput},
		{"no materials", SubmitRequest{EnterpriseID: "e", ProjectName: "x", EnterpriseType: domain.EnterpriseVehicleManufacturer, FundPlan: domain.FundPlan{RequestedAmount: 100}}, domain.ErrInvalidInput},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := apps.Submit(tc.req)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestApplicationService_CorrectionFlow(t *testing.T) {
	_, apps, _, _ := newTestServices(t)
	app := submitApp(t, apps)

	if err := apps.RequestCorrection(app.ID, "rev-1", 1*time.Hour); err != nil {
		t.Fatalf("RequestCorrection: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusCorrectionRequired {
		t.Fatalf("status = %s, want correction_required", got.Status)
	}
	if got.CorrectionDeadline == nil {
		t.Fatal("deadline is nil")
	}
	if err := apps.Resubmit(app.ID, "ent-1", []domain.Material{{Name: "v2.pdf"}}, domain.FundPlan{RequestedAmount: 900_00}); err != nil {
		t.Fatalf("Resubmit: %v", err)
	}
	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusSubmitted {
		t.Fatalf("status = %s, want submitted", got.Status)
	}
	if got.CorrectionDeadline != nil {
		t.Fatal("deadline should be nil after resubmit")
	}
}

func TestApplicationService_OverdueCorrectionRejected(t *testing.T) {
	_, apps, _, _ := newTestServices(t)
	app := submitApp(t, apps)
	// The test clock advances 1 second per call, so a 1-second deadline
	// will be exceeded by the time ListOverdueCorrections is invoked.
	if err := apps.RequestCorrection(app.ID, "rev-1", 1*time.Second); err != nil {
		t.Fatalf("RequestCorrection: %v", err)
	}
	overdue := apps.ListOverdueCorrections()
	if len(overdue) != 1 {
		t.Fatalf("overdue = %d, want 1", len(overdue))
	}
	if err := apps.RejectOverdue(app.ID); err != nil {
		t.Fatalf("RejectOverdue: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusRejected {
		t.Fatalf("status = %s, want rejected", got.Status)
	}
}

func TestReviewService_ConcurrentScoring(t *testing.T) {
	_, apps, reviews, _ := newTestServices(t)
	app := submitApp(t, apps)

	r1, err := reviews.StartReview(app.ID, "reviewer-A")
	if err != nil {
		t.Fatalf("StartReview A: %v", err)
	}
	r2, err := reviews.StartReview(app.ID, "reviewer-B")
	if err != nil {
		t.Fatalf("StartReview B: %v", err)
	}
	if err := reviews.SubmitScore(r1.ID, 85, 90, "good"); err != nil {
		t.Fatalf("SubmitScore r1: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusUnderReview {
		t.Fatalf("status = %s, want under_review (only 1 of 2)", got.Status)
	}
	if err := reviews.SubmitScore(r2.ID, 80, 75, "ok"); err != nil {
		t.Fatalf("SubmitScore r2: %v", err)
	}
	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusScored {
		t.Fatalf("status = %s, want scored", got.Status)
	}
	avg := AverageScore(reviews.ListReviews(app.ID))
	if avg < 80 || avg > 85 {
		t.Fatalf("avg = %.1f, want ~82.5", avg)
	}
}

func TestReviewService_DuplicateReviewer(t *testing.T) {
	_, apps, reviews, _ := newTestServices(t)
	app := submitApp(t, apps)
	if _, err := reviews.StartReview(app.ID, "reviewer-A"); err != nil {
		t.Fatalf("StartReview A: %v", err)
	}
	_, err := reviews.StartReview(app.ID, "reviewer-A")
	if !errors.Is(err, domain.ErrDuplicateReview) {
		t.Fatalf("err = %v, want ErrDuplicateReview", err)
	}
}

func TestReviewService_ConcurrentStartNoDuplicate(t *testing.T) {
	_, apps, reviews, _ := newTestServices(t)
	app := submitApp(t, apps)

	var wg sync.WaitGroup
	var success, fail int64
	var mu sync.Mutex
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := reviews.StartReview(app.ID, "same-reviewer")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fail++
			} else {
				success++
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("success = %d, want 1", success)
	}
	if fail != 9 {
		t.Fatalf("fail = %d, want 9", fail)
	}
}

func TestFinanceService_AllocateAndDisburse(t *testing.T) {
	_, apps, reviews, finance := newTestServices(t)
	app := submitApp(t, apps)
	r1, _ := reviews.StartReview(app.ID, "rev-A")
	r2, _ := reviews.StartReview(app.ID, "rev-B")
	reviews.SubmitScore(r1.ID, 90, 85, "")
	reviews.SubmitScore(r2.ID, 80, 75, "")

	budget, err := finance.CreateBudget("2026-Q3", 500_000_00)
	if err != nil {
		t.Fatalf("CreateBudget: %v", err)
	}
	allocated, err := finance.Allocate(app.ID, budget.ID, "fin-user")
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if allocated.Status != domain.StatusAllocated {
		t.Fatalf("status = %s, want allocated", allocated.Status)
	}
	if allocated.AllocatedAmount <= 0 {
		t.Fatalf("allocated = %d, want > 0", allocated.AllocatedAmount)
	}

	disb, err := finance.InitiateDisbursement(app.ID, "fin-user")
	if err != nil {
		t.Fatalf("InitiateDisbursement: %v", err)
	}
	if err := finance.CompleteDisbursement(disb.ID, true, "", "fin-user"); err != nil {
		t.Fatalf("CompleteDisbursement: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusDisbursed {
		t.Fatalf("status = %s, want disbursed", got.Status)
	}
	b, _ := finance.GetBudget(budget.ID)
	if b.DisbursedAmount != allocated.AllocatedAmount {
		t.Fatalf("disbursed = %d, want %d", b.DisbursedAmount, allocated.AllocatedAmount)
	}
	if b.HeldAmount != 0 {
		t.Fatalf("held = %d, want 0", b.HeldAmount)
	}
}

func TestFinanceService_InsufficientBudget(t *testing.T) {
	_, apps, reviews, finance := newTestServices(t)
	app := submitApp(t, apps)
	r1, _ := reviews.StartReview(app.ID, "rev-A")
	r2, _ := reviews.StartReview(app.ID, "rev-B")
	reviews.SubmitScore(r1.ID, 90, 85, "")
	reviews.SubmitScore(r2.ID, 80, 75, "")

	budget, _ := finance.CreateBudget("2026-Q3", 1_00)
	allocated, err := finance.Allocate(app.ID, budget.ID, "fin-user")
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if allocated.Status != domain.StatusAllocated {
		t.Fatalf("status = %s, want allocated (partial)", allocated.Status)
	}
	if allocated.AllocatedAmount != 1_00 {
		t.Fatalf("allocated = %d, want %d (partial from small budget)", allocated.AllocatedAmount, 1_00)
	}
}

func TestFinanceService_DisbursementFailureAndRetry(t *testing.T) {
	_, apps, reviews, finance := newTestServices(t)
	app := submitApp(t, apps)
	r1, _ := reviews.StartReview(app.ID, "rev-A")
	r2, _ := reviews.StartReview(app.ID, "rev-B")
	reviews.SubmitScore(r1.ID, 90, 85, "")
	reviews.SubmitScore(r2.ID, 80, 75, "")

	budget, _ := finance.CreateBudget("2026-Q3", 500_000_00)
	finance.Allocate(app.ID, budget.ID, "fin-user")

	disb, _ := finance.InitiateDisbursement(app.ID, "fin-user")
	if err := finance.CompleteDisbursement(disb.ID, false, "bank transfer rejected", "fin-user"); err != nil {
		t.Fatalf("CompleteDisbursement fail: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusDisbursementFailed {
		t.Fatalf("status = %s, want disbursement_failed", got.Status)
	}

	retry, err := finance.RetryDisbursement(app.ID, "fin-user")
	if err != nil {
		t.Fatalf("RetryDisbursement: %v", err)
	}
	if retry.Attempt != 2 {
		t.Fatalf("attempt = %d, want 2", retry.Attempt)
	}
	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursing {
		t.Fatalf("status = %s, want disbursing", got.Status)
	}
}

func TestFinanceService_ProcessReturnAndRediSburse(t *testing.T) {
	_, apps, reviews, finance := newTestServices(t)
	app := submitApp(t, apps)
	r1, _ := reviews.StartReview(app.ID, "rev-A")
	r2, _ := reviews.StartReview(app.ID, "rev-B")
	reviews.SubmitScore(r1.ID, 90, 85, "")
	reviews.SubmitScore(r2.ID, 80, 75, "")

	budget, _ := finance.CreateBudget("2026-Q3", 500_000_00)
	allocated, _ := finance.Allocate(app.ID, budget.ID, "fin-user")
	disb, _ := finance.InitiateDisbursement(app.ID, "fin-user")
	finance.CompleteDisbursement(disb.ID, true, "", "fin-user")

	if err := finance.ProcessReturn(app.ID, "ent-1", allocated.AllocatedAmount); err != nil {
		t.Fatalf("ProcessReturn: %v", err)
	}
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusReturned {
		t.Fatalf("status = %s, want returned", got.Status)
	}
	b, _ := finance.GetBudget(budget.ID)
	if b.DisbursedAmount != 0 {
		t.Fatalf("disbursed = %d, want 0 after return", b.DisbursedAmount)
	}
	if b.HeldAmount != allocated.AllocatedAmount {
		t.Fatalf("held = %d, want %d (re-held for re-disbursement)", b.HeldAmount, allocated.AllocatedAmount)
	}

	retry, err := finance.RetryDisbursement(app.ID, "fin-user")
	if err != nil {
		t.Fatalf("RetryDisbursement after return: %v", err)
	}
	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursing {
		t.Fatalf("status = %s, want disbursing", got.Status)
	}
	finance.CompleteDisbursement(retry.ID, true, "", "fin-user")
	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursed {
		t.Fatalf("status = %s, want disbursed", got.Status)
	}
}

func TestFinanceService_BudgetExhaustion(t *testing.T) {
	_, apps, reviews, finance := newTestServices(t)
	app1 := submitApp(t, apps)
	r1, _ := reviews.StartReview(app1.ID, "rev-A")
	r2, _ := reviews.StartReview(app1.ID, "rev-B")
	reviews.SubmitScore(r1.ID, 90, 85, "")
	reviews.SubmitScore(r2.ID, 80, 75, "")

	budget, _ := finance.CreateBudget("2026-Q3", 100_00)
	// First allocation consumes the entire small budget (partial)
	alloc1, err := finance.Allocate(app1.ID, budget.ID, "fin-user")
	if err != nil {
		t.Fatalf("Allocate app1: %v", err)
	}
	if alloc1.Status != domain.StatusAllocated {
		t.Fatalf("app1 status = %s, want allocated", alloc1.Status)
	}
	if alloc1.AllocatedAmount != 100_00 {
		t.Fatalf("app1 allocated = %d, want %d (capped at available)", alloc1.AllocatedAmount, 100_00)
	}
	// Submit a second application and exhaust remaining budget
	app2, err := apps.Submit(SubmitRequest{
		EnterpriseID: "ent-2", EnterpriseType: domain.EnterpriseBatterySupplier,
		ProjectName: "Battery Plant", Materials: []domain.Material{{Name: "spec"}},
		FundPlan: domain.FundPlan{RequestedAmount: 1_000_00}, ReviewWindowSeconds: 86400, MinReviewers: 2,
	})
	if err != nil {
		t.Fatalf("Submit app2: %v", err)
	}
	r3, _ := reviews.StartReview(app2.ID, "rev-C")
	r4, _ := reviews.StartReview(app2.ID, "rev-D")
	reviews.SubmitScore(r3.ID, 95, 90, "")
	reviews.SubmitScore(r4.ID, 85, 80, "")
	alloc2, err := finance.Allocate(app2.ID, budget.ID, "fin-user")
	if err != nil {
		t.Fatalf("Allocate app2: %v", err)
	}
	if alloc2.Status != domain.StatusRejected {
		t.Fatalf("app2 status = %s, want rejected (budget exhausted)", alloc2.Status)
	}
}

func TestFinanceService_CarryoverBudget(t *testing.T) {
	_, _, _, finance := newTestServices(t)
	b1, _ := finance.CreateBudget("2026-Q3", 100_000_00)
	b2, _ := finance.CreateBudget("2026-Q4", 200_000_00)
	finance.CloseBudget(b1.ID, "fin-user")
	if err := finance.CarryoverBudget(b1.ID, b2.ID, "fin-user"); err != nil {
		t.Fatalf("CarryoverBudget: %v", err)
	}
	got2, _ := finance.GetBudget(b2.ID)
	if got2.CarryoverAmount != 100_000_00 {
		t.Fatalf("carryover = %d, want %d", got2.CarryoverAmount, 100_000_00)
	}
	got1, _ := finance.GetBudget(b1.ID)
	if got1.Available() != 0 {
		t.Fatalf("b1 available = %d, want 0 after carryover", got1.Available())
	}
	avail := got2.Available()
	if avail != 300_000_00 {
		t.Fatalf("b2 available = %d, want %d", avail, 300_000_00)
	}
}
