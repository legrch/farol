package source

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

var isoPattern = regexp.MustCompile(`^(?:[0-9]{4}|[+-][0-9]{6})-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$`)

// JS toISOString uses 4 digits for 0..9999 and signed 6 digits otherwise.
func iso(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	y := t.Year()
	year := fmt.Sprintf("%04d", y)
	if y < 0 {
		year = fmt.Sprintf("-%06d", -y)
	} else if y > 9999 {
		year = fmt.Sprintf("+%06d", y)
	}
	return year + t.Format("-01-02T15:04:05.000Z")
}

func timestamp(s string) (int64, bool) {
	if !isoPattern.MatchString(s) {
		return 0, false
	}
	end := 4
	if s[0] == '+' || s[0] == '-' {
		end = 7
	}
	year, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0, false
	}
	// Parse calendar fields against a leap reference year, then round-trip with
	// the actual year to reject rollover dates and noncanonical extended years.
	reference, err := time.ParseInLocation("2006-01-02T15:04:05.000Z", "2000"+s[end:], time.UTC)
	if err != nil {
		return 0, false
	}
	t := time.Date(year, reference.Month(), reference.Day(), reference.Hour(), reference.Minute(), reference.Second(), reference.Nanosecond(), time.UTC)
	ms := t.UnixMilli()
	return ms, ms >= -maxDate && ms <= maxDate && iso(ms) == s
}
