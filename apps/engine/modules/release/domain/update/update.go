// Package update decides which releases can be staged and when they may replace the app.
package update

import (
	"strconv"
	"strings"
)

type Release struct {
	Version string
	Build   string
}

// Newer requires two independent advances, even across a major release.
func Newer(offered, installed Release) bool {
	next, valid := triple(offered.Version)
	current, known := triple(installed.Version)
	if !valid || !known || !higher(next, current) {
		return false
	}
	build, ok := number(offered.Build)
	previous, readable := number(installed.Build)
	return ok && readable && previous > 0 && build > previous && len(offered.Build) <= 9
}

func number(s string) (uint64, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil && strconv.FormatUint(n, 10) == s
}

func triple(s string) ([3]uint64, bool) {
	var result [3]uint64
	parts := strings.Split(s, ".")
	if len(parts) != len(result) {
		return result, false
	}
	for i, part := range parts {
		n, ok := number(part)
		if !ok {
			return result, false
		}
		result[i] = n
	}
	return result, true
}

func higher(next, current [3]uint64) bool {
	for i, n := range next {
		if n != current[i] {
			return n > current[i]
		}
	}
	return false
}

type Place struct {
	Framework    bool
	Feed         bool
	Key          bool
	Writable     bool
	Translocated bool
}

func Enabled(place Place) bool {
	return place.Framework && place.Feed && place.Key
}

func Possible(place Place) bool {
	return Enabled(place) && place.Writable && !place.Translocated
}

type State string

const (
	Idle     State = "idle"
	Checking State = "checking"
	Current  State = "current"
	Ready    State = "ready"
	Failed   State = "failed"
	Blocked  State = "blocked"
)

type Status struct {
	State   State
	Version string
}

func (s Status) Valid() bool {
	switch s.State {
	case Ready:
		_, valid := triple(s.Version)
		return valid
	case Idle, Checking, Current, Failed, Blocked:
		return s.Version == ""
	default:
		return false
	}
}

type Ended struct {
	Code    int
	Drained bool
	Restart bool
}

// Install uses the launcher's result after it reaps the desktop. The desktop
// confirms and records all work before the exact drained Quit frame, then
// deliberately sends itself SIGKILL. The launcher reports zero for that exit.
func Install(ended Ended, staged bool) bool {
	return staged && ended.Drained && ended.Code == 0
}

func Reopen(ended Ended, staged bool) bool {
	return Install(ended, staged) && ended.Restart
}
