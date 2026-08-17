package domain

import "fmt"

var validTransitions = map[ApplicationStatus][]ApplicationStatus{
	StatusDraft:              {StatusSubmitted},
	StatusSubmitted:          {StatusUnderReview, StatusCorrectionRequired, StatusRejected},
	StatusUnderReview:        {StatusScored, StatusCorrectionRequired},
	StatusCorrectionRequired: {StatusSubmitted, StatusRejected},
	StatusScored:             {StatusObjection, StatusAllocated, StatusRejected},
	StatusObjection:          {StatusUnderReview, StatusAllocated, StatusRejected},
	StatusAllocated:          {StatusDisbursing},
	StatusDisbursing:         {StatusDisbursed, StatusDisbursementFailed},
	StatusDisbursementFailed: {StatusDisbursing, StatusRejected, StatusClosed},
	StatusReturned:           {StatusDisbursing, StatusClosed},
	StatusDisbursed:          {StatusReturned, StatusClosed},
	StatusRejected:           {StatusClosed},
}

// CanTransition reports whether a transition from one status to another is allowed.
func CanTransition(from, to ApplicationStatus) bool {
	for _, allowed := range validTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// ValidateTransition returns an error if the transition is not allowed.
func ValidateTransition(from, to ApplicationStatus) error {
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidState, from, to)
	}
	return nil
}

// IsTerminal reports whether the status is a final state.
func IsTerminal(s ApplicationStatus) bool {
	return s == StatusClosed
}

// ValidateEnterpriseType returns an error if the enterprise type is not recognized.
func ValidateEnterpriseType(t EnterpriseType) error {
	switch t {
	case EnterpriseVehicleManufacturer, EnterpriseBatterySupplier, EnterprisePartsSupplier:
		return nil
	default:
		return fmt.Errorf("%w: unknown enterprise type %q", ErrInvalidInput, t)
	}
}
