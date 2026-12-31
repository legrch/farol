package audit

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	segmentName     = regexp.MustCompile(`^[0-9]{13}-[a-f0-9-]{36}\.jsonl$`)
	diagnosticsName = regexp.MustCompile(`^[0-9]{13}-[a-f0-9-]{36}\.diagnostics\.json$`)
	writerName      = regexp.MustCompile(`^[0-9]{13}-[a-f0-9-]{36}$`)
)

const diagnosticsBudget = 65536

// Segment reports that name is a segment of the log.
func Segment(name string) bool {
	return segmentName.MatchString(name)
}

// DiagnosticsFile reports that name holds one writer's counters.
func DiagnosticsFile(name string) bool {
	return diagnosticsName.MatchString(name)
}

// Writer reports that name may be a writer's.
func Writer(name string) bool {
	return writerName.MatchString(name)
}

// Index is what a segment's side file records: the time of its oldest and newest
// readable entry and the number of its lines. A segment nothing of which can be
// read has no times, and no lines where they could not even be counted.
type Index struct {
	First *int64 `json:"first"`
	Last  *int64 `json:"last"`
	Count int    `json:"count"`
}

// Retained is one segment as retention sees it.
type Retained struct {
	Name  string
	Size  int64
	Index Index
}

func newest(segment Retained) int64 {
	if segment.Index.Last == nil {
		return math.MinInt64
	}
	return *segment.Index.Last
}

// Order puts segments newest first by their last observation, then by name. A
// name's time orders writes of equal timestamps, never their age. A segment with
// no readable entry comes last, so that it goes before readable history and
// never pushes any of it past a budget.
func Order(segments []Retained) {
	slices.SortStableFunc(segments, func(a, b Retained) int {
		if x, y := newest(a), newest(b); x != y {
			if x > y {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Name, a.Name)
	})
}

// Doomed names the segments to delete from an ordered list: older than the
// window, or past the byte or entry budget counted from the newest.
func Doomed(ordered []Retained, now int64, limits Limits) []string {
	cutoff := limits.Cutoff(now)
	var bytes int64
	entries := 0
	var doomed []string
	for _, segment := range ordered {
		bytes += segment.Size + int64(len(Marshal(segment.Index)))
		entries += segment.Index.Count
		if (segment.Index.Last != nil && *segment.Index.Last < cutoff) || bytes > limits.Bytes || entries > limits.Entries {
			doomed = append(doomed, segment.Name)
		}
	}
	return doomed
}

// written is the time a file's name begins with.
func written(name string) int64 {
	value, _ := strconv.ParseInt(name[:min(13, len(name))], 10, 64)
	return value
}

// Expired reports that a diagnostics file goes: past the small budget all of
// them share, or older than the window. bytes counts this file too.
func Expired(name string, bytes, now int64, limits Limits) bool {
	return bytes > diagnosticsBudget || written(name) < limits.Cutoff(now)
}

// Stale reports that a diagnostics file is too old to be read.
func Stale(name string, now int64, limits Limits) bool {
	return written(name) < limits.Cutoff(now)
}

// StaleFrom is the first time at which a diagnostics file is Stale.
func StaleFrom(name string, limits Limits) int64 {
	return limits.Leaves(written(name))
}
