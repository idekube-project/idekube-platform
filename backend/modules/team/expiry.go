package team

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

// RelativeDuration is a relative expiration duration of the form <N><h|d|w|m|y>.
type RelativeDuration struct {
	N    int
	Unit byte
}

const (
	maxExpiryHours  = 87600 // 10 years
	maxExpiryDays   = 3650
	maxExpiryWeeks  = 520
	maxExpiryMonths = 120
	maxExpiryYears  = 10
)

// ParseRelativeDuration validates a relative duration such as 24h, 7d, 14d,
// 30d, 1m, 90d, 1y, or any positive <N><h|d|w|m|y> within safe bounds.
func ParseRelativeDuration(raw string) (RelativeDuration, error) {
	s := strings.TrimSpace(raw)
	if len(s) < 2 {
		return RelativeDuration{}, apierr.Invalid("expires_in: must be a duration such as 24h, 7d, 30d, 3m, or 1y")
	}
	unit := s[len(s)-1]
	numStr := s[:len(s)-1]
	n, err := strconv.Atoi(numStr)
	if err != nil || n <= 0 || numStr[0] == '+' || numStr[0] == '0' {
		return RelativeDuration{}, apierr.Invalid("expires_in: must be a positive integer followed by h, d, w, m, or y")
	}
	var limit int
	switch unit {
	case 'h':
		limit = maxExpiryHours
	case 'd':
		limit = maxExpiryDays
	case 'w':
		limit = maxExpiryWeeks
	case 'm':
		limit = maxExpiryMonths
	case 'y':
		limit = maxExpiryYears
	default:
		return RelativeDuration{}, apierr.Invalid("expires_in: unit must be one of h, d, w, m, y")
	}
	if n > limit {
		return RelativeDuration{}, apierr.Invalid("expires_in: exceeds maximum allowed duration (%d%c)", limit, unit)
	}
	return RelativeDuration{N: n, Unit: unit}, nil
}

// String returns the canonical normalized form, e.g. "7d" or "3m".
func (d RelativeDuration) String() string {
	return fmt.Sprintf("%d%c", d.N, d.Unit)
}

// AddTo returns at (UTC) advanced by d.
func (d RelativeDuration) AddTo(at time.Time) time.Time {
	u := at.UTC()
	switch d.Unit {
	case 'h':
		return u.Add(time.Duration(d.N) * time.Hour)
	case 'd':
		return u.AddDate(0, 0, d.N)
	case 'w':
		return u.AddDate(0, 0, d.N*7)
	case 'm':
		return u.AddDate(0, d.N, 0)
	case 'y':
		return u.AddDate(d.N, 0, 0)
	default:
		return u
	}
}

// NormalizeValiditySpec validates an optional relative duration for recurring
// schedules. Empty means permanent (no expiration).
func NormalizeValiditySpec(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	d, err := ParseRelativeDuration(s)
	if err != nil {
		return "", apierr.Invalid("validity_spec: %s", strings.TrimPrefix(err.Error(), "expires_in: "))
	}
	return d.String(), nil
}

// ExpirySpec sets when a credit grant or temporary quota override expires.
// Leaving both fields empty means permanent (no expiration).
type ExpirySpec struct {
	ExpiresIn string     `json:"expires_in,omitempty" required:"false" maxLength:"32" doc:"Relative duration before expiration (e.g. 24h, 7d, 14d, 30d, 1m, 90d, 1y, or <N><h|d|w|m|y>). Mutually exclusive with expires_at."`
	ExpiresAt *time.Time `json:"expires_at,omitempty" required:"false" nullable:"true" doc:"Explicit expiration timestamp (RFC3339, must be in the future). Mutually exclusive with expires_in."`
}

// IsZero reports whether neither expires_in nor expires_at was supplied.
func (e ExpirySpec) IsZero() bool {
	return strings.TrimSpace(e.ExpiresIn) == "" && e.ExpiresAt == nil
}

// Resolve validates e and computes the UTC expiration timestamp relative to now,
// returning nil when permanent.
func (e ExpirySpec) Resolve(now time.Time) (*time.Time, error) {
	in := strings.TrimSpace(e.ExpiresIn)
	if in != "" && e.ExpiresAt != nil {
		return nil, apierr.Invalid("expires_in and expires_at cannot both be set")
	}
	if e.ExpiresAt != nil {
		exp := e.ExpiresAt.UTC()
		if !exp.After(now.UTC()) {
			return nil, apierr.Invalid("expires_at: must be in the future")
		}
		return &exp, nil
	}
	if in != "" {
		d, err := ParseRelativeDuration(in)
		if err != nil {
			return nil, err
		}
		exp := d.AddTo(now)
		return &exp, nil
	}
	return nil, nil
}

// ResolveRequired behaves like Resolve but rejects permanent (unset) inputs.
func (e ExpirySpec) ResolveRequired(now time.Time) (time.Time, error) {
	exp, err := e.Resolve(now)
	if err != nil {
		return time.Time{}, err
	}
	if exp == nil {
		return time.Time{}, apierr.Invalid("expires_in or expires_at is required")
	}
	return *exp, nil
}
