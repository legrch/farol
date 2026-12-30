package connector_test

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestExecutionCeilingRequiresPublicationAndReturnsIndependentValues(t *testing.T) {
	f := newFixture(t)
	if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("pending owner exported ceiling", err)
	}
	f.journal.publishHook = func() {
		if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
			t.Fatal("publishing owner exported ceiling", err)
		}
	}
	s := publish(t, f)
	original, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy.Participant.Grant.Workspaces[0].Paths[0] = "other"
	copy.Participant.Grant.Capabilities[0] = authority.NetworkUse
	copy.Approval.Workspaces[0].Root = "/"
	copy.Approval.Capabilities[0] = authority.NetworkUse
	current, err := connector.Borrow(f.owner).ExecutionCeiling(ctx)
	if err != nil || !reflect.DeepEqual(original, current) {
		t.Fatal("exported ceiling mutated owner", err)
	}
	binding, err := connector.Borrow(f.owner).Reconnect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding.TaskID = "provider-thread"
	binding.TurnID = "provider-turn"
	retained, err := f.root.reconnect()
	if err != nil || retained != s {
		t.Fatal("reconnect replaced root issuer or aliased binding", err)
	}
	l := lease(t, retained)
	if !authority.SameParticipantCeiling(l.Participant(), original.Participant) {
		t.Fatal("exported ceiling mutated issuer")
	}
	if err := connector.Borrow(f.owner).Withdraw(ctx); err != nil {
		t.Fatal(err)
	}
	if ceiling, err := connector.Borrow(f.owner).ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("withdrawn owner exported ceiling", err)
	}
	refused(t, observe(l))
}
