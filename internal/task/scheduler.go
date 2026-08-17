package task

import (
	"log"
	"time"

	"autofund/internal/domain"
	"autofund/internal/service"
	"autofund/internal/store"
)

// Scheduler runs periodic background tasks: overdue-correction auto-rejection,
// failed/returned disbursement auto-retry, and disbursement initiation for
// allocated applications that have not yet been disbursed.
type Scheduler struct {
	store    *store.Store
	apps     *service.ApplicationService
	reviews  *service.ReviewService
	finance  *service.FinanceService
	clock    service.Clock
	interval time.Duration
	stop     chan struct{}
	done     chan struct{}
}

func NewScheduler(st *store.Store, apps *service.ApplicationService, reviews *service.ReviewService, finance *service.FinanceService, clock service.Clock, interval time.Duration) *Scheduler {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	return &Scheduler{
		store:    st,
		apps:     apps,
		reviews:  reviews,
		finance:  finance,
		clock:    clock,
		interval: interval,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

// Start launches the scheduler loop in a goroutine.
func (s *Scheduler) Start() {
	go s.loop()
}

// Stop signals the scheduler to stop and blocks until it has.
func (s *Scheduler) Stop() {
	close(s.stop)
	<-s.done
}

func (s *Scheduler) loop() {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.Tick()
		}
	}
}

// Tick runs all background checks once. Exposed for testing.
func (s *Scheduler) Tick() {
	s.rejectOverdueCorrections()
	s.retryFailedDisbursements()
	s.initiatePendingAllocations()
}

// rejectOverdueCorrections auto-rejects applications past their correction deadline.
func (s *Scheduler) rejectOverdueCorrections() {
	overdue := s.store.ListOverdueCorrections(s.clock())
	for _, app := range overdue {
		if err := s.apps.RejectOverdue(app.ID); err != nil {
			log.Printf("scheduler: failed to reject overdue application %s: %v", app.ID, err)
		} else {
			log.Printf("scheduler: auto-rejected overdue application %s", app.ID)
		}
	}
}

// retryFailedDisbursements auto-retries disbursements for failed or returned applications.
func (s *Scheduler) retryFailedDisbursements() {
	for _, status := range []domain.ApplicationStatus{domain.StatusDisbursementFailed, domain.StatusReturned} {
		for _, app := range s.store.ListApplicationsByStatus(status) {
			_, err := s.finance.RetryDisbursement(app.ID, "system")
			if err != nil {
				if err == domain.ErrMaxRetries {
					log.Printf("scheduler: application %s rejected after max retries", app.ID)
				} else {
					log.Printf("scheduler: failed to retry disbursement for %s: %v", app.ID, err)
				}
			} else {
				log.Printf("scheduler: auto-retried disbursement for application %s", app.ID)
			}
		}
	}
}

// initiatePendingAllocations starts disbursement for allocated applications
// that have not yet had a disbursement initiated.
func (s *Scheduler) initiatePendingAllocations() {
	for _, app := range s.store.ListApplicationsByStatus(domain.StatusAllocated) {
		_, err := s.finance.InitiateDisbursement(app.ID, "system")
		if err != nil {
			log.Printf("scheduler: failed to initiate disbursement for %s: %v", app.ID, err)
		} else {
			log.Printf("scheduler: initiated disbursement for application %s", app.ID)
		}
	}
}
