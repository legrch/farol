package task

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

var made = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func TestATaskExpiresAtItsMomentAndNotBefore(t *testing.T) {
	held := Task{until: made.Add(Lifetime)}
	if Lifetime != 10*time.Minute || held.Expired(made.Add(Lifetime-time.Nanosecond)) || !held.Expired(made.Add(Lifetime)) {
		t.Fatal("lifetime")
	}
}

// The monotonic clock stands still while the Mac sleeps and the wall clock may
// be set back: what has passed on either one ends the task.
func TestEitherClockEndsATask(t *testing.T) {
	for _, row := range []struct {
		name      string
		monotonic time.Duration
		wall      time.Duration
		ended     bool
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
	s := Settings{
		Generation:         "3",
		Verified:           "a",
		VerifiedGeneration: "3",
		Workspaces:         []Workspace{{ID: "a"}},
	}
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

func TestDispatchRequiresTheStagedPreviewOfThisOwner(t *testing.T) {
	const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	held, err := New(id, operation.Attachment)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Dispatch(id); err != domain.ErrOperationTransition {
		t.Fatal("sent before staging", err)
	}
	held = held.Preview([]File{{Name: "one.txt"}}, made)
	if next, err := held.Dispatch("7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"); err == nil || next.Sent() {
		t.Fatal("another preview spent the send")
	}
	if next, err := held.Dispatch(id); err != nil || !next.Sent() || held.Sent() {
		t.Fatal(next, err)
	}
}
