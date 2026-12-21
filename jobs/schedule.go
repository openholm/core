package jobs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// schedule is a parsed Def.Schedule: every d, or daily at hour:min UTC.
type schedule struct {
	every     time.Duration
	hour, min int
}

var dailyPattern = regexp.MustCompile(`^daily ([01][0-9]|2[0-3]):([0-5][0-9])$`)

// minEvery keeps "every" schedules from turning into a busy loop.
const minEvery = time.Minute

// parseSchedule reads "every <Go duration>" (at least 1m) or "daily HH:MM" (UTC).
func parseSchedule(s string) (schedule, error) {
	if m := dailyPattern.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		return schedule{hour: h, min: mm}, nil
	}
	if d, ok := strings.CutPrefix(s, "every "); ok {
		every, err := time.ParseDuration(d)
		if err == nil && every >= minEvery {
			return schedule{every: every}, nil
		}
	}
	return schedule{}, fmt.Errorf("schedule %q: use \"every 15m\" (1m or more) or \"daily HH:MM\" (UTC)", s)
}

// next is the first run time after now.
func (s schedule) next(now time.Time) time.Time {
	if s.every > 0 {
		return now.Add(s.every)
	}
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), s.hour, s.min, 0, 0, time.UTC)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}
