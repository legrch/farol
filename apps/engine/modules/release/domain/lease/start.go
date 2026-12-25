package lease

import (
	"regexp"
	"slices"
	"strconv"
	"time"
)

var (
	months    = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	startForm = regexp.MustCompile(`^(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+(\d{1,2}) (\d{2}):(\d{2}):(\d{2}) (\d{4})$`)
)

const maxStartBytes = 128

// ValidStart is whether text is a process start as ps prints it.
func ValidStart(text string) bool {
	return len(text) <= maxStartBytes && startForm.MatchString(text)
}

// Instant is the start as epoch milliseconds. ps prints it in local time, and one
// wall clock is one instant only when exactly one offset in force around it maps
// back to it: the hour that a clock change repeats names two, the hour that it
// skips names none, and neither is guessed.
func Instant(text string, zone *time.Location) (int64, bool) {
	match := startForm.FindStringSubmatch(text)
	if match == nil || !ValidStart(text) {
		return 0, false
	}
	var part [5]int
	for i := range part {
		// The form has digits there.
		part[i], _ = strconv.Atoi(match[i+2])
	}
	month := time.Month(slices.Index(months, match[1]) + 1)
	wall := time.Date(part[4], month, part[0], part[1], part[2], part[3], 0, time.UTC).UnixMilli()
	offset := func(at int64) int64 {
		_, seconds := time.UnixMilli(at).In(zone).Zone()
		return int64(seconds) * 1000
	}
	const day = 86_400_000
	var instants []int64
	for _, east := range []int64{offset(wall - day), offset(wall + day)} {
		if at := wall - east; offset(at) == east && !slices.Contains(instants, at) {
			instants = append(instants, at)
		}
	}
	if len(instants) != 1 {
		return 0, false
	}
	return instants[0], true
}
