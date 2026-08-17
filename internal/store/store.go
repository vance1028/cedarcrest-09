package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"autofund/internal/domain"
)

// Store provides thread-safe, optionally-persisted storage for all domain entities.
type Store struct {
	mu          sync.RWMutex
	data        storeData
	persistPath string
}

type storeData struct {
	Applications  map[string]domain.Application  `json:"applications"`
	Reviews       map[string]domain.Review       `json:"reviews"`
	Disbursements map[string]domain.Disbursement `json:"disbursements"`
	Budgets       map[string]domain.BudgetPool   `json:"budgets"`
	Audit         []domain.AuditEntry            `json:"audit"`
}

// New creates a Store. If path is non-empty the store loads from and persists to that JSON file.
func New(path string) (*Store, error) {
	s := &Store{
		persistPath: path,
		data: storeData{
			Applications:  make(map[string]domain.Application),
			Reviews:       make(map[string]domain.Review),
			Disbursements: make(map[string]domain.Disbursement),
			Budgets:       make(map[string]domain.BudgetPool),
		},
	}
	if path != "" {
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// ---------------- Read methods (RLock) ----------------

func (s *Store) GetApplication(id string) (domain.Application, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	app, ok := s.data.Applications[id]
	if !ok {
		return domain.Application{}, domain.ErrNotFound
	}
	return app.Clone(), nil
}

func (s *Store) ListApplications() []domain.Application {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Application, 0, len(s.data.Applications))
	for _, app := range s.data.Applications {
		result = append(result, app.Clone())
	}
	return result
}

func (s *Store) GetReview(id string) (domain.Review, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.data.Reviews[id]
	if !ok {
		return domain.Review{}, domain.ErrNotFound
	}
	return r, nil
}

func (s *Store) ListReviewsByApplication(appID string) []domain.Review {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Review, 0)
	for _, r := range s.data.Reviews {
		if r.ApplicationID == appID {
			result = append(result, r)
		}
	}
	return result
}

func (s *Store) GetDisbursement(id string) (domain.Disbursement, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.data.Disbursements[id]
	if !ok {
		return domain.Disbursement{}, domain.ErrNotFound
	}
	return d, nil
}

func (s *Store) ListDisbursementsByApplication(appID string) []domain.Disbursement {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Disbursement, 0)
	for _, d := range s.data.Disbursements {
		if d.ApplicationID == appID {
			result = append(result, d)
		}
	}
	return result
}

func (s *Store) ListFailedDisbursements() []domain.Disbursement {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Disbursement, 0)
	for _, d := range s.data.Disbursements {
		if d.Status == domain.DisbursementFailed {
			result = append(result, d)
		}
	}
	return result
}

func (s *Store) GetBudget(id string) (domain.BudgetPool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.data.Budgets[id]
	if !ok {
		return domain.BudgetPool{}, domain.ErrNotFound
	}
	return b, nil
}

func (s *Store) ListBudgets() []domain.BudgetPool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.BudgetPool, 0, len(s.data.Budgets))
	for _, b := range s.data.Budgets {
		result = append(result, b)
	}
	return result
}

func (s *Store) ListAudit(appID string) []domain.AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.AuditEntry, 0)
	for _, e := range s.data.Audit {
		if e.ApplicationID == appID {
			result = append(result, e)
		}
	}
	return result
}

func (s *Store) ListOverdueCorrections(now time.Time) []domain.Application {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Application, 0)
	for _, app := range s.data.Applications {
		if app.Status == domain.StatusCorrectionRequired &&
			app.CorrectionDeadline != nil && now.After(*app.CorrectionDeadline) {
			result = append(result, app.Clone())
		}
	}
	return result
}

// ListApplicationsByStatus returns all applications in the given status.
func (s *Store) ListApplicationsByStatus(status domain.ApplicationStatus) []domain.Application {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]domain.Application, 0)
	for _, app := range s.data.Applications {
		if app.Status == status {
			result = append(result, app.Clone())
		}
	}
	return result
}

// ---------------- Write methods (Lock) ----------------

func (s *Store) SaveApplication(app domain.Application) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Applications[app.ID] = app
	return s.persistLocked()
}

func (s *Store) SaveReview(r domain.Review) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Reviews[r.ID] = r
	return s.persistLocked()
}

func (s *Store) SaveBudget(b domain.BudgetPool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Budgets[b.ID] = b
	return s.persistLocked()
}

func (s *Store) AppendAudit(entry domain.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Audit = append(s.data.Audit, entry)
	return s.persistLocked()
}

// ---------------- Compound atomic operations ----------------

// Update runs fn against a locked view of the store. All changes within fn are atomic.
func (s *Store) Update(fn func(u *Updater) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := &Updater{data: &s.data}
	if err := fn(u); err != nil {
		return err
	}
	return s.persistLocked()
}

// Updater provides read-write access to store data within an Update transaction.
type Updater struct {
	data *storeData
}

func (u *Updater) Application(id string) (domain.Application, bool) {
	app, ok := u.data.Applications[id]
	if !ok {
		return domain.Application{}, false
	}
	return app.Clone(), true
}

func (u *Updater) SetApplication(app domain.Application) {
	u.data.Applications[app.ID] = app
}

func (u *Updater) Budget(id string) (domain.BudgetPool, bool) {
	b, ok := u.data.Budgets[id]
	return b, ok
}

func (u *Updater) SetBudget(b domain.BudgetPool) {
	u.data.Budgets[b.ID] = b
}

func (u *Updater) Review(id string) (domain.Review, bool) {
	r, ok := u.data.Reviews[id]
	return r, ok
}

func (u *Updater) SetReview(r domain.Review) {
	u.data.Reviews[r.ID] = r
}

func (u *Updater) Disbursement(id string) (domain.Disbursement, bool) {
	d, ok := u.data.Disbursements[id]
	return d, ok
}

func (u *Updater) SetDisbursement(d domain.Disbursement) {
	u.data.Disbursements[d.ID] = d
}

func (u *Updater) AppendAudit(entry domain.AuditEntry) {
	u.data.Audit = append(u.data.Audit, entry)
}

func (u *Updater) ListReviewsByApplication(appID string) []domain.Review {
	result := make([]domain.Review, 0)
	for _, r := range u.data.Reviews {
		if r.ApplicationID == appID {
			result = append(result, r)
		}
	}
	return result
}

func (u *Updater) ListDisbursementsByApplication(appID string) []domain.Disbursement {
	result := make([]domain.Disbursement, 0)
	for _, d := range u.data.Disbursements {
		if d.ApplicationID == appID {
			result = append(result, d)
		}
	}
	return result
}

// ---------------- Persistence ----------------

func (s *Store) persistLocked() error {
	if s.persistPath == "" {
		return nil
	}
	dir := filepath.Dir(s.persistPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	data, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal store: %w", err)
	}
	tmp := s.persistPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write store file: %w", err)
	}
	if err := os.Rename(tmp, s.persistPath); err != nil {
		return fmt.Errorf("rename store file: %w", err)
	}
	return nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.persistPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read store file: %w", err)
	}
	var d storeData
	if err := json.Unmarshal(data, &d); err != nil {
		return fmt.Errorf("unmarshal store: %w", err)
	}
	if d.Applications == nil {
		d.Applications = make(map[string]domain.Application)
	}
	if d.Reviews == nil {
		d.Reviews = make(map[string]domain.Review)
	}
	if d.Disbursements == nil {
		d.Disbursements = make(map[string]domain.Disbursement)
	}
	if d.Budgets == nil {
		d.Budgets = make(map[string]domain.BudgetPool)
	}
	if d.Audit == nil {
		d.Audit = make([]domain.AuditEntry, 0)
	}
	s.data = d
	return nil
}
