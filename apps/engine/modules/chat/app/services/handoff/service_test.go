package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"testing"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Memory ports qualify policy only, not native durability, processes or host ACK.
type memoryStore struct {
	guard sync.Mutex
	// gate replaces the guard the owner is built with.
	gate  domainowner.Gate
	head  handoff.Head
	calls int
}

// Only historyStore answers history.
func (*memoryStore) HistoryPage(context.Context, repo.HistoryAnchor, string, uint32) (*repo.HistoryPage, error) {
	return nil, handoff.Refused
}

func (*memoryStore) HistoryFind(context.Context, repo.HistoryAnchor, string, handoff.HistoryKey) (*repo.HistoryMatch, error) {
	return nil, handoff.Refused
}

func (m *memoryStore) Guard() domainowner.Gate {
	if m.gate != nil {
		return m.gate
	}
	return &m.guard
}

func (*memoryStore) Digest(r handoff.Record) ([32]byte, error) {
	raw, err := json.Marshal(r)
	return sha256.Sum256(raw), err
}

func (*memoryStore) Fence(context.Context) error { panic("unexpected uncertainty") }

func (m *memoryStore) Load(context.Context) (*handoff.Head, error) {
	if m.head.Record == nil {
		return &handoff.Head{}, nil
	}
	r := handoff.CopyRecord(*m.head.Record)
	return &handoff.Head{Record: &r, Digest: m.head.Digest, EmptyRetirementChain: m.head.EmptyRetirementChain}, nil
}

func (m *memoryStore) Publish(ctx context.Context, _ [32]byte, r handoff.Record) (*handoff.Head, error) {
	m.calls++
	digest, _ := m.Digest(r)
	r = handoff.CopyRecord(r)
	emptyChain := (m.head.Record == nil || m.head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	m.head = handoff.Head{Record: &r, Digest: digest, EmptyRetirementChain: emptyChain}
	return m.Load(ctx)
}

func (m *memoryStore) Prepare(_ context.Context, expected [32]byte, r handoff.Record) (repo.HandoffPreparation, error) {
	return &memoryStep{store: m, expected: expected, record: handoff.CopyRecord(r)}, nil
}

type memoryStep struct {
	store    *memoryStore
	expected [32]byte
	record   handoff.Record
}

func (p *memoryStep) Finalize(ctx context.Context) (*handoff.Head, error) {
	return p.store.Publish(ctx, p.expected, p.record)
}

func (*memoryStep) Abandon(context.Context) error { panic("unexpected abandon") }

type fixtureOrigin struct{ receipt journal.RetirementReceipt }

func (o *fixtureOrigin) WithRetirement(_ context.Context, f func(*journal.RetirementReceipt) error) error {
	r := o.receipt
	r.Write = journal.CopyRetirement(r.Write)
	return f(&r)
}

// journalOpening keeps the proof that the owner hands the successor journal.
type journalOpening struct{ proof repo.CleanRetirement }

func (*journalOpening) Create(context.Context) error { panic("a successor creates no journal") }

func (j *journalOpening) Succeed(_ context.Context, _ journal.Scope, proof repo.CleanRetirement) error {
	j.proof = proof
	return nil
}

func binding() handoff.Binding {
	return handoff.Binding{ProfileID: "profile", BackendGeneration: "generation-1", BuildID: "build", HostLifetimeID: "host-1", ChildLaunchID: "child-1", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}

func receipt(b handoff.Binding) journal.RetirementReceipt {
	return journal.RetirementReceipt{Write: journal.RetirementWrite{Scope: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, Root: b.ChatRoot, PreviousRevision: 0, Revision: 1, Turns: []journal.RetirementTurn{}}, PublicationDigest: [32]byte{7}}
}

// Constructed hostile-record fixtures do not establish live origin, storage,
// actual browser cleanup, process terminal or host-drain evidence.
func completedReceipt(b handoff.Binding) journal.RetirementReceipt {
	r := receipt(b)
	fixed := turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}
	identity := turn.Identity{ProfileID: fixed.ProfileID, OwnerID: fixed.OwnerID, SessionID: fixed.SessionID, TaskID: fixed.TaskID, TurnID: fixed.TurnID, OperationID: fixed.OperationID, Generation: fixed.TurnGeneration}
	a := journal.RetirementTurn{Binding: fixed}
	slot := turn.Reservation{Identity: identity, Ordinal: 1, Generation: 1, BackendGeneration: b.BackendGeneration}
	physical := turn.Binding{Reservation: slot, Document: turn.Document{ProviderState: turn.ProviderBound, ViewID: "view", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: "provider-conversation"}}
	a.Snapshot = turn.Snapshot{Identity: slot.Identity, Phase: turn.Delivered, Reserved: true, Reservation: slot, Bound: true, Binding: physical, SendIntent: true, Accepted: true, DeltaCount: 1, LastSequence: 2, HasResult: true, Result: turn.Result{ID: a.Binding.OperationID, Outcome: turn.Completed, Code: "PROVIDER_COMPLETED"}, DeliveryAcknowledged: true, LifecycleSettled: true}
	a.AcknowledgedRevision, a.SettledRevision, a.ReleasedRevision = 10, 11, 12
	a.Quiescence = turn.QuiescenceEvidence{Binding: physical, ResultID: a.Binding.OperationID, Sequence: 4, Confirmed: true}
	a.ResultPublication = journal.ResultPublication{Version: 1, Root: b.ChatRoot, StorageRoot: journal.Root{Device: b.ChatRoot.Device, Inode: b.ChatRoot.Inode + 1, OwnerUID: b.ChatRoot.OwnerUID}, Digest: [32]byte{5}, EncodedBytes: 1024}
	r.Write.Turns = []journal.RetirementTurn{a}
	r.Write.PreviousRevision, r.Write.Revision = 12, 13
	return r
}

func consumption() handoff.Consumption {
	b := binding()
	b.BackendGeneration = "generation-2"
	b.HostLifetimeID = "host-2"
	b.ChildLaunchID = "child-2"
	return handoff.Consumption{PreviousHostDrainConfirmed: true, Next: journal.Scope{ProfileID: "profile", BackendGeneration: "generation-2"}, AttemptID: "attempt-2", NextBinding: b}
}

// successor is what a start over a terminated handoff leaves: the owner, the
// origin of its history and the journal's proof.
type successor struct {
	owner  *handoffcap.Capability
	origin *handoffcap.Origin
	repo.CleanRetirement
}

// succeed records a clean retirement of value and opens its successor.
func succeed(t *testing.T, store repo.HandoffStore, value journal.RetirementReceipt) (*successor, handoff.Publication) {
	t.Helper()
	ctx := context.Background()
	owner, err := handoffcap.New(store)
	if err != nil {
		t.Fatal(err)
	}
	b := binding()
	p, err := owner.Capture(ctx, b, "handoff", &fixtureOrigin{receipt: value})
	if err != nil {
		t.Fatal(err)
	}
	ack, err := owner.Acknowledge(ctx, handoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	terminal := handoff.Terminal{Publication: *p, KnownACKDigest: ack, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &zero}
	if err := owner.ObserveTerminal(ctx, terminal, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	next := consumption()
	journal := &journalOpening{}
	origin, err := owner.Open(ctx, journal, func() (string, error) { return next.AttemptID, nil },
		handoff.Start{Mode: handoff.StoreOpen, Binding: next.NextBinding, PreviousHostDrainConfirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	return &successor{owner: owner, origin: origin, CleanRetirement: journal.proof}, *p
}
