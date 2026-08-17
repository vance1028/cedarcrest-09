package service

import (
	"fmt"
	"time"

	"autofund/internal/domain"
	"autofund/internal/store"
)

// ReviewService handles reviewer assignment, scoring, and review-window management.
type ReviewService struct {
	store *store.Store
	clock Clock
	idGen IDGenerator
}

func NewReviewService(s *store.Store, clock Clock, idGen IDGenerator) *ReviewService {
	return &ReviewService{store: s, clock: clock, idGen: idGen}
}

func (s *ReviewService) now() time.Time {
	return s.clock()
}

func (s *ReviewService) audit(appID, action, actor, detail string) domain.AuditEntry {
	return domain.AuditEntry{
		ID:            s.idGen(),
		ApplicationID: appID,
		Action:        action,
		Actor:         actor,
		Detail:        detail,
		Timestamp:     s.now(),
	}
}

// StartReview creates a review record and transitions the application to under_review.
// It rejects duplicate reviewers and enforces the review-window deadline.
func (s *ReviewService) StartReview(appID, reviewerID string) (*domain.Review, error) {
	now := s.now()
	var review domain.Review
	err := s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		for _, r := range u.ListReviewsByApplication(appID) {
			if r.ReviewerID == reviewerID && r.Status != domain.ReviewWithdrawn {
				return domain.ErrDuplicateReview
			}
		}
		if app.ReviewWindowEnd != nil && now.After(*app.ReviewWindowEnd) {
			return domain.ErrReviewWindowClosed
		}
		if app.Status == domain.StatusSubmitted || app.Status == domain.StatusObjection {
			if err := domain.ValidateTransition(app.Status, domain.StatusUnderReview); err != nil {
				return err
			}
			app.Status = domain.StatusUnderReview
			touch(&app, now)
			u.SetApplication(app)
		}
		review = domain.Review{
			ID:            s.idGen(),
			ApplicationID: appID,
			ReviewerID:    reviewerID,
			Status:        domain.ReviewInProgress,
			CreatedAt:     now,
		}
		u.SetReview(review)
		u.AppendAudit(s.audit(appID, "review_started", reviewerID, "reviewer assigned"))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &review, nil
}

// SubmitScore records a reviewer's scores and finalizes the review.
// When enough reviews are submitted the application automatically transitions to scored.
func (s *ReviewService) SubmitScore(reviewID string, techScore, empScore int, comment string) error {
	if techScore < 0 || techScore > 100 {
		return fmt.Errorf("%w: technical_score must be 0-100", domain.ErrInvalidInput)
	}
	if empScore < 0 || empScore > 100 {
		return fmt.Errorf("%w: employment_score must be 0-100", domain.ErrInvalidInput)
	}
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		review, ok := u.Review(reviewID)
		if !ok {
			return domain.ErrNotFound
		}
		if review.Status == domain.ReviewSubmitted {
			return fmt.Errorf("%w: review already submitted", domain.ErrInvalidState)
		}
		app, ok := u.Application(review.ApplicationID)
		if !ok {
			return domain.ErrNotFound
		}
		if app.ReviewWindowEnd != nil && now.After(*app.ReviewWindowEnd) {
			return domain.ErrReviewWindowClosed
		}
		review.TechnicalScore = techScore
		review.EmploymentScore = empScore
		review.Comment = comment
		review.Status = domain.ReviewSubmitted
		review.SubmittedAt = &now
		u.SetReview(review)

		submitted := 0
		for _, r := range u.ListReviewsByApplication(review.ApplicationID) {
			if r.Status == domain.ReviewSubmitted {
				submitted++
			}
		}
		if submitted >= app.MinReviewers && app.Status == domain.StatusUnderReview {
			if err := domain.ValidateTransition(app.Status, domain.StatusScored); err != nil {
				return err
			}
			app.Status = domain.StatusScored
			touch(&app, now)
			u.SetApplication(app)
		}
		u.AppendAudit(s.audit(review.ApplicationID, "score_submitted", review.ReviewerID,
			fmt.Sprintf("tech=%d emp=%d", techScore, empScore)))
		return nil
	})
}

// CloseReviewWindow forces an application to scored status if the review window has ended
// and at least one review has been submitted.
func (s *ReviewService) CloseReviewWindow(appID string) error {
	now := s.now()
	return s.store.Update(func(u *store.Updater) error {
		app, ok := u.Application(appID)
		if !ok {
			return domain.ErrNotFound
		}
		if app.Status != domain.StatusUnderReview {
			return fmt.Errorf("%w: application is not under review", domain.ErrInvalidState)
		}
		submitted := 0
		for _, r := range u.ListReviewsByApplication(appID) {
			if r.Status == domain.ReviewSubmitted {
				submitted++
			}
		}
		if submitted == 0 {
			return fmt.Errorf("%w: no reviews submitted", domain.ErrInvalidInput)
		}
		if err := domain.ValidateTransition(app.Status, domain.StatusScored); err != nil {
			return err
		}
		app.Status = domain.StatusScored
		touch(&app, now)
		u.SetApplication(app)
		u.AppendAudit(s.audit(appID, "review_window_closed", "system",
			fmt.Sprintf("%d reviews submitted", submitted)))
		return nil
	})
}

// ListReviews returns all reviews for an application.
func (s *ReviewService) ListReviews(appID string) []domain.Review {
	return s.store.ListReviewsByApplication(appID)
}

// AverageScore computes the mean combined score across all submitted reviews.
func AverageScore(reviews []domain.Review) float64 {
	var sum float64
	var count int
	for _, r := range reviews {
		if r.Status == domain.ReviewSubmitted {
			sum += float64(r.TechnicalScore+r.EmploymentScore) / 2
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}
