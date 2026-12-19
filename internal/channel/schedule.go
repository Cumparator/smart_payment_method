package channel

import (
	"fmt"
	"strings"
	"time"
)

// IsWithinSchedule accepts "24x7", an empty schedule (no restriction), or
// "HH:MM-HH:MM". The interval is start-inclusive/end-exclusive and is evaluated
// strictly in UTC. Overnight ranges such as 22:00-06:00 are supported.
func IsWithinSchedule(schedule string, now time.Time) (bool, error) {
	schedule = strings.TrimSpace(schedule)
	if schedule == "" || strings.EqualFold(schedule, "24x7") {
		return true, nil
	}

	parts := strings.Split(schedule, "-")
	if len(parts) != 2 {
		return false, fmt.Errorf("invalid schedule %q: expected HH:MM-HH:MM or 24x7", schedule)
	}
	start, err := parseClockMinutes(parts[0])
	if err != nil {
		return false, fmt.Errorf("invalid schedule %q: %w", schedule, err)
	}
	end, err := parseClockMinutes(parts[1])
	if err != nil {
		return false, fmt.Errorf("invalid schedule %q: %w", schedule, err)
	}
	if start == end {
		return false, fmt.Errorf("invalid schedule %q: start and end are equal", schedule)
	}

	utc := now.UTC()
	current := utc.Hour()*60 + utc.Minute()
	if start < end {
		return current >= start && current < end, nil
	}
	return current >= start || current < end, nil
}

func parseClockMinutes(value string) (int, error) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(value))
	if err != nil {
		return 0, err
	}
	return parsed.Hour()*60 + parsed.Minute(), nil
}
