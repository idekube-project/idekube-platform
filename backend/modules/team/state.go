package team

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/modules/team/store"
)

// TeamStatus is the lifecycle state of a team row.
type TeamStatus string

const (
	TeamActive   TeamStatus = "active"
	TeamDeleting TeamStatus = "deleting"
)

// CreditState is the explicit credit health state of a team.
type CreditState string

const (
	CreditOK           CreditState = "ok"
	CreditLow          CreditState = "low"
	CreditLimitReached CreditState = "limit_reached"
	CreditExhausted    CreditState = "exhausted"
	CreditFrozen       CreditState = "frozen"
)

// persisted maps CreditState to the persisted teams.credit_state column values
// compatible with existing schema constraints and notification kinds.
func (c CreditState) persisted() string {
	if c == CreditLimitReached {
		return string(CreditExhausted)
	}
	return string(c)
}

// MeteringMode classifies a team's metering cadence.
type MeteringMode uint8

const (
	MeteringActive MeteringMode = iota
	MeteringIdle
)

// RequestStatus is the explicit lifecycle state of a team_requests row.
type RequestStatus string

const (
	RequestPending   RequestStatus = "pending"
	RequestApproved  RequestStatus = "approved"
	RequestRejected  RequestStatus = "rejected"
	RequestWithdrawn RequestStatus = "withdrawn"
)

func (r RequestStatus) CanDecide() bool { return r == RequestPending }

// ScheduleStatus is the explicit operational state of a credit_schedules row.
type ScheduleStatus string

const (
	ScheduleActive   ScheduleStatus = "active"
	ScheduleDisabled ScheduleStatus = "disabled"
	ScheduleError    ScheduleStatus = "error"
)

func classifyScheduleStatus(enabled bool, nextRunAt *time.Time, lastError string) ScheduleStatus {
	if !enabled {
		return ScheduleDisabled
	}
	if nextRunAt == nil && lastError != "" {
		return ScheduleError
	}
	return ScheduleActive
}

func evaluateCreditState(team store.Team, credit Credit, perHour float64, billing Billing, now time.Time) (CreditState, *time.Time) {
	switch {
	case credit.Balance <= 0:
		since := cmp.Or(team.ExhaustedAt, &now)
		if billing.GraceDays > 0 && now.Sub(*since) >= time.Duration(billing.GraceDays)*24*time.Hour {
			return CreditFrozen, since
		}
		return CreditExhausted, since
	case credit.exhausted() != "":
		return CreditLimitReached, nil
	case perHour > 0 && credit.Balance/perHour < float64(billing.WarnHours):
		return CreditLow, nil
	default:
		return CreditOK, nil
	}
}

// reconcileCreditState evaluates and persists a team's credit_state and
// exhausted_at under the team lock, publishing a transition notice whenever
// the persisted state degrades. Calling this after every balance mutation
// keeps storage freeze state synchronized with compute admission.
func (t *Teams) reconcileCreditState(ctx context.Context, tx *db.Tx, team store.Team, credit Credit, perHour float64, billing Billing, now time.Time) (CreditState, error) {
	next, since := evaluateCreditState(team, credit, perHour, billing, now)
	persisted := next.persisted()
	if persisted == team.CreditState && (since == nil) == (team.ExhaustedAt == nil) {
		return next, nil
	}
	if err := store.New(tx).SetCreditState(ctx, store.SetCreditStateParams{
		ID: team.ID, CreditState: persisted, ExhaustedAt: since,
	}); err != nil {
		return next, err
	}
	if next == CreditOK || persisted == team.CreditState {
		return next, nil
	}
	hours := 0.0
	if perHour > 0 {
		hours = credit.Balance / perHour
	}
	return next, t.d.Events.Publish(ctx, tx, events.Event{
		ID:     fmt.Sprintf("team.credit_%s:%s:%d", persisted, team.ID, now.UnixMicro()),
		Type:   "team.credit_" + persisted,
		Target: team.ID.String(),
		Detail: map[string]any{
			"name":    team.Name,
			"balance": fmt.Sprintf("%.2f", credit.Balance),
			"hours":   fmt.Sprintf("%.0f", hours),
			"days":    fmt.Sprint(billing.GraceDays),
		},
	})
}
