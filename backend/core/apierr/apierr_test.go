package apierr

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

type unreachable struct{}

func (unreachable) Error() string { return "dial tcp 10.0.0.7:8081: connection refused" }
func (unreachable) Public() (code, message string) {
	return "worker_unreachable", "the worker is not connected"
}

func TestEveryErrorMeansOneThing(t *testing.T) {
	errs := NewErrors()
	if err := errs.Declare(map[string]*Error{"uq_teams_name": Conflict("name_taken", "")}); err != nil {
		t.Fatal(err)
	}
	if errs.Declare(map[string]*Error{"uq_teams_name": Conflict("again", "")}) == nil {
		t.Error("a constraint declared twice")
	}
	for name, c := range map[string]struct {
		err       error
		status    int
		code      string
		permanent bool
		fault     bool
	}{
		"a client's error":        {NotFound("not_found", ""), 404, "not_found", true, false},
		"too many requests":       {New(429, "too_many_requests", ""), 429, "too_many_requests", false, false},
		"a declared constraint":   {fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23505", ConstraintName: "uq_teams_name"}), 409, "name_taken", true, false},
		"an undeclared one":       {&pgconn.PgError{Code: "23514", ConstraintName: "ck_teams_quota"}, 500, "internal_error", true, true},
		"a value too long":        {&pgconn.PgError{Code: "22001"}, 500, "internal_error", true, true},
		"a deadlock":              {&pgconn.PgError{Code: "40P01"}, 503, "unavailable", false, false},
		"the database restarts":   {&pgconn.PgError{Code: "57P01"}, 503, "unavailable", false, false},
		"a worker's error":        {fmt.Errorf("apply: %w", unreachable{}), 502, "worker_unreachable", false, false},
		"too slow":                {fmt.Errorf("apply: %w", context.DeadlineExceeded), 504, "timeout", false, true},
		"anything else":           {errors.New("boom"), 500, "internal_error", false, true},
		"anything else, for good": {Permanent(errors.New("boom")), 500, "internal_error", true, true},
	} {
		f := errs.Classify(c.err)
		if f.Status != c.status || f.Code != c.code || f.Permanent != c.permanent || f.Fault != c.fault {
			t.Errorf("%s: got %d %s permanent=%v fault=%v", name, f.Status, f.Code, f.Permanent, f.Fault)
		}
	}
}
