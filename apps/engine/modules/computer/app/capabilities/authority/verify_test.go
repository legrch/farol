package authority

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
)

func TestTheResumesCheckIsAnAdmittedChange(t *testing.T) {
	s, w := open(t)
	s.deps.Runtime = runtimeFacts{}
	revision, confirms := uint64(3), &authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	asked := capabilityport.ResumeVerification{
		WorkspaceID: "w",
		Revision:    &revision,
		Confirms:    confirms,
	}
	w.closed = true
	if answer := s.Verify(t.Context(), asked); answer.Status != Refused || answer.Code != codeTransition || len(w.verified) != 0 {
		t.Fatal(answer, w.verified)
	}
	w.closed = false
	// The one slot is read as the change is made: claimed after the admission's
	// last look, it is told to the folders' owner.
	release := func() {}
	w.on["status"] = func() {
		claimed := s.deps.Slot.Claim()
		if claimed == nil {
			t.Fatal("the slot was taken")
		}
		release = claimed
	}
	if answer := s.Verify(t.Context(), asked); answer.Status != Done || answer.Unread {
		t.Fatalf("%+v", answer)
	}
	want := authority.Verification{
		WorkspaceID: "w",
		Revision:    &revision,
		Confirms:    confirms,
		Runtime:     "runtime",
	}
	if len(w.verified) != 1 || w.verified[0] != want || !w.facts[0].Connecting {
		t.Fatal(w.verified, w.facts)
	}
	release()
	// The folders' owner failing says nothing about the check.
	w.fails = errPort
	if answer := s.Verify(t.Context(), asked); answer.Status != Unknown {
		t.Fatalf("%+v", answer)
	}
}

type runtimeFacts struct{}

func (runtimeFacts) Facts() host.Facts {
	return host.Facts{Told: &host.Resources{Runtime: "runtime"}}
}
