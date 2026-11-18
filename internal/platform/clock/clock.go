// Package clock abstracts time so business rules stay deterministic in tests.
//
// Domain code never calls time.Now: application services read the time from a
// Clock and pass it into domain methods as a plain time.Time parameter.
package clock

import "time"

// Clock reports the current time.
type Clock interface {
	Now() time.Time
}

// System is the production clock. It returns UTC, truncated to microseconds,
// which is the precision Postgres stores, so values round-trip unchanged.
type System struct{}

// Now implements Clock.
func (System) Now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// Fixed is a Clock that always returns the same instant. For tests.
type Fixed time.Time

// Now implements Clock.
func (f Fixed) Now() time.Time { return time.Time(f) }
