package updater

import (
	"testing"
	"time"
)

func TestLateAtTheBoundOrTheDeadline(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	for _, c := range []struct {
		name            string
		until, deadline time.Time
		bounded, want   bool
	}{
		{"before", now.Add(1), time.Time{}, false, false},
		{"at-bound", now, time.Time{}, false, true},
		{"at-deadline", now.Add(1), now, true, true},
		{"before-deadline", now.Add(1), now.Add(1), true, false},
		{"unused-deadline", now.Add(1), now, false, false},
	} {
		if got := Late(c.until, c.deadline, c.bounded, clock); got != c.want {
			t.Fatalf("%s: %v", c.name, got)
		}
	}
}
