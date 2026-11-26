package backup

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxScheduleScanYears = 28

var scheduleAliases = map[string]string{
	"minutely":     "*-*-* *:*",
	"hourly":       "*-*-* *:00",
	"daily":        "*-*-* 00:00",
	"weekly":       "mon *-*-* 00:00",
	"monthly":      "*-*-01 00:00",
	"yearly":       "*-01-01 00:00",
	"annually":     "*-01-01 00:00",
	"quarterly":    "*-01,04,07,10-01 00:00",
	"semiannually": "*-01,07-01 00:00",
}

var weekdayNames = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday,
	"mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tuesday": time.Tuesday,
	"wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thursday": time.Thursday,
	"fri": time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

type yearRule struct {
	start, end, step int
	wildcard         bool
}

func (r yearRule) match(y int) bool {
	if r.wildcard {
		if r.step <= 1 {
			return true
		}
		return (y-r.start)%r.step == 0
	}
	if y < r.start || y > r.end {
		return false
	}
	return (y-r.start)%r.step == 0
}

// Schedule is a parsed Proxmox / systemd OnCalendar-style backup schedule at
// minute granularity.
type Schedule struct {
	raw     string
	dow     [7]bool
	years   []yearRule
	months  [13]bool
	days    [32]bool
	hours   [24]bool
	minutes [60]bool
}

func (s *Schedule) String() string { return s.raw }

// ParseSchedule parses a Proxmox / systemd OnCalendar expression such as
// "daily", "02:00", "*:0/15", "mon..fri 03:30", or "*-*-01 00:00".
func ParseSchedule(expr string) (*Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("schedule: expression must not be empty")
	}
	expanded := trimmed
	if alias, ok := scheduleAliases[strings.ToLower(trimmed)]; ok {
		expanded = alias
	}
	tokens := strings.Fields(expanded)
	if len(tokens) == 0 || len(tokens) > 3 {
		return nil, fmt.Errorf("schedule: %q has too many parts", expr)
	}

	var dowSpec, dateSpec, timeSpec string
	for _, tok := range tokens {
		switch {
		case strings.Contains(tok, ":"):
			if timeSpec != "" {
				return nil, fmt.Errorf("schedule: %q specifies time more than once", expr)
			}
			timeSpec = tok
		case strings.Contains(tok, "-"):
			if dateSpec != "" || timeSpec != "" {
				return nil, fmt.Errorf("schedule: %q has misplaced date %q", expr, tok)
			}
			dateSpec = tok
		default:
			if dowSpec != "" || dateSpec != "" || timeSpec != "" {
				return nil, fmt.Errorf("schedule: %q has unexpected token %q", expr, tok)
			}
			dowSpec = tok
		}
	}

	s := &Schedule{raw: trimmed}
	if dowSpec == "" {
		for i := range s.dow {
			s.dow[i] = true
		}
	} else if err := parseWeekdays(dowSpec, &s.dow); err != nil {
		return nil, fmt.Errorf("schedule: %w", err)
	}

	if dateSpec == "" {
		s.years = []yearRule{{wildcard: true, step: 1}}
		for m := 1; m <= 12; m++ {
			s.months[m] = true
		}
		for d := 1; d <= 31; d++ {
			s.days[d] = true
		}
	} else if err := parseDate(dateSpec, s); err != nil {
		return nil, fmt.Errorf("schedule: %w", err)
	}

	if timeSpec == "" {
		s.hours[0] = true
		s.minutes[0] = true
	} else if err := parseTime(timeSpec, s); err != nil {
		return nil, fmt.Errorf("schedule: %w", err)
	}

	return s, nil
}

func parseWeekdays(spec string, out *[7]bool) error {
	for item := range strings.SplitSeq(spec, ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			return fmt.Errorf("empty weekday in %q", spec)
		}
		if item == "*" {
			for i := range out {
				out[i] = true
			}
			continue
		}
		if startStr, endStr, hasRange := strings.Cut(item, ".."); hasRange {
			start, ok1 := weekdayNames[startStr]
			end, ok2 := weekdayNames[endStr]
			if !ok1 || !ok2 {
				return fmt.Errorf("invalid weekday range %q", item)
			}
			for d := start; ; d = (d + 1) % 7 {
				out[d] = true
				if d == end {
					break
				}
			}
			continue
		}
		day, ok := weekdayNames[item]
		if !ok {
			return fmt.Errorf("unknown weekday %q", item)
		}
		out[day] = true
	}
	return nil
}

func parseDate(spec string, s *Schedule) error {
	parts := strings.Split(spec, "-")
	var yearSpec, monthSpec, daySpec string
	switch len(parts) {
	case 2:
		yearSpec, monthSpec, daySpec = "*", parts[0], parts[1]
	case 3:
		yearSpec, monthSpec, daySpec = parts[0], parts[1], parts[2]
	default:
		return fmt.Errorf("invalid date %q (expected YYYY-MM-DD or MM-DD)", spec)
	}
	years, err := parseYearField(yearSpec)
	if err != nil {
		return err
	}
	months, err := parseIntField(monthSpec, 1, 12)
	if err != nil {
		return fmt.Errorf("month %q: %w", monthSpec, err)
	}
	days, err := parseIntField(daySpec, 1, 31)
	if err != nil {
		return fmt.Errorf("day %q: %w", daySpec, err)
	}
	s.years = years
	for _, m := range months {
		s.months[m] = true
	}
	for _, d := range days {
		s.days[d] = true
	}
	return nil
}

func parseTime(spec string, s *Schedule) error {
	parts := strings.Split(spec, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return fmt.Errorf("invalid time %q (expected HH:MM)", spec)
	}
	if len(parts) == 3 {
		sec := strings.TrimSpace(parts[2])
		if sec != "0" && sec != "00" && sec != "*" {
			return fmt.Errorf("seconds %q are not supported; schedules run at minute granularity", sec)
		}
	}
	hours, err := parseIntField(parts[0], 0, 23)
	if err != nil {
		return fmt.Errorf("hour %q: %w", parts[0], err)
	}
	minutes, err := parseIntField(parts[1], 0, 59)
	if err != nil {
		return fmt.Errorf("minute %q: %w", parts[1], err)
	}
	for _, h := range hours {
		s.hours[h] = true
	}
	for _, m := range minutes {
		s.minutes[m] = true
	}
	return nil
}

func parseYearField(spec string) ([]yearRule, error) {
	var rules []yearRule
	for item := range strings.SplitSeq(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("empty year item in %q", spec)
		}
		base, stepStr, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("invalid year step %q", item)
			}
			step = n
		}
		if base == "*" {
			rules = append(rules, yearRule{wildcard: true, start: 1970, step: step})
			continue
		}
		if startStr, endStr, hasRange := strings.Cut(base, ".."); hasRange {
			start, err1 := strconv.Atoi(startStr)
			end, err2 := strconv.Atoi(endStr)
			if err1 != nil || err2 != nil || start < 1970 || end > 2999 || start > end {
				return nil, fmt.Errorf("invalid year range %q", item)
			}
			rules = append(rules, yearRule{start: start, end: end, step: step})
			continue
		}
		y, err := strconv.Atoi(base)
		if err != nil || y < 1970 || y > 2999 {
			return nil, fmt.Errorf("invalid year %q", item)
		}
		end := y
		if hasStep {
			end = 2999
		}
		rules = append(rules, yearRule{start: y, end: end, step: step})
	}
	return rules, nil
}

func parseIntField(spec string, minVal, maxVal int) ([]int, error) {
	var out []int
	for item := range strings.SplitSeq(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("empty item")
		}
		base, stepStr, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("invalid step in %q", item)
			}
			step = n
		}
		var start, end int
		switch {
		case base == "*":
			start, end = minVal, maxVal
		case strings.Contains(base, ".."):
			startStr, endStr, _ := strings.Cut(base, "..")
			var err1, err2 error
			start, err1 = strconv.Atoi(startStr)
			end, err2 = strconv.Atoi(endStr)
			if err1 != nil || err2 != nil || start < minVal || end > maxVal || start > end {
				return nil, fmt.Errorf("invalid range %q (allowed %d..%d)", item, minVal, maxVal)
			}
		default:
			v, err := strconv.Atoi(base)
			if err != nil || v < minVal || v > maxVal {
				return nil, fmt.Errorf("invalid value %q (allowed %d..%d)", item, minVal, maxVal)
			}
			start = v
			if hasStep {
				end = maxVal
			} else {
				end = v
			}
		}
		for v := start; v <= end; v += step {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (s *Schedule) matchYear(y int) bool {
	for _, r := range s.years {
		if r.match(y) {
			return true
		}
	}
	return false
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func nextMatch(flags []bool, from int) int {
	for i := from; i < len(flags); i++ {
		if flags[i] {
			return i
		}
	}
	return -1
}

func prevMatch(flags []bool, from int) int {
	for i := min(from, len(flags)-1); i >= 0; i-- {
		if flags[i] {
			return i
		}
	}
	return -1
}

// Next returns the earliest scheduled time strictly after after, in after's location.
func (s *Schedule) Next(after time.Time) (time.Time, bool) {
	loc := after.Location()
	start := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), 0, 0, loc)
	if !start.After(after) {
		start = start.Add(time.Minute)
	}
	y, mon, day, hr, minVal := start.Year(), int(start.Month()), start.Day(), start.Hour(), start.Minute()
	maxYear := y + maxScheduleScanYears

	for y <= maxYear {
		if !s.matchYear(y) {
			y, mon, day, hr, minVal = y+1, 1, 1, 0, 0
			continue
		}
		m := nextMatch(s.months[:], mon)
		if m < 0 {
			y, mon, day, hr, minVal = y+1, 1, 1, 0, 0
			continue
		}
		if m > mon {
			mon, day, hr, minVal = m, 1, 0, 0
		}
		dim := daysInMonth(y, time.Month(mon))
		foundDay := -1
		for d := day; d <= dim; d++ {
			if s.days[d] && s.dow[time.Date(y, time.Month(mon), d, 12, 0, 0, 0, loc).Weekday()] {
				foundDay = d
				break
			}
		}
		if foundDay < 0 {
			mon++
			if mon > 12 {
				y, mon = y+1, 1
			}
			day, hr, minVal = 1, 0, 0
			continue
		}
		if foundDay > day {
			day, hr, minVal = foundDay, 0, 0
		}
		h := nextMatch(s.hours[:], hr)
		if h < 0 {
			day++
			if day > dim {
				mon++
				if mon > 12 {
					y, mon = y+1, 1
				}
				day = 1
			}
			hr, minVal = 0, 0
			continue
		}
		if h > hr {
			hr, minVal = h, 0
		}
		mi := nextMatch(s.minutes[:], minVal)
		if mi < 0 {
			hr++
			minVal = 0
			if hr > 23 {
				hr = 0
				day++
				if day > dim {
					mon++
					if mon > 12 {
						y, mon = y+1, 1
					}
					day = 1
				}
			}
			continue
		}
		cand := time.Date(y, time.Month(mon), day, hr, mi, 0, 0, loc)
		// Skip nonexistent local wall-clock times (DST spring-forward gap).
		if cand.Hour() != hr || cand.Minute() != mi || !cand.After(after) {
			minVal = mi + 1
			continue
		}
		return cand, true
	}
	return time.Time{}, false
}

// LastAtOrBefore returns the most recent scheduled time at or before at, in at's location.
func (s *Schedule) LastAtOrBefore(at time.Time) (time.Time, bool) {
	loc := at.Location()
	y, mon, day, hr, minVal := at.Year(), int(at.Month()), at.Day(), at.Hour(), at.Minute()
	minYear := max(1970, y-maxScheduleScanYears)

	stepBackDay := func() {
		day--
		if day < 1 {
			mon--
			if mon < 1 {
				y, mon = y-1, 12
			}
			day = daysInMonth(y, time.Month(mon))
		}
		hr, minVal = 23, 59
	}

	for y >= minYear {
		if !s.matchYear(y) {
			y, mon, day, hr, minVal = y-1, 12, 31, 23, 59
			continue
		}
		m := prevMatch(s.months[:], mon)
		if m < 1 {
			y, mon, day, hr, minVal = y-1, 12, 31, 23, 59
			continue
		}
		if m < mon {
			mon = m
			day = daysInMonth(y, time.Month(mon))
			hr, minVal = 23, 59
		}
		dim := daysInMonth(y, time.Month(mon))
		if day > dim {
			day, hr, minVal = dim, 23, 59
		}
		foundDay := -1
		for d := day; d >= 1; d-- {
			if s.days[d] && s.dow[time.Date(y, time.Month(mon), d, 12, 0, 0, 0, loc).Weekday()] {
				foundDay = d
				break
			}
		}
		if foundDay < 0 {
			mon--
			if mon < 1 {
				y, mon = y-1, 12
			}
			day = daysInMonth(y, time.Month(mon))
			hr, minVal = 23, 59
			continue
		}
		if foundDay < day {
			day, hr, minVal = foundDay, 23, 59
		}
		h := prevMatch(s.hours[:], hr)
		if h < 0 {
			stepBackDay()
			continue
		}
		if h < hr {
			hr, minVal = h, 59
		}
		mi := prevMatch(s.minutes[:], minVal)
		if mi < 0 {
			hr--
			minVal = 59
			if hr < 0 {
				stepBackDay()
			}
			continue
		}
		cand := time.Date(y, time.Month(mon), day, hr, mi, 0, 0, loc)
		if cand.Hour() != hr || cand.Minute() != mi || cand.After(at) {
			minVal = mi - 1
			if minVal < 0 {
				hr--
				minVal = 59
				if hr < 0 {
					stepBackDay()
				}
			}
			continue
		}
		return cand, true
	}
	return time.Time{}, false
}

// NextN returns up to n scheduled occurrences strictly after after.
func (s *Schedule) NextN(after time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	cursor := after
	for len(out) < n {
		next, ok := s.Next(cursor)
		if !ok {
			break
		}
		out = append(out, next)
		cursor = next
	}
	return out
}
