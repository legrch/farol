package connector_test

import (
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestExecutionCeilingRequiresPublicationAndReturnsIndependentValues(t *testing.T) {
	f := newFixture(t)
	if ceiling, err := f.owner.ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("pending owner exported ceiling", err)
	}
	f.journal.publishHook = func() {
		if ceiling, err := f.owner.ExecutionCeiling(ctx); ceiling != nil || err == nil {
			t.Fatal("publishing owner exported ceiling", err)
		}
	}
	s := publish(t, f)
	original, err := f.owner.ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := f.owner.ExecutionCeiling(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copy.Participant.Grant.Workspaces[0].Paths[0] = "other"
	copy.Participant.Grant.Capabilities[0] = authority.NetworkUse
	copy.Approval.Workspaces[0].Root = "/"
	copy.Approval.Capabilities[0] = authority.NetworkUse
	current, err := f.owner.ExecutionCeiling(ctx)
	if err != nil || !reflect.DeepEqual(original, current) {
		t.Fatal("exported ceiling mutated owner", err)
	}
	binding, err := f.owner.Reconnect(ctx)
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
	if !authority.SameParticipantCeiling(sealed(t, l), original.Participant) {
		t.Fatal("exported ceiling mutated issuer")
	}
	if err := f.owner.Withdraw(ctx); err != nil {
		t.Fatal(err)
	}
	if ceiling, err := f.owner.ExecutionCeiling(ctx); ceiling != nil || err == nil {
		t.Fatal("withdrawn owner exported ceiling", err)
	}
	refused(t, observe(l))
}

// sealed is the participant that a lease discloses.
func sealed(t *testing.T, l capabilityport.Execution) (out authority.Participant) {
	t.Helper()
	if err := l.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: l.Binding().ParticipantID,
		Inspect: func(s authority.Snapshot) error {
			out = *s.Participant
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
