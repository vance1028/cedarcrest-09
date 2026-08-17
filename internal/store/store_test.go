package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"autofund/internal/domain"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := New("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestStore_PutGetApplication(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UTC()
	app := domain.Application{
		ID: "app-1", EnterpriseID: "ent-1", ProjectName: "EVBattery",
		Status: domain.StatusSubmitted, Version: 1, CreatedAt: now, UpdatedAt: now,
		Materials: []domain.Material{{Name: "spec", Type: "pdf"}},
	}
	if err := s.SaveApplication(app); err != nil {
		t.Fatalf("SaveApplication: %v", err)
	}
	got, err := s.GetApplication("app-1")
	if err != nil {
		t.Fatalf("GetApplication: %v", err)
	}
	if got.ProjectName != "EVBattery" {
		t.Fatalf("project name = %q, want EVBattery", got.ProjectName)
	}
	if len(got.Materials) != 1 {
		t.Fatalf("materials len = %d, want 1", len(got.Materials))
	}

	if _, err := s.GetApplication("nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestStore_UpdateAtomic(t *testing.T) {
	s := newTestStore(t)
	budget := domain.BudgetPool{ID: "b-1", Period: "2026-Q3", TotalAmount: 1_000_00, Status: domain.BudgetOpen}
	s.SaveBudget(budget)

	err := s.Update(func(u *Updater) error {
		b, ok := u.Budget("b-1")
		if !ok {
			t.Fatal("budget not found")
		}
		b.HeldAmount += 500_00
		u.SetBudget(b)
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	b, _ := s.GetBudget("b-1")
	if b.HeldAmount != 500_00 {
		t.Fatalf("held = %d, want %d", b.HeldAmount, 500_00)
	}
}

func TestStore_ConcurrentBudgetAllocation(t *testing.T) {
	s := newTestStore(t)
	budget := domain.BudgetPool{ID: "b-1", Period: "2026-Q3", TotalAmount: 10_000_00, Status: domain.BudgetOpen}
	s.SaveBudget(budget)

	var wg sync.WaitGroup
	successCount := int64(0)
	errCount := int64(0)
	alloc := func() {
		defer wg.Done()
		err := s.Update(func(u *Updater) error {
			b, ok := u.Budget("b-1")
			if !ok {
				return domain.ErrNotFound
			}
			if b.Available() < 1_000_00 {
				return domain.ErrInsufficientBudget
			}
			b.HeldAmount += 1_000_00
			u.SetBudget(b)
			return nil
		})
		if err != nil {
			errCount++
		} else {
			successCount++
		}
	}

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go alloc()
	}
	wg.Wait()

	b, _ := s.GetBudget("b-1")
	if successCount != 10 {
		t.Fatalf("successCount = %d, want 10", successCount)
	}
	if b.HeldAmount != 10_000_00 {
		t.Fatalf("held = %d, want %d", b.HeldAmount, 10_000_00)
	}
	if b.Available() != 0 {
		t.Fatalf("available = %d, want 0", b.Available())
	}
}

func TestStore_PersistAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")

	s1, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	now := time.Now().UTC()
	s1.SaveApplication(domain.Application{ID: "app-1", ProjectName: "Persisted", Status: domain.StatusSubmitted, CreatedAt: now, UpdatedAt: now})
	s1.SaveBudget(domain.BudgetPool{ID: "b-1", Period: "2026-Q3", TotalAmount: 5_000_00, Status: domain.BudgetOpen, CreatedAt: now})

	s2, err := New(path)
	if err != nil {
		t.Fatalf("reload New: %v", err)
	}
	app, err := s2.GetApplication("app-1")
	if err != nil {
		t.Fatalf("GetApplication after reload: %v", err)
	}
	if app.ProjectName != "Persisted" {
		t.Fatalf("project = %q, want Persisted", app.ProjectName)
	}
	b, err := s2.GetBudget("b-1")
	if err != nil {
		t.Fatalf("GetBudget after reload: %v", err)
	}
	if b.TotalAmount != 5_000_00 {
		t.Fatalf("total = %d, want %d", b.TotalAmount, 5_000_00)
	}
}

func TestStore_AuditTrail(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UTC()
	for i := 0; i < 3; i++ {
		s.AppendAudit(domain.AuditEntry{ID: "a-" + string(rune('1'+i)), ApplicationID: "app-1", Action: "test", Timestamp: now})
	}
	entries := s.ListAudit("app-1")
	if len(entries) != 3 {
		t.Fatalf("audit entries = %d, want 3", len(entries))
	}
}

func TestStore_ListOverdueCorrections(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UTC()
	past := now.Add(-1 * time.Hour)
	future := now.Add(1 * time.Hour)
	s.SaveApplication(domain.Application{ID: "overdue", Status: domain.StatusCorrectionRequired, CorrectionDeadline: &past, CreatedAt: now, UpdatedAt: now})
	s.SaveApplication(domain.Application{ID: "not-overdue", Status: domain.StatusCorrectionRequired, CorrectionDeadline: &future, CreatedAt: now, UpdatedAt: now})
	s.SaveApplication(domain.Application{ID: "submitted", Status: domain.StatusSubmitted, CorrectionDeadline: &past, CreatedAt: now, UpdatedAt: now})

	overdue := s.ListOverdueCorrections(now)
	if len(overdue) != 1 {
		t.Fatalf("overdue count = %d, want 1", len(overdue))
	}
	if overdue[0].ID != "overdue" {
		t.Fatalf("overdue id = %q, want overdue", overdue[0].ID)
	}
}
