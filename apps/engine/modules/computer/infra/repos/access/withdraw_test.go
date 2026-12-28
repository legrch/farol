package access

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	stop "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// NATIVE TESTS: NOT RUN in the bounded connector writer task. These use the
// existing disposable native Store fixture. They do not qualify transport auth,
// actual host lifecycle, an MCP client, an installed app or a provider route.
func connectorInput(f stateFixture) repo.ConnectorLaunch {
	return repo.ConnectorLaunch{
		Host:      connector.Host{ProfileID: testBinding.ProfileID, BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", ConnectorGeneration: 1, LaunchDigest: "digest"},
		Admission: f.admission, Participant: f.participant, TurnCorrelation: "root-correlation", Approval: f.approval,
	}
}

func TestNativeConnectorJournalOriginalPublicationAndWithdrawal(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, f.store).Revision
	p, err := r.PublishConnector(context.Background(), connectorInput(f))
	if err != nil || !p.OriginalPublished || p.Revision != before+1 {
		t.Fatal("missing original readback", p, err)
	}
	v := snapshot(t, f.store, f.participant.ParticipantID)
	if v.Participant == nil || !authority.SameParticipantCeiling(*v.Participant, p.Participant) {
		t.Fatal("wrong original participant")
	}
	// Neither exact duplicates nor conflicting reconstructed IDs restore liveness.
	for _, conflict := range []bool{false, true} {
		input := connectorInput(f)
		if conflict {
			input.Admission.TaskEpoch++
		}
		out, err := r.PublishConnector(context.Background(), input)
		if err == nil || out.OriginalPublished || status(t, f.store).Revision != p.Revision {
			t.Fatal("persisted participant restored", out, err)
		}
	}
	if err := r.WithdrawConnector(context.Background(), f.participant.ParticipantID); err != nil {
		t.Fatal(err)
	}
	if status(t, f.store).Revision != p.Revision+1 || snapshot(t, f.store, f.participant.ParticipantID).Participant != nil {
		t.Fatal("revocation not read back")
	}
	if out, err := r.PublishConnector(context.Background(), connectorInput(f)); err == nil || out.OriginalPublished {
		t.Fatal("revoked participant restored")
	}
}

// The original Stop withdrawal commits before it can notice that its caller is
// gone. That is unknown, never a refusal, and the one withdrawal is consumed.
func TestNativeOriginalStopWithdrawalCancelledAfterCommitIsUnknown(t *testing.T) {
	f := fixtureState(t)
	owner := publishedOwner(t, f)
	original := admittedStop(t, f, 1)
	entry, _ := f.store.stops.Find(original.OperationID)
	entry.Phase = stop.StopEffectIntent
	if err := f.store.AdvanceStop(context.Background(), original.OperationID, entry); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commits := 0
	f.store.disk.syncDirectory = func(fd int) error { commits++; cancel(); return unix.Fsync(fd) }
	_, err := owner.WithdrawOriginalStop(ctx, connectorsvc.WithdrawOriginalStopCommand{ParentID: original.OperationID})
	requireUnknownAtTheDesktop(t, err)
	var first *authority.Failure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || !errors.Is(err, stop.ErrStopUnknown) {
		t.Fatal("missing publication code or Stop cause", err)
	}
	if !f.store.current.Participants[f.participant.ParticipantID].Revoked || !f.store.poisoned {
		t.Fatal("committed withdrawal or its fence was lost")
	}
	if _, err = owner.WithdrawOriginalStop(context.Background(), connectorsvc.WithdrawOriginalStopCommand{ParentID: original.OperationID}); err == nil || commits != 1 {
		t.Fatal("original withdrawal was repeated", err, commits)
	}
}
