package task

import "testing"

func admissionFixture() AdmissionBinding {
	return AdmissionBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn-1"}
}

func TestAdmissionBindingValidRequiresEveryIdentity(t *testing.T) {
	if !admissionFixture().Valid() {
		t.Fatal("complete binding rejected")
	}
	for name, mutate := range map[string]func(*AdmissionBinding){
		"owner":       func(b *AdmissionBinding) { b.OwnerID = "" },
		"session":     func(b *AdmissionBinding) { b.SessionID = "" },
		"task":        func(b *AdmissionBinding) { b.TaskID = "" },
		"epoch":       func(b *AdmissionBinding) { b.TaskEpoch = 0 },
		"participant": func(b *AdmissionBinding) { b.ParticipantID = "" },
		"turn":        func(b *AdmissionBinding) { b.TurnID = "" },
	} {
		b := admissionFixture()
		mutate(&b)
		if b.Valid() {
			t.Fatalf("binding without %s accepted", name)
		}
	}
}

func TestAdmissionBindingAdvancesOnlyForwardInSameIdentity(t *testing.T) {
	old := admissionFixture()
	next := old
	next.TaskEpoch, next.TurnID = 2, "turn-2"
	if !next.Advances(old) {
		t.Fatal("forward epoch with a new turn rejected")
	}
	if old.Advances(old) {
		t.Fatal("identical binding advanced")
	}
	sameTurn := next
	sameTurn.TurnID = old.TurnID
	if sameTurn.Advances(old) {
		t.Fatal("reused turn advanced")
	}
	other := next
	other.TaskID = "other"
	if other.Advances(old) {
		t.Fatal("different task advanced")
	}
	if old.Advances(next) {
		t.Fatal("older epoch advanced")
	}
}

func TestAdmissionStateValidIsClosed(t *testing.T) {
	for _, s := range []AdmissionState{AdmissionActive, AdmissionClosed, AdmissionRevoked} {
		if !s.Valid() {
			t.Fatalf("%q rejected", s)
		}
	}
	for _, s := range []AdmissionState{"", "Active", "unknown"} {
		if s.Valid() {
			t.Fatalf("%q accepted", s)
		}
	}
}
