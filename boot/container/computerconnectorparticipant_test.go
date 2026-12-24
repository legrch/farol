package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	tunneldesktop "github.com/legrch/farol/modules/computer/desktop/tunnel"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Real disposable access Store and ConnectorJournal behind the real connector
// owner; the endpoint, native workspace and Settings consent are fixtures. It
// proves durable participant growth only, not a host, socket or MCP client.
type participantConnectorFixture struct {
	root     string
	binding  accessrepo.Binding
	clock    *computerClockFixture
	store    *accessrepo.Store
	approval authority.Approval
	receipt  wire.ComputerAuthorityPublication
}

func newParticipantConnectorFixture(t *testing.T) *participantConnectorFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &participantConnectorFixture{root: filepath.Join(base, "computer"), binding: accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"},
		clock: &computerClockFixture{now: time.UnixMilli(1900000000000)}}
	if err = os.Mkdir(f.root, 0700); err != nil {
		t.Fatal(err)
	}
	if f.store, err = accessrepo.Create(f.root, f.binding, f.clock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.store.Close() })
	f.approval = authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: f.clock.Now().Add(authority.TaskGrantLifetime)}
	f.approve(t, f.approval)
	f.receipt = wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "1", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	return f
}

func (f *participantConnectorFixture) approve(t *testing.T, a authority.Approval) {
	t.Helper()
	status, err := f.store.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.UpdateApproval(context.Background(), status.Revision, a); err != nil {
		t.Fatal(err)
	}
	f.approval = a.Clone()
}

// connector starts one backend lifetime over the fixture's current Store.
func (f *participantConnectorFixture) connector(t *testing.T, backend string) (*computerConnector, *connectorEndpointFixture) {
	t.Helper()
	root := withKnown(withClaims(&ComputerIngress{store: f.store, native: &settingsNativeFixture{}, clock: f.clock, ownerID: "owner", computerID: "computer",
		peer: wire.Context{ProfileId: "profile", BackendGeneration: backend}}), f.receipt, f.approval.Clone())
	if _, err := root.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	journal, err := accessrepo.NewConnectorJournal(f.store)
	if err != nil {
		t.Fatal(err)
	}
	endpoint := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, root, journal, f.clock, func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}, f.store, f.store)
	if err != nil {
		t.Fatal(err)
	}
	return s, endpoint
}

func (f *participantConnectorFixture) open(generation string) wire.ComputerConnectorOpen {
	return wire.ComputerConnectorOpen{Publication: f.receipt, RuntimeId: "runtime", ConnectorGeneration: generation, LaunchDigest: strings.Repeat("b", 64)}
}

// participants reads the durable snapshot bytes: total and revoked records.
func (f *participantConnectorFixture) participants(t *testing.T) (total, revoked int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.root, "computer-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Participants map[string]struct {
			Revoked bool `json:"revoked"`
		} `json:"participants"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range doc.Participants {
		if p.Revoked {
			revoked++
		}
	}
	return len(doc.Participants), revoked
}

// cycle runs one ordinary Open/Close pair inside the recent-attempt window.
func participantCycle(t *testing.T, s *computerConnector, clock *computerClockFixture, in wire.ComputerConnectorOpen, label string) wire.ComputerConnectorExecution {
	t.Helper()
	clock.now = clock.now.Add(connectorOpenWindow / connectorOpenBurst)
	out, err := s.Open(context.Background(), "open-"+label, in)
	if err != nil {
		t.Fatalf("open %s: %v", label, err)
	}
	if _, err = s.Close(context.Background(), "close-"+label, wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil {
		t.Fatalf("close %s: %v", label, err)
	}
	return out.Execution
}

// More Open/Close cycles than the durable participant bound, all in one
// connector generation: every Open succeeds and the Store keeps one live
// participant. Each Open still gets its own turn correlation.
func TestComputerConnectorReconnectsReuseOneDurableParticipant(t *testing.T) {
	f := newParticipantConnectorFixture(t)
	s, endpoint := f.connector(t, "backend")
	const cycles = 300
	var first wire.ComputerConnectorExecution
	turns := map[string]bool{}
	for i := range cycles {
		e := participantCycle(t, s, f.clock, f.open("4"), fmt.Sprint(i))
		if i == 0 {
			first = e
		}
		if e.SessionId != first.SessionId || e.TaskId != first.TaskId || e.ParticipantId != first.ParticipantId || turns[e.TurnId] {
			t.Fatalf("cycle %d crossed identity or reused a turn: %+v", i, e)
		}
		turns[e.TurnId] = true
		if total, revoked := f.participants(t); total != 1 || revoked != 0 {
			t.Fatalf("cycle %d: participants=%d revoked=%d", i, total, revoked)
		}
	}
	if endpoint.closes != cycles {
		t.Fatal("endpoint closes", endpoint.closes)
	}
	// A clean backend shutdown still revokes the retained participant once.
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if total, revoked := f.participants(t); total != 1 || revoked != 1 {
		t.Fatalf("shutdown: participants=%d revoked=%d", total, revoked)
	}
}

// A different connector generation or Settings consent receipt is a new
// generation: the retained participant is revoked once, then a new one is
// admitted. A participant revoked meanwhile is never resumed, and an owner
// stop revokes instead of retaining.
func TestComputerConnectorNewGenerationRevokedOrStoppedGetsNewParticipant(t *testing.T) {
	for _, mode := range []string{"generation", "publication", "revoked", "owner-stop"} {
		t.Run(mode, func(t *testing.T) {
			f := newParticipantConnectorFixture(t)
			s, _ := f.connector(t, "backend")
			in := f.open("4")
			first := participantCycle(t, s, f.clock, in, "first")
			switch mode {
			case "generation":
				in = f.open("5")
			case "publication":
				// A new owner publication of the same approval policy.
				in.Publication.PublishOperationId = "publication-next"
				s.root.mu.Lock()
				s.root.known().Publication = connectordesktop.PublicationFromWire(in.Publication)
				s.root.mu.Unlock()
			case "revoked":
				journal, err := accessrepo.NewConnectorJournal(f.store)
				if err != nil {
					t.Fatal(err)
				}
				if err = journal.WithdrawConnector(context.Background(), first.ParticipantId); err != nil {
					t.Fatal(err)
				}
			case "owner-stop":
				out, err := s.Open(context.Background(), "open-stop", in)
				if err != nil || out.Execution.ParticipantId != first.ParticipantId {
					t.Fatal("same generation was not resumed", err)
				}
				reason := "owner_stop"
				if _, err = s.Close(context.Background(), "close-stop", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding, Reason: &reason}); err != nil {
					t.Fatal(err)
				}
				if total, revoked := f.participants(t); total != 1 || revoked != 1 {
					t.Fatalf("owner stop retained: participants=%d revoked=%d", total, revoked)
				}
			}
			next := participantCycle(t, s, f.clock, in, "next")
			if next.ParticipantId == first.ParticipantId || next.SessionId == first.SessionId || next.TaskId == first.TaskId {
				t.Fatal("new generation inherited the participant identity")
			}
			if total, revoked := f.participants(t); total != 2 || revoked != 1 {
				t.Fatalf("participants=%d revoked=%d", total, revoked)
			}
			if again := participantCycle(t, s, f.clock, in, "again"); again.ParticipantId != next.ParticipantId {
				t.Fatal("new generation did not resume its own participant")
			}
			if total, _ := f.participants(t); total != 2 {
				t.Fatal("resume admitted", total)
			}
		})
	}
}

// A restart is a new backend lifetime. A clean shutdown revoked the previous
// lifetime's participant; the restarted backend reopens the Store, admits one
// new participant for the same connector generation and then resumes it.
func TestComputerConnectorRestartMidGenerationAdmitsOneNewParticipant(t *testing.T) {
	f := newParticipantConnectorFixture(t)
	s, _ := f.connector(t, "backend")
	in := f.open("4")
	first := participantCycle(t, s, f.clock, in, "before")
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.store, err = accessrepo.Open(f.root, f.binding, f.clock); err != nil {
		t.Fatal("restart could not reopen the Store", err)
	}
	restarted, _ := f.connector(t, "backend-restarted")
	var after wire.ComputerConnectorExecution
	for i := range 3 {
		e := participantCycle(t, restarted, f.clock, in, fmt.Sprint("after-", i))
		if i == 0 {
			after = e
		}
		if e.ParticipantId == first.ParticipantId || e.ParticipantId != after.ParticipantId {
			t.Fatal("restart crossed participant identity")
		}
	}
	if total, revoked := f.participants(t); total != 2 || revoked != 1 {
		t.Fatalf("participants=%d revoked=%d", total, revoked)
	}
	if err = restarted.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if total, revoked := f.participants(t); total != 2 || revoked != 2 {
		t.Fatalf("participants=%d revoked=%d", total, revoked)
	}
}

// resumableJournalFixture adds the read-only resume capability to the injected
// journal and lets a revocation fail without acknowledgement.
type resumableJournalFixture struct {
	*connectorJournalFixture
	withdrawErr error
}

func (j *resumableJournalFixture) ResumeConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	var out computerrepo.ConnectorPublication
	err := j.WithSnapshot(ctx, in.Participant.ParticipantID, func(v port.AccessSnapshot) error {
		if v.Participant == nil || v.Approval == nil {
			return errors.New("fixture participant not live")
		}
		out = computerrepo.ConnectorPublication{Revision: j.revision, Participant: v.Participant.Clone(), Approval: v.Approval.Clone()}
		return nil
	})
	return out, err
}
func (j *resumableJournalFixture) WithdrawConnector(ctx context.Context, id string) error {
	if j.withdrawErr != nil {
		j.withdrawals++
		return j.withdrawErr
	}
	return j.connectorJournalFixture.WithdrawConnector(ctx, id)
}

// An unacknowledged revocation of the retained participant at a generation
// change refuses that Open. A later Open that still reads the participant live
// asks one more; shutdown never does.
func TestComputerConnectorUnknownRetainedRevocationIsAskedAgainOnlyByAnOpen(t *testing.T) {
	s, j, _, _, in := newConnectorFixture(t)
	r := &resumableJournalFixture{connectorJournalFixture: j}
	s.Journal = r
	out, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	// The next Open's revocation attempt shows the participant was retained.
	if _, err = s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil || j.withdrawals != 0 {
		t.Fatal("clean close did not retain", err)
	}
	r.withdrawErr = errors.New("lost revocation reply")
	in.ConnectorGeneration = "9007199254740994"
	if _, err = s.Open(context.Background(), "next", in); err == nil || j.withdrawals != 1 || j.publications != 1 {
		t.Fatal("unknown revocation admitted a new participant", err)
	}
	// The participant is still read as live: nothing was written, and a later
	// Open asks one revocation more.
	if _, err = s.Open(context.Background(), "later", in); err == nil || j.withdrawals != 2 || j.publications != 1 {
		t.Fatal("unknown revocation not asked again, or replaced", err)
	}
	if err = s.Shutdown(); err == nil || j.withdrawals != 2 {
		t.Fatal("shutdown replayed an unknown revocation", err)
	}
}

// The ingress claim set is a per-backend-lifetime record of consumed operation
// IDs. It is never pruned and has no count bound: one reused-participant
// Open/Close cycle still costs exactly two claims, and 10,000 settled claims
// later (far past the former 4,032 ordinary bound) every kind of claim, the
// connector Open, Close and authority Deactivate included, still works. A
// claimed ID stays refused for the whole lifetime.
func TestComputerConnectorClaimSetHasNoCapacityBound(t *testing.T) {
	f := newParticipantConnectorFixture(t)
	s, _ := f.connector(t, "backend")
	in := f.open("4")
	participantCycle(t, s, f.clock, in, "warm")
	for i := range 3 {
		before := s.root.claims().Len()
		participantCycle(t, s, f.clock, in, fmt.Sprint("cycle-", i))
		if spent := s.root.claims().Len() - before; spent != 2 {
			t.Fatalf("one Open/Close cycle spent %d claims", spent)
		}
	}
	f.clock.now = f.clock.now.Add(connectorOpenWindow / connectorOpenBurst)
	out, err := s.Open(context.Background(), "open-before-many", in)
	if err != nil {
		t.Fatal(err)
	}
	const claims = 10000
	for i := range claims {
		if err = s.root.claim(fmt.Sprint("filler-", i)); err != nil {
			t.Fatal("claim refused past the former bound", i, err)
		}
	}
	if s.root.claims().Len() < claims {
		t.Fatal("claims were evicted", s.root.claims().Len())
	}
	// An ID is refused for the whole lifetime, however long ago it was claimed.
	for _, id := range []string{"open-before-many", "filler-0", "filler-4031", "filler-4032", "filler-4095", "filler-9999"} {
		if s.root.claim(id) == nil {
			t.Fatal("reused operation ID admitted", id)
		}
	}
	if _, err = s.Close(context.Background(), "close-with-many", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil {
		t.Fatal("connector Close refused with settled claims present", err)
	}
	// A new Open is still admitted past the former bound.
	participantCycle(t, s, f.clock, in, "late")
	if _, err = s.root.Deactivate(context.Background(), "deactivate-with-many"); err != nil {
		t.Fatal("authority Deactivate refused with settled claims present", err)
	}
	if s.root.claim("filler-0") == nil {
		t.Fatal("a Deactivate released a claimed operation ID")
	}
}

// Unknown poison is the one lifetime state that still refuses every claim: no
// settled count, and no withdrawal, can reopen it.
func TestComputerConnectorClaimSetUnknownPoisonStillRefuses(t *testing.T) {
	f := newParticipantConnectorFixture(t)
	s, _ := f.connector(t, "backend")
	if err := s.root.claim("before-poison"); err != nil {
		t.Fatal(err)
	}
	s.root.poison()
	for _, id := range []string{"after-poison", "before-poison"} {
		if err := s.root.claim(id); err == nil {
			t.Fatal("claim admitted after unknown poison", id)
		}
	}
	if _, err := s.root.Deactivate(context.Background(), "deactivate-after-poison"); err == nil {
		t.Fatal("Deactivate admitted after unknown poison")
	}
}

// A resumed participant keeps the grant expiry of its first admission. Every
// connector operation, including discovery (catalogue) and process
// observation, reads its participant through an execution lease that reissues
// the expiry from the CURRENT approval, so a same-generation reconnect after
// that original expiry still works while the approval is renewed, and refuses
// once the approval itself has expired or been revoked.
func TestComputerConnectorResumedParticipantOutlivesItsFirstExpiry(t *testing.T) {
	for _, mode := range []string{"renewed", "expired", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			f := newParticipantConnectorFixture(t)
			s, endpoint := f.connector(t, "backend")
			in := f.open("4")
			first := participantCycle(t, s, f.clock, in, "first")
			original := f.approval.ExpiresAt
			// Renew the same-generation consent (time only), as the Settings
			// renewal does, then move past the first participant's expiry.
			renewed := f.approval.Clone()
			f.clock.now = original.Add(-time.Minute)
			renewed.ExpiresAt = f.clock.now.Add(authority.TaskGrantLifetime)
			f.approve(t, renewed)
			s.root.mu.Lock()
			s.root.known().Current = &renewed
			s.root.mu.Unlock()
			f.clock.now = original.Add(time.Hour)
			out, err := s.Open(context.Background(), "open-after-expiry", in)
			if err != nil || out.Execution.ParticipantId != first.ParticipantId {
				t.Fatal("same generation did not resume", err)
			}
			if total, _ := f.participants(t); total != 1 {
				t.Fatal("resume admitted", total)
			}
			var stored time.Time
			if err = f.store.WithSnapshot(context.Background(), first.ParticipantId, func(v port.AccessSnapshot) error {
				stored = v.Participant.Grant.ExpiresAt
				return nil
			}); err != nil || !f.clock.now.After(stored) {
				t.Fatal("fixture did not pass the stored first expiry", stored, err)
			}
			switch mode {
			case "expired":
				f.clock.now = renewed.ExpiresAt.Add(time.Minute)
			case "revoked":
				status, err := f.store.Status(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if err = f.store.RevokeApproval(context.Background(), status.Revision); err != nil {
					t.Fatal(err)
				}
			}
			e := out.Execution
			catalogue := computerInvoke(t, endpoint.methods["computer.workspace.catalogue"],
				wire.ComputerCatalogueRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "catalogue"})
			// Process observation reads the same lease snapshot (observe.go).
			lease, leaseErr := connectorSlotHandle(t, s).Attachment().Route.Admit(context.Background(), authority.List)
			var leased time.Time
			if leaseErr == nil {
				leaseErr = lease.WithSnapshot(context.Background(), e.ParticipantId, func(v port.AccessSnapshot) error {
					leased = v.Participant.Grant.ExpiresAt
					return nil
				})
			}
			if mode == "renewed" {
				if catalogue.Status != "ok" {
					t.Fatalf("discovery refused after the first expiry: %+v", catalogue)
				}
				if leaseErr != nil || !leased.After(f.clock.now) {
					t.Fatal("observation snapshot carries the stored expiry", leased, leaseErr)
				}
				return
			}
			if catalogue.Status == "ok" || leaseErr == nil {
				t.Fatal("expired or revoked approval still served", catalogue, leaseErr)
			}
		})
	}
}

// Repeated Settings saves send Deactivate before each Publish. Each claims one
// ID like any other call; with no capacity to reach, every Deactivate and the
// connector Close keep working however many saves and settled claims came before.
func TestComputerConnectorRepeatedDeactivateCannotStarveWithdrawal(t *testing.T) {
	f := newParticipantConnectorFixture(t)
	s, _ := f.connector(t, "backend")
	f.clock.now = f.clock.now.Add(connectorOpenWindow / connectorOpenBurst)
	out, err := s.Open(context.Background(), "open-live", f.open("4"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10000 {
		if err = s.root.claim(fmt.Sprint("filler-", i)); err != nil {
			t.Fatal(err)
		}
	}
	// The first Deactivate withdraws the live publication the connector uses.
	first, err := s.root.Deactivate(context.Background(), "deactivate-live")
	if err != nil || first == nil {
		t.Fatal("withdrawal of live authority refused", first, err)
	}
	claims := s.root.claims().Len()
	for i := range 300 {
		got, err := s.root.Deactivate(context.Background(), fmt.Sprint("save-", i))
		if err != nil || got == nil {
			t.Fatal("repeated Deactivate refused", i, got, err)
		}
	}
	if s.root.claims().Len() != claims+300 {
		t.Fatal("repeated Deactivate did not claim one ID each", s.root.claims().Len()-claims)
	}
	if _, err = s.root.Deactivate(context.Background(), "deactivate-live"); err == nil {
		t.Fatal("reused Deactivate operation ID admitted")
	}
	if _, err = s.Close(context.Background(), "close-after-saves", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil {
		t.Fatal("connector Close refused after repeated Deactivate", err)
	}
	// An actually active guard is live authority: its Deactivate still works.
	s.root.guard.mu.Lock()
	s.root.rootState().SetActive(true)
	s.root.guard.mu.Unlock()
	if got, err := s.root.Deactivate(context.Background(), "deactivate-active"); err != nil || got == nil {
		t.Fatal("withdrawal of an active guard refused", got, err)
	}
}

// retainedJournalProbe logs, in order, the journal calls that decide a
// retained participant: the liveness snapshot, the resume readback, the
// revocation and a new publication. snapshotErr fails the snapshot.
type retainedJournalProbe struct {
	*resumableJournalFixture
	s           *computerConnector
	log         []string
	withdrawn   []string
	snapshotErr error
}

func (j *retainedJournalProbe) WithSnapshot(ctx context.Context, id string, inspect func(port.AccessSnapshot) error) error {
	j.log = append(j.log, "snapshot")
	if j.snapshotErr != nil {
		return j.snapshotErr
	}
	return j.resumableJournalFixture.WithSnapshot(ctx, id, inspect)
}
func (j *retainedJournalProbe) ResumeConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	j.log = append(j.log, "resume")
	return j.resumableJournalFixture.ResumeConnector(ctx, in)
}
func (j *retainedJournalProbe) PublishConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	j.log = append(j.log, "publish")
	return j.resumableJournalFixture.PublishConnector(ctx, in)
}
func (j *retainedJournalProbe) WithdrawConnector(ctx context.Context, id string) error {
	j.log = append(j.log, "withdraw")
	j.withdrawn = append(j.withdrawn, id)
	return j.resumableJournalFixture.WithdrawConnector(ctx, id)
}

// take returns the calls logged so far and starts a new log.
func (j *retainedJournalProbe) take() []string {
	log := j.log
	j.log = nil
	return log
}

// The retained-participant decision of the next Open, with its exact journal
// calls: the same generation resumes it; a live participant of another
// generation is revoked exactly once before a new publication; an
// unacknowledged revocation refuses that Open and every later one before any
// claim, and is never retried; a participant no longer live is forgotten
// without a revocation; a failed snapshot refuses the Open and keeps the
// retained participant for the next one.
func TestComputerConnectorRetainedParticipantDecisionCallsTheJournalExactly(t *testing.T) {
	sentinel := errors.New("retained journal sentinel")
	const other = "9007199254740994"
	for _, mode := range []string{"same generation", "other generation", "revocation unknown", "not live", "snapshot failure"} {
		t.Run(mode, func(t *testing.T) {
			s, j, _, _, in := newConnectorFixture(t)
			probe := &retainedJournalProbe{resumableJournalFixture: &resumableJournalFixture{connectorJournalFixture: j}, s: s}
			s.Journal = probe
			first, err := s.Open(context.Background(), "first", in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: first.Endpoint.Binding}); err != nil {
				t.Fatal(err)
			}
			// The journal calls show the retained participant and its end:
			// a resume or a revocation, and the one withdrawal at Shutdown.
			// The session test TestOpenRetainedParticipantDecision pins the
			// retained participant and the attempt window of each Open.
			retained := first.Execution.ParticipantId
			if log := probe.take(); !slices.Equal(log, []string{"publish"}) {
				t.Fatal("clean close did not retain the first participant", log)
			}
			next := in
			switch mode {
			case "other generation":
				next.ConnectorGeneration = other
			case "revocation unknown":
				next.ConnectorGeneration = other
				probe.withdrawErr = sentinel
			case "not live":
				j.RevokeParticipant(retained)
			case "snapshot failure":
				probe.snapshotErr = sentinel
			}
			out, err := s.Open(context.Background(), "next", next)
			log := probe.take()
			switch mode {
			case "same generation":
				if err != nil || out.Execution.ParticipantId != retained || !slices.Equal(log, []string{"snapshot", "resume"}) {
					t.Fatal("same generation did not resume the retained participant", out, err, log)
				}
			case "other generation", "not live":
				want := []string{"snapshot", "withdraw", "publish"}
				if mode == "not live" {
					want = []string{"snapshot", "publish"}
				}
				if err != nil || out.Execution.ParticipantId == retained || !slices.Equal(log, want) {
					t.Fatal("retained participant was not replaced exactly", out, err, log)
				}
			case "revocation unknown", "snapshot failure":
				want := []string{"snapshot", "withdraw"}
				if mode == "snapshot failure" {
					want = []string{"snapshot"}
				}
				if out != nil || !errors.Is(err, sentinel) || hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") || !slices.Equal(log, want) ||
					s.root.claims().State("next") == fence.Absent {
					t.Fatal("retained journal failure was not a plain refusal that consumed its attempt", out, err, log)
				}
				probe.snapshotErr = nil
				later, err := s.Open(context.Background(), "later", in)
				log = probe.take()
				if mode == "revocation unknown" {
					// A later Open reads the journal again, whatever the
					// generation, and asks one revocation more for a participant
					// it still reads as live.
					if later != nil || !errors.Is(err, sentinel) || !slices.Equal(log, []string{"snapshot", "withdraw"}) {
						t.Fatal("an unacknowledged revocation admitted a later Open", later, err, log)
					}
					if err := s.Shutdown(); !errors.Is(err, sentinel) || len(probe.take()) != 0 || !slices.Equal(probe.withdrawn, []string{retained, retained}) {
						t.Fatal("shutdown retried an unacknowledged revocation", err)
					}
					return
				}
				if err != nil || later.Execution.ParticipantId != retained || !slices.Equal(log, []string{"snapshot", "resume"}) {
					t.Fatal("a failed snapshot lost the retained participant", later, err, log)
				}
			}
			if err := s.Shutdown(); err != nil || !slices.Equal(probe.take(), []string{"withdraw"}) {
				t.Fatal("shutdown did not revoke the current participant once", err)
			}
			want := []string{retained}
			if mode == "other generation" {
				want = []string{retained, out.Execution.ParticipantId}
			} else if mode == "not live" {
				want = []string{out.Execution.ParticipantId}
			}
			if !slices.Equal(probe.withdrawn, want) || j.publications != map[bool]int{false: 1, true: 2}[mode == "other generation" || mode == "not live"] {
				t.Fatal("participants revoked or published the wrong number of times", probe.withdrawn, j.publications)
			}
		})
	}
}

// endingTunnel is a tunnel owner that only closes, with the given outcome.
type endingTunnel struct {
	computerclient.Tunnel
	outcome error
}

func (e endingTunnel) Shutdown() error { return e.outcome }

// The next core takes the profile's store and then settles what this run left
// unknown, so a close that cannot confirm the client's end keeps the store for
// the end of the process.
func TestReleaseKeepsTheStoreOverAClientNotKnownToHaveEnded(t *testing.T) {
	unconfirmed := errors.New("CONNECTOR_STOP_UNCONFIRMED")
	for name, ended := range map[string]error{"ended": nil, "not known to have ended": unconfirmed} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			binding := accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
			store, err := accessrepo.OpenMode(context.Background(), "create", root, binding, accessrepo.Clock{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			tunnel := tunneldesktop.New(func(tunneldesktop.Host, func(computerclient.TunnelReport)) (computerclient.Tunnel, error) {
				return endingTunnel{outcome: ended}, nil
			})
			if _, err := tunnel.Owner(tunneldesktop.Host{Root: "/root", Home: "/home", Temp: "/temp"}); err != nil {
				t.Fatal(err)
			}
			runtime := &nativeRuntime{owners: owners{store: store, tunnel: tunnel}}
			if err := runtime.Close(); !errors.Is(err, ended) {
				t.Fatal(err)
			}
			next, err := accessrepo.Open(root, binding, accessrepo.Clock{})
			if err == nil {
				defer func() { _ = next.Close() }()
			}
			if held := err != nil; held != (ended != nil) {
				t.Fatal("the store is held:", held, err)
			}
		})
	}
}
