package access

import (
	"context"
	"errors"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/envelope"
)

// NATIVE TESTS: NOT RUN in the bounded connector writer task. These use the
// existing disposable native Store fixture. They do not qualify transport auth,
// actual host lifecycle, an MCP client, an installed app or a provider route.
func connectorInput(f stateFixture) capabilityport.ConnectorLaunch {
	return capabilityport.ConnectorLaunch{
		Host: connector.Host{
			Client:              identity.ChatGPT,
			ProfileID:           testBinding.ProfileID,
			BackendGeneration:   "backend",
			BuildID:             "build",
			RuntimeID:           "runtime",
			ConnectorGeneration: 1,
			LaunchDigest:        "digest",
		},
		Admission:       f.admission,
		Participant:     f.participant,
		TurnCorrelation: "root-correlation",
		Approval:        f.approval,
	}
}

func TestNativeConnectorJournalOriginalPublicationAndWithdrawal(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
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
	entry.Phase = journal.StopEffectIntent
	if err := f.store.AdvanceStop(context.Background(), original.OperationID, entry); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commits := 0
	f.faults.SyncDirectory = func(fd int) error { commits++; cancel(); return unix.Fsync(fd) }
	err := owner.WithdrawOriginalStop(ctx, original.OperationID)
	requireUnknownAtTheDesktop(t, err)
	var first *domain.AuthorityFailure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || !errors.Is(err, domain.ErrStopUnknown) {
		t.Fatal("missing publication code or Stop cause", err)
	}
	if !f.store.current.Participants[f.participant.ParticipantID].Revoked || !f.store.poisoned {
		t.Fatal("committed withdrawal or its fence was lost")
	}
	if err = owner.WithdrawOriginalStop(context.Background(), original.OperationID); err == nil || commits != 1 {
		t.Fatal("original withdrawal was repeated", err, commits)
	}
}

// currentHost is a host guard that never loses the connector.
type currentHost struct{}

func (currentHost) WithConnectorCurrent(_ context.Context, params capabilityport.WithConnectorCurrentParams) error {
	inspect := params.Inspect

	return inspect(true)
}

// publishedOwner is the real connector owner over this real journal, published.
func publishedOwner(t *testing.T, f stateFixture) *connectorcap.Capability {
	t.Helper()
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := connectorcap.New(&sync.Mutex{}, r, currentHost{}, f.clock, connectorInput(f))
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Publish(context.Background()); err != nil {
		t.Fatal(err)
	}
	return owner
}

// requireUnknownAtTheDesktop fails unless the desktop mapper passes err on, as
// it does for every outcome it may not report as refused or unavailable.
func requireUnknownAtTheDesktop(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("committed withdrawal reported a clean success")
	}
	outcome, passed := envelope.Result(struct{}{}, err)
	if outcome != nil || passed == nil || kernel.Of(passed) != kernel.Unknown {
		t.Fatalf("committed withdrawal is not unknown at the desktop: %+v %v", outcome, err)
	}
}

// The revocation is committed once the rename is durable, so a failed
// readback can only be unknown, and nothing withdraws a second time.
func TestNativeConnectorJournalReadbackFailureAfterRevocationIsUnknown(t *testing.T) {
	f := fixtureState(t)
	owner := publishedOwner(t, f)
	before := status(t, f.store).Revision
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	commits := 0
	// Cancel during the last sync so the Store sees it on readback.
	f.faults.SyncDirectory = func(fd int) error { commits++; cancel(); return unix.Fsync(fd) }
	err := owner.Withdraw(ctx)
	requireUnknownAtTheDesktop(t, err)
	var first *domain.AuthorityFailure
	if !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Retry != "never" {
		t.Fatal("missing publication code", err)
	}
	if !hasFailureCode(err, "WORKSPACE_REQUEST_CANCELLED") {
		t.Fatal("readback cause is no longer reachable", err)
	}
	if err = owner.Withdraw(context.Background()); err == nil || commits != 1 {
		t.Fatal("withdrawal was repeated", err, commits)
	}
	if status(t, f.store).Revision != before+1 || snapshot(t, f.store, f.participant.ParticipantID).Participant != nil {
		t.Fatal("revocation was not committed")
	}
}

// Up to the revocation nothing changed, so its refusal stays a refusal.
func TestNativeConnectorJournalRefusalBeforeRevocationStaysRefused(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	r, err := newGrant(f)
	if err != nil {
		t.Fatal(err)
	}
	before := status(t, f.store).Revision
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, got := range map[string]struct {
		err  error
		code string
	}{
		"cancelled": {r.WithdrawConnector(cancelled, "main"), "WORKSPACE_REQUEST_CANCELLED"},
		"absent":    {r.WithdrawConnector(context.Background(), "never-published"), "COMPUTER_PARTICIPANT_NOT_FOUND"},
	} {
		if kernel.Of(got.err) != kernel.Refused || !hasFailureCode(got.err, got.code) ||
			hasFailureCode(got.err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
			t.Fatal(name, got.err)
		}
	}
	if status(t, f.store).Revision != before {
		t.Fatal("a refused withdrawal wrote")
	}
}

// RevokeParticipant can itself fail after its rename. The Store already calls
// that unknown, and its classification reaches the desktop unchanged.
func TestNativeConnectorJournalUnknownRevocationCommitStaysUnknown(t *testing.T) {
	f := fixtureState(t)
	owner := publishedOwner(t, f)
	f.faults.SyncDirectory = func(int) error { return unix.EIO }
	err := owner.Withdraw(context.Background())
	requireUnknownAtTheDesktop(t, err)
	if !fault.OutcomeUnknown(err) || hasFailureCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("the Store classification was replaced", err)
	}
}
