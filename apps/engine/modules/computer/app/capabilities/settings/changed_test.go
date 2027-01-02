package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestWithdrawChoiceOnStop(t *testing.T) {
	s, _ := startClaude(t, withClaude(t, authority.WorkspaceCommands), &approvalGate{})
	changed := s.Changed()
	if err := s.StopOwnWork(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("no withdrawal signal")
	}
	expectClaude(t, s, "")
	if changed == s.Changed() {
		t.Fatal("the subscription was reused")
	}
}

func TestApprovalPublicationSignalsWithoutAChoiceEdit(t *testing.T) {
	s, _ := open(t, verified(t))
	before := s.Changed()
	result := s.Publish(t.Context(), Left{})
	if result.Status != Done {
		t.Fatal(result.Status)
	}
	select {
	case <-before:
	default:
		t.Fatal("acknowledged approval did not wake the listener")
	}
}
