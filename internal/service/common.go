package service

import (
	"fmt"
	"sync/atomic"
	"time"

	"autofund/internal/domain"
)

// Clock returns the current time. Injectable for testing.
type Clock func() time.Time

// IDGenerator generates unique identifiers.
type IDGenerator func() string

// DefaultClock returns UTC time.
func DefaultClock() Clock {
	return func() time.Time {
		return time.Now().UTC()
	}
}

// DefaultIDGenerator returns a monotonically-increasing ID generator.
func DefaultIDGenerator(prefix string) IDGenerator {
	var counter uint64
	return func() string {
		n := atomic.AddUint64(&counter, 1)
		return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), n)
	}
}

// touch bumps the version and updated-at timestamp of an application.
func touch(app *domain.Application, now time.Time) {
	app.Version++
	app.UpdatedAt = now
}
