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
