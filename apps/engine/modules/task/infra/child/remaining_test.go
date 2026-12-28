package child

import (
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestRemainingLooksOnlyAtAChildThatCanBeNamed(t *testing.T) {
	root := profile.Root{Path: "/fixture/task", ProfileID: "profile"}
	for serves, unread := range map[bool]string{false: "none", true: "unknown"} {
		// What was seen once is not forgotten when the child is gone.
		var asked []profile.Root
		look := func(r profile.Root) (unfinished, ever, whole bool) { asked = append(asked, r); return true, true, true }
		child := &childDouble{roots: []profile.Root{root, {}}, errs: []error{nil, errors.New("gone")}}
		on := !serves
		current := func() bool { return on }
		remaining := Remaining(child, look, current, &Seen{})
		on = serves // Known only once the start composed the handoff.
		var absent *childDouble
		if first, gone, none := remaining(), remaining(), Remaining(absent, look, current, &Seen{})(); first != "some" || gone != "unknown" || none != unread || !slices.Equal(asked, []profile.Root{root}) {
			t.Fatal(serves, first, gone, none, asked)
		}
	}
}

// A journal that does not show everything holds an update back only where the run
// serves the handoff, or where a task was handed off before.
func TestRemainingIsUnsureOnlyWhereTheHandoffWasUsed(t *testing.T) {
	for name, tc := range map[string]struct {
		unfinished, ever, whole bool
		off, on                 string
	}{
		"no task, or no journal":      {whole: true, off: "none", on: "none"},
		"all at their end":            {ever: true, whole: true, off: "none", on: "none"},
		"one unfinished":              {unfinished: true, ever: true, whole: true, off: "some", on: "some"},
		"one unfinished, not settled": {unfinished: true, ever: true, off: "some", on: "some"},
		"handed off before":           {ever: true, off: "unknown", on: "unknown"},
		"cannot be read":              {off: "none", on: "unknown"},
	} {
		look := func(profile.Root) (unfinished, ever, whole bool) { return tc.unfinished, tc.ever, tc.whole }
		for serves, want := range map[bool]string{false: tc.off, true: tc.on} {
			child := &childDouble{roots: []profile.Root{{}}, errs: []error{nil}}
			if got := Remaining(child, look, func() bool { return serves }, &Seen{})(); got != want {
				t.Error(name, serves, got)
			}
		}
	}
}

// Two who ask share what the run has seen: the one that finds the journal broken
// knows that a task was handed off, also when it never looked before.
func TestRemainingKeepsWhatTheRunHasSeen(t *testing.T) {
	never := func() bool { return false }
	named := func() *childDouble { return &childDouble{roots: []profile.Root{{}}, errs: []error{nil}} }
	unfinished := func(profile.Root) (bool, bool, bool) { return true, true, true }
	settled := func(profile.Root) (bool, bool, bool) { return false, true, true }
	broken := func(profile.Root) (bool, bool, bool) { return false, false, false }
	seen := &Seen{}
	for _, step := range []struct {
		look func(profile.Root) (bool, bool, bool)
		want string
	}{{broken, "none"}, {unfinished, "some"}, {broken, "unknown"}, {settled, "none"}, {broken, "unknown"}} {
		if got := Remaining(named(), step.look, never, seen)(); got != step.want {
			t.Fatal(got, step.want)
		}
	}
}
