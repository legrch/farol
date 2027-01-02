package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func admissionFixture() AdmissionBinding {
	return AdmissionBinding{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        "task",
		TaskEpoch:     1,
		ParticipantID: "participant",
		TurnID:        "turn-1",
	}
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

func TestAdmissionBindingCurrentKeepsEveryIdentity(t *testing.T) {
	for name, c := range map[string]struct {
		admission AdmissionBinding
		want      CurrentBinding
	}{
		"none": {},
		"whole": {AdmissionBinding{
			OwnerID:       "o",
			SessionID:     "s",
			TaskID:        "t",
			TaskEpoch:     3,
			ParticipantID: "p",
			TurnID:        "u",
		},
			CurrentBinding{
				OwnerID:       "o",
				SessionID:     "s",
				TaskID:        "t",
				TaskEpoch:     3,
				ParticipantID: "p",
				TurnID:        "u",
			}},
	} {
		if got := c.admission.Current(); got != c.want {
			t.Error(name, got)
		}
	}
}

func TestATaskFollowsTheCurrentAdmission(t *testing.T) {
	for _, c := range []struct {
		current AdmissionState
		next    AdmissionState
		want    AdmissionState
	}{
		{AdmissionRevoked, AdmissionActive, AdmissionRevoked},
		{AdmissionRevoked, AdmissionClosed, AdmissionRevoked},
		{AdmissionClosed, AdmissionActive, AdmissionClosed},
		{AdmissionClosed, AdmissionRevoked, AdmissionRevoked},
		{AdmissionActive, AdmissionClosed, AdmissionClosed},
	} {
		next := Task{
			id:        "next",
			admission: ExecutionAdmission{State: c.next},
		}
		got := next.Following(Task{admission: ExecutionAdmission{State: c.current}})
		if got.id != "next" || got.admission.State != c.want || next.admission.State != c.next {
			t.Fatal(c, got.admission.State)
		}
	}
}

func TestRevokedLeavesTheTaskItIsCalledOn(t *testing.T) {
	before := Task{
		id:        "task",
		admission: ExecutionAdmission{State: AdmissionActive},
	}
	after := before.Revoked()
	if after.admission.State != AdmissionRevoked || after.id != "task" || before.admission.State != AdmissionActive {
		t.Fatal(before, after)
	}
}

func TestAnAdmissionStandsUnlessItsRunContradictsIt(t *testing.T) {
	for name, c := range map[string]struct {
		state  AdmissionState
		run    Run
		stands bool
	}{
		"no state":        {"", Run{Lifecycle: Running}, false},
		"active, running": {AdmissionActive, Run{Lifecycle: Running}, true},
		"active, ended":   {AdmissionActive, Run{Lifecycle: Completed}, false},
		"active, refused": {AdmissionActive, Run{Lifecycle: Refused}, false},
		"active, cancelled": {AdmissionActive, Run{
			Lifecycle:       Running,
			CancelRequested: true,
		}, false},
		"closed, ended":    {AdmissionClosed, Run{Lifecycle: Completed}, true},
		"revoked, refused": {AdmissionRevoked, Run{Lifecycle: Refused}, true},
	} {
		if (Task{
			admission: ExecutionAdmission{State: c.state},
			run:       c.run,
		}).AdmissionStands() != c.stands {
			t.Fatal(name)
		}
	}
}

func TestATaskIsRehydratedAsItWasStored(t *testing.T) {
	root := Root{
		Path:               "/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/project/.git",
	}
	binding := Binding{
		Provider:     Codex,
		ProfileID:    "dev",
		HostID:       "host",
		ProjectID:    "project",
		WorkspaceID:  "writer",
		Project:      root,
		Writer:       root,
		ModelAlias:   "alias",
		Model:        "model",
		ConfigDigest: "config",
	}
	stored := Stored{
		ID:      "task",
		Binding: binding,
		Run:     Run{Lifecycle: Unknown},
	}
	rehydrated, err := Rehydrate(stored)
	made, _ := New("task", binding, Parent{})
	if err != nil || rehydrated != made {
		t.Fatal(rehydrated, err)
	}
	stored.Run.Lifecycle = Completed
	if refused, err := Rehydrate(stored); err != domain.ErrInvalid || refused != (Task{}) {
		t.Fatal(refused, err)
	}
}
