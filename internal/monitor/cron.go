package monitor

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronSchedule is a parsed standard 5-field cron expression: minute hour day-of-month month day-of-week.
// Supported syntax per field: "*", numbers, lists "1,2", ranges "1-5", and steps "*/15" or "1-30/5".
// Day-of-week accepts 0-7 (0 and 7 are Sunday). Like Vixie cron, when both day fields are restricted
// a time matches if either day field matches.
type CronSchedule struct {
	expr                          string
	minute, hour, dom, month, dow uint64
	domRestricted, dowRestricted  bool
}

var cronMacros = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
}

// ParseCron parses a cron expression.
func ParseCron(expr string) (*CronSchedule, error) {
	expr = strings.TrimSpace(expr)
	if m, ok := cronMacros[strings.ToLower(expr)]; ok {
		expr = m
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields (minute hour day month weekday), got %d", len(fields))
	}
	s := &CronSchedule{expr: strings.Join(fields, " ")}
	var err error
	if s.minute, _, err = parseCronField(fields[0], 0, 59); err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	if s.hour, _, err = parseCronField(fields[1], 0, 23); err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	if s.dom, s.domRestricted, err = parseCronField(fields[2], 1, 31); err != nil {
		return nil, fmt.Errorf("day of month: %w", err)
	}
	if s.month, _, err = parseCronField(fields[3], 1, 12); err != nil {
		return nil, fmt.Errorf("month: %w", err)
	}
	if s.dow, s.dowRestricted, err = parseCronField(fields[4], 0, 7); err != nil {
		return nil, fmt.Errorf("day of week: %w", err)
	}
	if s.dow&(1<<7) != 0 {
		s.dow |= 1 // 7 == Sunday == 0
	}
	return s, nil
}

func parseCronField(field string, min, max int) (bits uint64, restricted bool, err error) {
	if field == "" {
		return 0, false, fmt.Errorf("empty field")
	}
	for _, part := range strings.Split(field, ",") {
		step := 1
		rangePart := part
		if i := strings.Index(part, "/"); i >= 0 {
			rangePart = part[:i]
			step, err = strconv.Atoi(part[i+1:])
			if err != nil || step <= 0 {
				return 0, false, fmt.Errorf("invalid step in %q", part)
			}
		}
		lo, hi := min, max
		switch {
		case rangePart == "*":
			// A bare "*" leaves the field unrestricted; "*/n" restricts it.
			if step != 1 {
				restricted = true
			}
		case strings.Contains(rangePart, "-"):
			bounds := strings.SplitN(rangePart, "-", 2)
			lo, err = strconv.Atoi(bounds[0])
			if err != nil {
				return 0, false, fmt.Errorf("invalid range start in %q", part)
			}
			hi, err = strconv.Atoi(bounds[1])
			if err != nil {
				return 0, false, fmt.Errorf("invalid range end in %q", part)
			}
			restricted = true
		default:
			lo, err = strconv.Atoi(rangePart)
			if err != nil {
				return 0, false, fmt.Errorf("invalid value %q", part)
			}
			hi = lo
			if strings.Contains(part, "/") {
				hi = max
			}
			restricted = true
		}
		if lo < min || hi > max || lo > hi {
			return 0, false, fmt.Errorf("value out of range %d-%d in %q", min, max, part)
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, restricted, nil
}

// String returns the normalized expression.
func (s *CronSchedule) String() string { return s.expr }

// Matches reports whether t (truncated to the minute) is a scheduled time.
func (s *CronSchedule) Matches(t time.Time) bool {
	if s.minute&(1<<uint(t.Minute())) == 0 || s.hour&(1<<uint(t.Hour())) == 0 || s.month&(1<<uint(t.Month())) == 0 {
		return false
	}
	domMatch := s.dom&(1<<uint(t.Day())) != 0
	dowMatch := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domRestricted && s.dowRestricted {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the first scheduled minute strictly after t, searching up to ~4 years ahead.
func (s *CronSchedule) Next(t time.Time) (time.Time, bool) {
	cur := t.Truncate(time.Minute).Add(time.Minute)
	limit := cur.AddDate(4, 0, 0)
	for cur.Before(limit) {
		if s.month&(1<<uint(cur.Month())) == 0 {
			cur = time.Date(cur.Year(), cur.Month(), 1, 0, 0, 0, 0, cur.Location()).AddDate(0, 1, 0)
			continue
		}
		if !s.dayMatches(cur) {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, cur.Location()).AddDate(0, 0, 1)
			continue
		}
		if s.hour&(1<<uint(cur.Hour())) == 0 {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour(), 0, 0, 0, cur.Location()).Add(time.Hour)
			continue
		}
		if s.minute&(1<<uint(cur.Minute())) == 0 {
			cur = cur.Add(time.Minute)
			continue
		}
		return cur, true
	}
	return time.Time{}, false
}

func (s *CronSchedule) dayMatches(t time.Time) bool {
	domMatch := s.dom&(1<<uint(t.Day())) != 0
	dowMatch := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domRestricted && s.dowRestricted {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// DueSince reports whether at least one scheduled minute falls in (since, now].
func (s *CronSchedule) DueSince(since, now time.Time) bool {
	next, ok := s.Next(since)
	return ok && !next.After(now)
}
