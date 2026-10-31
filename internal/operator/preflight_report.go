package operator

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

type CheckStatus string

const (
	CheckPass CheckStatus = "PASS"
	CheckWarn CheckStatus = "WARN"
	CheckFail CheckStatus = "FAIL"
	// CheckSkip marks a check that could not run because a check it depends on failed.
	CheckSkip CheckStatus = "SKIP"
)

type Check struct {
	Name    string         `json:"name"`
	Status  CheckStatus    `json:"status"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
	err     error
}

// PreflightReport is the --json form of admin preflight. Result is FAIL when any check failed and PASS otherwise.
type PreflightReport struct {
	Result   CheckStatus `json:"result"`
	Warnings int         `json:"warnings"`
	Checks   []Check     `json:"checks"`
}

func (r *PreflightReport) add(check Check) {
	r.Checks = append(r.Checks, check)
}

func (r *PreflightReport) conclude() {
	r.Result = CheckPass
	for _, check := range r.Checks {
		switch check.Status {
		case CheckFail:
			r.Result = CheckFail
		case CheckWarn:
			r.Warnings++
		}
	}
}

func (r *PreflightReport) write(w io.Writer, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, check := range r.Checks {
		if _, err := fmt.Fprintf(table, "%s\t%s\t%s\n", check.Status, check.Name, strings.Join(strings.Fields(check.Message), " ")); err != nil {
			return err
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\npreflight: %s, %d warning(s); this read-only check does not guard rolling restarts\n", r.Result, r.Warnings)
	return err
}
