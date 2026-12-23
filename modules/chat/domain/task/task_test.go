package task

import (
	"testing"
	"time"
)

var made = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func TestATaskExpiresAtItsMomentAndNotBefore(t *testing.T) {
	held := Task{Until: made.Add(Lifetime)}
	if Lifetime != 10*time.Minute || held.Expired(made.Add(Lifetime-time.Nanosecond)) || !held.Expired(made.Add(Lifetime)) {
		t.Fatal("lifetime")
	}
}

// The monotonic clock stands still while the Mac sleeps and the wall clock may
// be set back: what has passed on either one ends the task.
func TestEitherClockEndsATask(t *testing.T) {
	for _, row := range []struct {
		name            string
		monotonic, wall time.Duration
		ended           bool
	}{
		{"time is left on both", time.Minute, time.Minute, false},
		{"the wall clock jumped forward over a sleep", 9 * time.Minute, -6 * time.Hour, true},
		{"the wall clock was set back", 0, time.Hour, true},
		{"the wall clock reached the moment", time.Minute, 0, true},
	} {
		if passed(row.monotonic, row.wall) != row.ended {
			t.Error(row.name)
		}
	}
}

func TestAWorkspaceIsVerifiedOnlyUnderTheSettingsItWasCheckedUnder(t *testing.T) {
	s := Settings{Generation: "3", Verified: "a", VerifiedGeneration: "3", Workspaces: []Workspace{{ID: "a"}}}
	if !s.verified("a") || s.verified("b") {
		t.Fatal(s)
	}
	s.VerifiedGeneration = "2"
	if s.verified("a") {
		t.Fatal("an earlier check counted")
	}
	s.VerifiedGeneration, s.Workspaces = "3", nil
	if s.verified("a") {
		t.Fatal("a removed workspace counted")
	}
}
