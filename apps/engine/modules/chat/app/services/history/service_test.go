package history

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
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

// CPU ports only. These fixtures cannot qualify native ancestry, owner access,
// host terminal/drain, boot activation or an actual historical UI read.
type historyStore struct {
	memoryStore
	match        repo.HistoryMatch
	pages, finds int
	hook         func()
	pageFault    string
}

func (s *historyStore) HistoryPage(_ context.Context, a repo.HistoryAnchor, owner string, offset uint32) (*repo.HistoryPage, error) {
	s.pages++
	if s.hook != nil {
		s.hook()
	}
	if a.HeadDigest != s.head.Digest || owner != "owner" {
		return nil, handoff.Refused
	}
	p := &repo.HistoryPage{Anchor: a, Offset: offset, Total: 1, Entries: []repo.HistoryMatch{}}
	if offset == 0 {
		p.Entries = append(p.Entries, s.match)
	}
	switch s.pageFault {
	case "nil":
		return nil, nil
	case "anchor":
		p.Anchor.HeadDigest[0]++
	case "offset":
		p.Offset++
	case "total":
		p.Total = journal.MaxRetainedResults + 1
	case "missing":
		p.Entries = nil
	case "duplicate":
		p.Total = 2
		p.Entries = append(p.Entries, s.match)
	}
	return p, nil
}

func (s *historyStore) HistoryFind(_ context.Context, a repo.HistoryAnchor, owner string, key handoff.HistoryKey) (*repo.HistoryMatch, error) {
	s.finds++
	if s.hook != nil {
		s.hook()
	}
	if a.HeadDigest != s.head.Digest {
		return nil, handoff.Refused
	}
	if owner != "owner" || key.OperationID == "missing" {
		return nil, nil
	}
	v := s.match
	return &v, nil
}

type historyAuthority struct {
	scope      capability.HistoryReadScope
	active     bool
	revision   uint64
	admissions int
}

type historyLease struct {
	owner    *historyAuthority
	revision uint64
}

func (a *historyAuthority) AdmitHistoryRead(context.Context) (capability.HistoryReadLease, error) {
	a.admissions++
	if !a.active {
		return nil, handoff.Refused
	}
	return &historyLease{a, a.revision}, nil
}

func (l *historyLease) WithCurrent(ctx context.Context, f func(capability.HistoryReadScope) error) error {
	if ctx.Err() != nil || !l.owner.active || l.owner.revision != l.revision {
		return handoff.Refused
	}
	return f(l.owner.scope)
}

type historyResults struct {
	want  storeport.ResultRead
	value storeport.RetainRequest
	reads int
	hook  func()
	fault string
}

func TestHistoryKnownFirstProvisioningHasOnlyAuthorizedEmptyCatalogue(t *testing.T) {
	ctx := context.Background()
	a := &historyAuthority{active: true, scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "fresh", OwnerID: "owner"}}
	r, err := NewEmpty(Dependencies{Scope: journal.Scope{ProfileID: "profile", BackendGeneration: "fresh"}, Authority: a})
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.List(ctx, ListQuery{})
	if err != nil || p == nil || p.Total != 0 || p.Offset != 0 || p.Entries == nil || len(p.Entries) != 0 {
		t.Fatal("missing exact empty catalogue", err)
	}
	if p, err := r.List(ctx, ListQuery{Offset: 1}); err == nil || p != nil {
		t.Fatal("invalid offset accepted")
	}
	if p, err := r.Read(ctx, ReadQuery{BackendGeneration: "old", OperationID: "operation"}); err == nil || p != nil {
		t.Fatal("fresh reader fabricated history")
	}
	a.active = false
	if p, err := r.List(ctx, ListQuery{}); err == nil || p != nil {
		t.Fatal("revoked empty catalogue exposed")
	}
	a.active, a.scope.BackendGeneration = true, "replacement"
	if p, err := r.List(ctx, ListQuery{}); err == nil || p != nil {
		t.Fatal("replacement backend admitted")
	}
	if r, err := NewEmpty(Dependencies{Authority: a}); err == nil || r != nil {
		t.Fatal("invalid scope admitted")
	}
}

func (*historyResults) Retain(context.Context, storeport.RetainRequest) (*storeport.RetainReceipt, error) {
	panic("history cannot retain")
}

func (*historyResults) Fence(context.Context) error { panic("history cannot publish a result fence") }

func (s *historyResults) Read(_ context.Context, q storeport.ResultRead) (*storeport.RetainRequest, error) {
	s.reads++
	if q != s.want {
		return nil, handoff.Refused
	}
	if s.hook != nil {
		s.hook()
	}
	if s.fault == "error" {
		return nil, errors.New("read failed")
	}
	if s.fault == "nil" {
		return nil, nil
	}
	v := s.value
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}

func historyFixture(t *testing.T) (*Service, *historyStore, *historyAuthority, *historyResults, *successor) {
	t.Helper()
	receipt := completedReceipt(binding())
	store := &historyStore{}
	store.gate = &historyWaitGate{inner: &store.guard}
	next, p := succeed(t, store, receipt)
	store.match = repo.HistoryMatch{Anchor: next.origin.Anchor(), Origin: p, PreviousRevision: receipt.Write.PreviousRevision, Turn: receipt.Write.Turns[0]}
	a := &historyAuthority{scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2", OwnerID: "owner"}, active: true, revision: 1}
	selection := domainselection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}
	facts := (domainselection.Facts{Model: domainselection.ControlFact{Value: "model", Literal: "Model", Source: domainselection.FactPublicControl}, ObservedAtMillis: 1}).Projection()
	metadata := conversation.Retained{ProviderConversationID: "provider-conversation", ProviderUserTurnID: "provider-user", ProviderReplyID: "provider-reply", Requested: selection, Observed: facts, Complete: true, Evidence: domainselection.Evidence{Requested: selection, Admitted: selection, Observed: facts, PinnedSource: "configured-pinned-scope", ResolutionSource: "unknown", AdmissionSource: "chat-policy", ObservationSource: "field-facts", EvidenceID: "verified"}}
	v := store.match.Turn
	results := &historyResults{want: storeport.ResultRead{Binding: v.Binding, Result: v.Snapshot.Result, Publication: v.ResultPublication}, value: storeport.RetainRequest{Binding: v.Binding, Result: v.Snapshot.Result, Conversation: metadata, Payload: []byte("Retained answer ☀")}}
	r, err := New(Dependencies{Origin: next.origin, Authority: a, Results: results, ResultBytesLimit: 8192})
	if err != nil {
		t.Fatal(err)
	}
	return r, store, a, results, next
}

func historyKey() ReadQuery {
	return ReadQuery{BackendGeneration: "generation-1", OperationID: "operation"}
}

func TestHistoryReadConstructorAndSelectionRefuseWithoutIO(t *testing.T) {
	r, s, a, results, next := historyFixture(t)
	for _, origin := range []capability.HandoffHistory{nil, (*handoffcap.Origin)(nil), &handoffcap.Origin{}} {
		if got, err := New(Dependencies{Origin: origin, Authority: a, Results: results, ResultBytesLimit: 8192}); err == nil || got != nil {
			t.Fatal("unminted origin accepted")
		}
	}
	if got, err := New(Dependencies{Origin: next.origin, Authority: a, Results: results}); err == nil || got != nil {
		t.Fatal("missing byte limit")
	}
	for _, key := range []ReadQuery{{}, {BackendGeneration: "generation-2", OperationID: "operation"}, {BackendGeneration: "bad id", OperationID: "operation"}} {
		if got, err := r.Read(context.Background(), key); err == nil || got != nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if s.finds != 0 || results.reads != 0 {
		t.Fatal("invalid selection performed IO")
	}
	for _, field := range []string{"profile", "backend"} {
		a.scope = capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2", OwnerID: "owner"}
		if field == "profile" {
			a.scope.ProfileID = "other"
		} else {
			a.scope.BackendGeneration = "other"
		}
		if got, err := r.List(context.Background(), ListQuery{}); err == nil || got != nil {
			t.Fatal("crossed current scope")
		}
	}
	if s.pages != 0 {
		t.Fatal("crossed current scope performed IO")
	}
}

func TestHistoryReadRechecksSameAuthorityAroundEveryIO(t *testing.T) {
	for _, at := range []string{"before", "history", "result", "reactivate-history", "reactivate-result", "scope-result", "cancel-history"} {
		t.Run(at, func(t *testing.T) {
			r, store, a, results, _ := historyFixture(t)
			withdraw := func() { a.active = false }
			switch at {
			case "before":
				a.active = false
			case "history":
				store.hook = withdraw
			case "result":
				results.hook = withdraw
			case "reactivate-history":
				store.hook = func() { a.revision++; a.active = true }
			case "reactivate-result":
				results.hook = func() { a.revision++; a.active = true }
			case "scope-result":
				results.hook = func() { a.scope.OwnerID = "other" }
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if at == "cancel-history" {
				store.hook = cancel
			}
			got, err := r.Read(ctx, historyKey())
			if err == nil || got != nil {
				t.Fatal("withdrawn authority exposed content")
			}
			if at == "before" && store.finds != 0 {
				t.Fatal("unadmitted history IO")
			}
			if (at == "history" || at == "reactivate-history" || at == "cancel-history") && results.reads != 0 {
				t.Fatal("withdrawn authority reached result IO")
			}
		})
	}
}

func TestHistoryReadOriginCannotOutliveNextRetirementPublication(t *testing.T) {
	r, s, _, results, next := historyFixture(t)
	results.hook = func() {
		b := next.origin.Anchor().Consumption.NextBinding
		if _, err := next.owner.Capture(context.Background(), b, "next-handoff", &fixtureOrigin{receipt: receipt(b)}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Read(context.Background(), historyKey())
	if err == nil || got != nil {
		t.Fatal("old history origin survived next retirement")
	}
	prior := s.pages
	if got, err := r.List(context.Background(), ListQuery{}); err == nil || got != nil || s.pages != prior {
		t.Fatal("retired origin performed more IO")
	}
}

// A deterministic lock-acquisition barrier: the original lease check can pass,
// then current authority changes before the waiting caller owns the service gate.
// This avoids timing sleeps while reproducing that exact scheduling boundary.
type historyWaitGate struct {
	inner     domainowner.Gate
	calls, at int
	revoke    func()
}

func (g *historyWaitGate) Lock() {
	g.calls++
	if g.calls == g.at {
		g.revoke()
	}
	g.inner.Lock()
}

func (g *historyWaitGate) Unlock() { g.inner.Unlock() }

func TestHistoryReadRechecksAuthorityAfterServiceGateWait(t *testing.T) {
	for _, method := range []string{"list", "read"} {
		for _, when := range []string{"first-IO", "final-disclosure"} {
			t.Run(method+"/"+when, func(t *testing.T) {
				r, s, a, results, _ := historyFixture(t)
				wait := s.gate.(*historyWaitGate)
				at := 1
				if when == "final-disclosure" {
					if method == "list" {
						at = 3
					} else {
						at = 4
					}
				}
				wait.calls, wait.at, wait.revoke = 0, at, func() { a.revision++; a.active = true }
				if method == "list" {
					v, err := r.List(context.Background(), ListQuery{})
					if err == nil || v != nil {
						t.Fatal("gate wait revived revoked read lease")
					}
				} else {
					v, err := r.Read(context.Background(), historyKey())
					if err == nil || v != nil {
						t.Fatal("gate wait revived revoked read lease")
					}
				}
				if when == "first-IO" && (s.pages+s.finds != 0 || results.reads != 0) {
					t.Fatal("revoked waiter performed storage IO")
				}
			})
		}
	}
}

func TestHistoryScopeRefusesAMissingLeaseOrIncompleteScope(t *testing.T) {
	if _, err := historyScope(context.Background(), nil); err != handoff.Invalid {
		t.Fatal("missing lease", err)
	}
	a := &historyAuthority{scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "generation-2"}, active: true, revision: 1}
	lease, err := a.AdmitHistoryRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if scope, err := historyScope(context.Background(), lease); err != handoff.Refused || scope != (capability.HistoryReadScope{}) {
		t.Fatal("scope without an owner accepted", scope, err)
	}
}
