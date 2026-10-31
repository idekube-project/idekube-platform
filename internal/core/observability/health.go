package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	healthStatusOK   = "ok"
	healthStatusFail = "fail"

	maxCheckReasonRunes = 256
)

type CheckFunc func(ctx context.Context) error

type checkKind int

const (
	livenessCheck checkKind = iota
	readinessCheck
	informationalCheck
)

type registeredCheck struct {
	name  string
	kind  checkKind
	check CheckFunc
}

// Health aggregates the /healthz and /readyz checks of one process.
type Health struct {
	checkTimeout time.Duration

	mu     sync.Mutex
	checks []registeredCheck
}

func NewHealth(checkTimeout time.Duration) (*Health, error) {
	if checkTimeout <= 0 {
		return nil, fmt.Errorf("observability: health check timeout must be positive, got %s", checkTimeout)
	}
	return &Health{checkTimeout: checkTimeout}, nil
}

// RegisterLivenessCheck adds a check that fails /healthz; keep it to process-local conditions so a dependency outage never restarts the process.
func (h *Health) RegisterLivenessCheck(name string, check CheckFunc) error {
	return h.register(name, livenessCheck, check)
}

func (h *Health) RegisterReadinessCheck(name string, check CheckFunc) error {
	return h.register(name, readinessCheck, check)
}

// RegisterInformationalCheck adds a check that is reported by /readyz but never fails it, such as lease or leader state.
func (h *Health) RegisterInformationalCheck(name string, check CheckFunc) error {
	return h.register(name, informationalCheck, check)
}

func (h *Health) register(name string, kind checkKind, check CheckFunc) error {
	if name == "" {
		return errors.New("observability: health check name must not be empty")
	}
	if check == nil {
		return fmt.Errorf("observability: health check %q has no function", name)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, existing := range h.checks {
		if existing.name == name {
			return fmt.Errorf("observability: health check %q is already registered", name)
		}
	}
	h.checks = append(h.checks, registeredCheck{name: name, kind: kind, check: check})
	return nil
}

type healthReport struct {
	Status string        `json:"status"`
	Checks []checkResult `json:"checks"`
}

type checkResult struct {
	Name          string `json:"name"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	Informational bool   `json:"informational,omitempty"`
}

func (h *Health) livenessHandler() http.Handler {
	return h.handler(livenessCheck)
}

func (h *Health) readinessHandler() http.Handler {
	return h.handler(readinessCheck, informationalCheck)
}

func (h *Health) handler(kinds ...checkKind) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		report := h.run(r.Context(), h.selected(kinds))
		body, err := json.Marshal(report)
		if err != nil {
			http.Error(w, fmt.Sprintf("encode health report: %v", err), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		status := http.StatusOK
		if report.Status != healthStatusOK {
			status = http.StatusServiceUnavailable
		}
		w.WriteHeader(status)
		_, _ = w.Write(append(body, '\n'))
	})
}

func (h *Health) selected(kinds []checkKind) []registeredCheck {
	h.mu.Lock()
	defer h.mu.Unlock()
	var selected []registeredCheck
	for _, check := range h.checks {
		for _, kind := range kinds {
			if check.kind == kind {
				selected = append(selected, check)
			}
		}
	}
	return selected
}

func (h *Health) run(ctx context.Context, checks []registeredCheck) healthReport {
	report := healthReport{Status: healthStatusOK, Checks: make([]checkResult, len(checks))}
	var wg sync.WaitGroup
	for i, check := range checks {
		wg.Go(func() { report.Checks[i] = h.runOne(ctx, check) })
	}
	wg.Wait()
	for i, check := range checks {
		if check.kind != informationalCheck && report.Checks[i].Status != healthStatusOK {
			report.Status = healthStatusFail
		}
	}
	return report
}

func (h *Health) runOne(ctx context.Context, check registeredCheck) checkResult {
	ctx, cancel := context.WithTimeout(ctx, h.checkTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- check.check(ctx) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		err = fmt.Errorf("no result within %s: %w", h.checkTimeout, ctx.Err())
	}
	result := checkResult{Name: check.name, Status: healthStatusOK, Informational: check.kind == informationalCheck}
	if err != nil {
		result.Status = healthStatusFail
		result.Reason = checkReason(err)
	}
	return result
}

// checkReason keeps probe responses short and free of credentials that a dependency error might quote.
func checkReason(err error) string {
	reason := []rune(redactString(err.Error()))
	if len(reason) > maxCheckReasonRunes {
		reason = append(reason[:maxCheckReasonRunes-1], '…')
	}
	return string(reason)
}
