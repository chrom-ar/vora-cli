package cli

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

var daysRe = regexp.MustCompile(`^(\d+)d$`)

// maxDays is the most days a time.Duration holds.
const maxDays = int(math.MaxInt64 / int64(24*time.Hour))

// whenFlag reads a time flag: a date (UTC midnight), an RFC 3339 time,
// or a duration back from now (24h, 7d). It gives RFC 3339 in UTC, or ""
// for "".
func whenFlag(name, value string, now time.Time) (string, error) {
	if value == "" {
		return "", nil
	}
	if t, err := time.Parse(time.DateOnly, value); err == nil {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	if d, ok := backFromNow(value); ok {
		return now.Add(-d).UTC().Format(time.RFC3339Nano), nil
	}
	return "", usageError{fmt.Errorf("--%s takes a date (2026-12-01), a time (RFC 3339) or a duration back from now (24h, 7d)", name)}
}

func backFromNow(s string) (time.Duration, bool) {
	if m := daysRe.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[1])
		return time.Duration(n) * 24 * time.Hour, err == nil && n > 0 && n <= maxDays
	}
	d, err := time.ParseDuration(s)
	return d, err == nil && d > 0
}
