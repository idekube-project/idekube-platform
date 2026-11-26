package backup

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/idekube-project/idekube-platform/backend/modules/backup/store"
)

// Retention is a Proxmox-style prune-backups retention policy. Backups are
// evaluated newest-first in strict order: keep_last, keep_hourly, keep_daily,
// keep_weekly, keep_monthly, keep_yearly. Leaving all six fields at 0 keeps
// every backup.
type Retention struct {
	KeepLast    int `json:"keep_last" minimum:"0" doc:"Always keep this many of the latest backups."`
	KeepHourly  int `json:"keep_hourly" minimum:"0" doc:"Keep the latest backup for this many distinct hours that have backups."`
	KeepDaily   int `json:"keep_daily" minimum:"0" doc:"Keep the latest backup for this many distinct days that have backups."`
	KeepWeekly  int `json:"keep_weekly" minimum:"0" doc:"Keep the latest backup for this many distinct ISO weeks (Monday start) that have backups."`
	KeepMonthly int `json:"keep_monthly" minimum:"0" doc:"Keep the latest backup for this many distinct calendar months that have backups."`
	KeepYearly  int `json:"keep_yearly" minimum:"0" doc:"Keep the latest backup for this many distinct calendar years that have backups."`
}

// KeepAll reports whether all retention limits are zero (keep every backup).
func (r Retention) KeepAll() bool {
	return r.KeepLast == 0 && r.KeepHourly == 0 && r.KeepDaily == 0 &&
		r.KeepWeekly == 0 && r.KeepMonthly == 0 && r.KeepYearly == 0
}

// SelectSurplus applies the Proxmox PBS/PVE prune-backups algorithm over done
// runs in loc and returns the surplus runs that should be pruned.
//
// Order of evaluation:
//  1. Keep the newest KeepLast runs unconditionally.
//  2. Sequentially for hourly, daily, weekly (ISO-8601 Monday start), monthly,
//     and yearly: skip runs already kept and time buckets already covered by an
//     earlier tier; keep the newest remaining run in each distinct non-empty
//     bucket until the tier's quota is filled.
func SelectSurplus(runs []store.BackupRun, policy Retention, loc *time.Location) []store.BackupRun {
	if policy.KeepAll() || len(runs) == 0 {
		return nil
	}
	if loc == nil {
		loc = time.UTC
	}
	done := make([]store.BackupRun, 0, len(runs))
	for _, r := range runs {
		if r.Status == "done" {
			done = append(done, r)
		}
	}
	if len(done) == 0 {
		return nil
	}
	slices.SortFunc(done, func(a, b store.BackupRun) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})

	kept := make(map[int64]bool, len(done))
	for i := 0; i < len(done) && i < policy.KeepLast; i++ {
		kept[done[i].ID] = true
	}

	tiers := []struct {
		limit int
		key   func(time.Time) string
	}{
		{policy.KeepHourly, func(t time.Time) string { return t.In(loc).Format("2006-01-02 15") }},
		{policy.KeepDaily, func(t time.Time) string { return t.In(loc).Format("2006-01-02") }},
		{policy.KeepWeekly, func(t time.Time) string {
			y, w := t.In(loc).ISOWeek()
			return fmt.Sprintf("%04d-W%02d", y, w)
		}},
		{policy.KeepMonthly, func(t time.Time) string { return t.In(loc).Format("2006-01") }},
		{policy.KeepYearly, func(t time.Time) string { return t.In(loc).Format("2006") }},
	}

	for _, tier := range tiers {
		if tier.limit <= 0 {
			continue
		}
		covered := make(map[string]bool)
		for _, r := range done {
			if kept[r.ID] {
				covered[tier.key(r.StartedAt)] = true
			}
		}
		picked := 0
		for _, r := range done {
			if kept[r.ID] {
				continue
			}
			bucket := tier.key(r.StartedAt)
			if covered[bucket] {
				continue
			}
			covered[bucket] = true
			kept[r.ID] = true
			picked++
			if picked == tier.limit {
				break
			}
		}
	}

	var surplus []store.BackupRun
	for _, r := range done {
		if !kept[r.ID] {
			surplus = append(surplus, r)
		}
	}
	return surplus
}
