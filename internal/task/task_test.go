package task

import (
	"testing"
	"time"

	"autofund/internal/domain"
	"autofund/internal/service"
	"autofund/internal/store"
)

func newTestScheduler(t *testing.T) (*Scheduler, *store.Store, *service.ApplicationService, *service.ReviewService, *service.FinanceService, service.Clock) {
	t.Helper()
	s, err := store.New("")
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	t0 := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	var ticks int64
	clk := func() time.Time {
		ticks++
		return t0.Add(time.Duration(ticks) * time.Second)
	}
	apps := service.NewApplicationService(s, clk, service.DefaultIDGenerator("app"))
	reviews := service.NewReviewService(s, clk, service.DefaultIDGenerator("rev"))
	finance := service.NewFinanceService(s, clk, service.DefaultIDGenerator("fin"))
	sched := NewScheduler(s, apps, reviews, finance, clk, time.Hour)
	return sched, s, apps, reviews, finance, clk
}

func submitAndScore(t *testing.T, apps *service.ApplicationService, reviews *service.ReviewService, minReviewers int) *domain.Application {
	t.Helper()
	app, err := apps.Submit(service.SubmitRequest{
		EnterpriseID: "ent-1", EnterpriseType: domain.EnterpriseVehicleManufacturer,
		ProjectName: "EV", Materials: []domain.Material{{Name: "spec.pdf"}},
		FundPlan: domain.FundPlan{RequestedAmount: 100_000_00}, ReviewWindowSeconds: 86400,
		MinReviewers: minReviewers,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	for i := 0; i < minReviewers; i++ {
		rev, err := reviews.StartReview(app.ID, "rev-"+string(rune('A'+i)))
		if err != nil {
			t.Fatalf("StartReview: %v", err)
		}
		if err := reviews.SubmitScore(rev.ID, 85, 80, ""); err != nil {
			t.Fatalf("SubmitScore: %v", err)
		}
	}
	return app
}

func TestScheduler_OverdueCorrectionAutoReject(t *testing.T) {
	sched, _, apps, _, _, _ := newTestScheduler(t)
	app, err := apps.Submit(service.SubmitRequest{
		EnterpriseID: "ent-1", EnterpriseType: domain.EnterpriseVehicleManufacturer,
		ProjectName: "EV", Materials: []domain.Material{{Name: "spec.pdf"}},
		FundPlan: domain.FundPlan{RequestedAmount: 100_000_00}, ReviewWindowSeconds: 86400,
		MinReviewers: 2,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	// Request correction with a 1-second deadline; the test clock advances
	// 1 second per call so the deadline will be exceeded when Tick runs.
	if err := apps.RequestCorrection(app.ID, "rev-1", 1*time.Second); err != nil {
		t.Fatalf("RequestCorrection: %v", err)
	}
	sched.Tick()
	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusRejected {
		t.Fatalf("status = %s, want rejected", got.Status)
	}
}

func TestScheduler_FailedDisbursementAutoRetry(t *testing.T) {
	sched, _, apps, reviews, finance, _ := newTestScheduler(t)
	app := submitAndScore(t, apps, reviews, 2)
	budget, _ := finance.CreateBudget("2026-Q3", 500_000_00)
	finance.Allocate(app.ID, budget.ID, "fin-user")
	disb, _ := finance.InitiateDisbursement(app.ID, "fin-user")
	finance.CompleteDisbursement(disb.ID, false, "bank error", "fin-user")

	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusDisbursementFailed {
		t.Fatalf("pre-tick status = %s, want disbursement_failed", got.Status)
	}

	sched.Tick()

	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursing {
		t.Fatalf("post-tick status = %s, want disbursing", got.Status)
	}
	if got.DisbursementCount != 2 {
		t.Fatalf("disbursement count = %d, want 2", got.DisbursementCount)
	}
}

func TestScheduler_ReturnedAutoRedisburse(t *testing.T) {
	sched, _, apps, reviews, finance, _ := newTestScheduler(t)
	app := submitAndScore(t, apps, reviews, 2)
	budget, _ := finance.CreateBudget("2026-Q3", 500_000_00)
	allocated, _ := finance.Allocate(app.ID, budget.ID, "fin-user")
	disb, _ := finance.InitiateDisbursement(app.ID, "fin-user")
	finance.CompleteDisbursement(disb.ID, true, "", "fin-user")
	finance.ProcessReturn(app.ID, "ent-1", allocated.AllocatedAmount)

	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusReturned {
		t.Fatalf("pre-tick status = %s, want returned", got.Status)
	}

	sched.Tick()

	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursing {
		t.Fatalf("post-tick status = %s, want disbursing", got.Status)
	}
}

func TestScheduler_AllocatedAutoInitiate(t *testing.T) {
	sched, _, apps, reviews, finance, _ := newTestScheduler(t)
	app := submitAndScore(t, apps, reviews, 2)
	budget, _ := finance.CreateBudget("2026-Q3", 500_000_00)
	finance.Allocate(app.ID, budget.ID, "fin-user")

	got, _ := apps.Get(app.ID)
	if got.Status != domain.StatusAllocated {
		t.Fatalf("pre-tick status = %s, want allocated", got.Status)
	}

	sched.Tick()

	got, _ = apps.Get(app.ID)
	if got.Status != domain.StatusDisbursing {
		t.Fatalf("post-tick status = %s, want disbursing", got.Status)
	}
	disbs := finance.GetAuditTrail(app.ID)
	if len(disbs) == 0 {
		t.Fatal("expected audit entries")
	}
}
