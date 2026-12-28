package authority

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
)

func TestTheResumesCheckIsAnAdmittedChange(t *testing.T) {
	s, w := open(t)
	slot := new(admission.Slot)
	resumes := Resumes{Authority: s, Slot: slot, Runtime: func() string { return "runtime" }}
	revision, confirms := uint64(3), &authority.RootIdentity{Device: "1", Inode: "2"}
	asked := capability.ResumeVerification{WorkspaceID: "w", Revision: &revision, Confirms: confirms}
	w.closed = true
	if answer := resumes.Verify(t.Context(), asked); answer.Status != Refused || answer.Code != codeTransition || len(w.verified) != 0 {
		t.Fatal(answer, w.verified)
	}
	w.closed = false
	release, ok := slot.Claim()
	if !ok {
		t.Fatal("the slot was taken")
	}
	defer release()
	if answer := resumes.Verify(t.Context(), asked); answer.Status != Done || answer.Unread {
		t.Fatalf("%+v", answer)
	}
	want := capability.AuthorityVerification{WorkspaceID: "w", Revision: &revision, Confirms: confirms, Runtime: "runtime"}
	if len(w.verified) != 1 || w.verified[0] != want || !w.facts[0].Connecting {
		t.Fatal(w.verified, w.facts)
	}
	// The folders' owner failing says nothing about the check.
	w.fails = errPort
	if answer := resumes.Verify(t.Context(), asked); answer.Status != Unknown {
		t.Fatalf("%+v", answer)
	}
}
