package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Memory ports qualify policy only, not native durability, processes or host ACK.
type memoryStore struct {
	guard  sync.Mutex
	fenced bool
	head   handoff.Head
	fault  string
	calls  int
	// finalized counts completions of prepared steps.
	finalized int
	abandoned int
	inside    *bool
}

// Only historyStore answers history.
func (*memoryStore) ReadHistoryPage(context.Context, repoport.ReadHistoryPageParams) (*repoport.HistoryPage, error) {
	return nil, domain.ErrHandoffRefused
}

func (*memoryStore) FindHistory(context.Context, repoport.FindHistoryParams) (*repoport.HistoryMatch, error) {
	return nil, domain.ErrHandoffRefused
}

func (m *memoryStore) LoadHandoff(context.Context) (*handoff.Head, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	if m.fenced {
		return nil, domain.ErrHandoffUnknown
	}
	if m.head.Record == nil {
		return &handoff.Head{}, nil
	}
	r := handoff.CopyRecord(*m.head.Record)
	return &handoff.Head{
		Record:               &r,
		Digest:               m.head.Digest,
		EmptyRetirementChain: m.head.EmptyRetirementChain,
	}, nil
}

func (m *memoryStore) PublishHandoff(ctx context.Context, p repoport.HandoffParams) (*handoff.Head, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	m.calls++
	if p.PriorDigest != m.head.Digest {
		return nil, domain.ErrHandoffRefused
	}
	if err := p.Record.ValidateTransition(m.head.Record, m.head.Digest); err != nil {
		return nil, err
	}
	return m.commit(ctx, p.Record)
}

// commit makes r the head and answers with the configured reply fault.
func (m *memoryStore) commit(ctx context.Context, r handoff.Record) (*handoff.Head, error) {
	digest, _ := Digest(r)
	r = handoff.CopyRecord(r)
	emptyChain := (m.head.Record == nil || m.head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	m.head = handoff.Head{
		Record:               &r,
		Digest:               digest,
		EmptyRetirementChain: emptyChain,
	}
	switch m.fault {
	case "error":
		return nil, errors.New("lost publication")
	case "nil":
		return nil, nil
	case "digest":
		return &handoff.Head{
			Record: &r,
			Digest: [32]byte{},
		}, nil
	case "crossed-digest":
		return &handoff.Head{
			Record: &r,
			Digest: [32]byte{5},
		}, nil
	case "record":
		r.Origin = ""
		return &handoff.Head{
			Record: &r,
			Digest: digest,
		}, nil
	case "prefix":
		return &handoff.Head{
			Record:               &r,
			Digest:               digest,
			EmptyRetirementChain: !emptyChain,
		}, nil
	case "cancel":
		if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok {
			cancel()
		}
	}
	return m.LoadHandoff(ctx)
}

// PrepareHandoff holds the Terminated step back until Finalize publishes it; the
// "prepare-" faults are its own reply, the others that of Finalize.
func (m *memoryStore) PrepareHandoff(ctx context.Context, p repoport.HandoffParams) (repoport.HandoffPreparation, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	m.calls++
	if p.PriorDigest != m.head.Digest || p.Record.Stage != handoff.Terminated {
		return nil, domain.ErrHandoffRefused
	}
	if err := p.Record.ValidateTransition(m.head.Record, m.head.Digest); err != nil {
		return nil, err
	}
	step := &memoryStep{
		store:    m,
		expected: p.PriorDigest,
		record:   handoff.CopyRecord(p.Record),
	}
	switch m.fault {
	case "prepare-error":
		return step, errors.New("lost preparation")
	case "prepare-nil":
		return nil, nil
	case "prepare-cancel":
		if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok {
			cancel()
		}
	}
	return step, nil
}

type memoryStep struct {
	store    *memoryStore
	expected [32]byte
	record   handoff.Record
}

func (p *memoryStep) Finalize(ctx context.Context) (*handoff.Head, error) {
	p.store.finalized++
	if p.expected != p.store.head.Digest {
		return nil, domain.ErrHandoffRefused
	}
	return p.store.commit(ctx, p.record)
}

func (p *memoryStep) Abandon(ctx context.Context) error {
	p.store.abandoned++
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.store.fenced = true
	return nil
}

// observe records the terminal as the host does, confirming its reply at once.
func observe(ctx context.Context, s *Capability, t handoff.Terminal) error {
	return s.ObserveTerminal(ctx, t, func(context.Context) error { return nil })
}

type cancelKey struct{}

type fixtureOrigin struct {
	receipt journal.RetirementReceipt
	calls   int
	inside  *bool
}

func (o *fixtureOrigin) WithRetirement(_ context.Context, f func(*journal.RetirementReceipt) error) error {
	if o.inside != nil {
		*o.inside = true
		defer func() { *o.inside = false }()
	}
	o.calls++
	r := o.receipt
	r.Write = journal.CopyRetirement(r.Write)
	return f(&r)
}

func binding() handoff.Binding {
	return handoff.Binding{
		ProfileID:         "profile",
		BackendGeneration: "generation-1",
		BuildID:           "build",
		HostLifetimeID:    "host-1",
		ChildLaunchID:     "child-1",
		ParentRoot: journal.Root{
			Device:   1,
			Inode:    2,
			OwnerUID: 501,
		},
		ChatRoot: journal.Root{
			Device:   1,
			Inode:    3,
			OwnerUID: 501,
		},
	}
}

func receipt(b handoff.Binding) journal.RetirementReceipt {
	return journal.RetirementReceipt{
		Write: journal.RetirementWrite{
			Scope: journal.Scope{
				ProfileID:         b.ProfileID,
				BackendGeneration: b.BackendGeneration,
			},
			Root:             b.ChatRoot,
			PreviousRevision: 0,
			Revision:         1,
			Turns:            []journal.RetirementTurn{},
		},
		PublicationDigest: [32]byte{7},
	}
}

// Value fixture for hostile receipt sensitivity, not an actual retirement proof.
func cancelledReceipt(b handoff.Binding) journal.RetirementReceipt {
	r := receipt(b)
	fixed := turn.TurnBinding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         1,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    1,
	}
	identity := turn.Identity{
		ProfileID:   fixed.ProfileID,
		OwnerID:     fixed.OwnerID,
		SessionID:   fixed.SessionID,
		TaskID:      fixed.TaskID,
		TurnID:      fixed.TurnID,
		OperationID: fixed.OperationID,
		Generation:  fixed.TurnGeneration,
	}
	r.Write.PreviousRevision, r.Write.Revision = 3, 4
	r.Write.Turns = []journal.RetirementTurn{{
		Binding:              fixed,
		AcknowledgedRevision: 3,
		Snapshot: turn.Snapshot{
			Identity:  identity,
			Phase:     turn.Cancelled,
			HasResult: true,
			Result: turn.Result{
				ID:      "result",
				Outcome: turn.CancelledOutcome,
				Code:    "NOT_DISPATCHED",
			},
			DeliveryAcknowledged: true,
			LifecycleSettled:     true,
		},
	}}
	return r
}

func prepared(t *testing.T) (*Capability, *memoryStore, handoff.Publication) {
	t.Helper()
	m := &memoryStore{}
	s, _ := New(m)
	b := binding()
	p, err := captured(s, context.Background(), b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
	if err != nil {
		t.Fatal(err)
	}
	return s, m, *p
}

func acknowledged(t *testing.T) (*Capability, *memoryStore, handoff.Publication, [32]byte) {
	t.Helper()
	s, m, p := prepared(t)
	d, err := acked(s, context.Background(), handoff.ACK{Publication: p})
	if err != nil {
		t.Fatal(err)
	}
	return s, m, p, d
}

func terminal(p handoff.Publication, d [32]byte) handoff.Terminal {
	zero := 0
	return handoff.Terminal{
		Publication:    p,
		KnownACKDigest: d,
		Kind:           handoff.NormalExit,
		StopMode:       handoff.GracefulStop,
		ExitCode:       &zero,
	}
}

func terminated(t *testing.T) (*Capability, *memoryStore, handoff.Publication) {
	t.Helper()
	s, m, p, d := acknowledged(t)
	if err := observe(context.Background(), s, terminal(p, d)); err != nil {
		t.Fatal(err)
	}
	return s, m, p
}

func consumption() handoff.Consumption {
	b := binding()
	b.BackendGeneration = "generation-2"
	b.HostLifetimeID = "host-2"
	b.ChildLaunchID = "child-2"
	return handoff.Consumption{
		PreviousHostDrainConfirmed: true,
		Next: journal.Scope{
			ProfileID:         "profile",
			BackendGeneration: "generation-2",
		},
		AttemptID:   "attempt-2",
		NextBinding: b,
	}
}

// Use actual live Service.Retire; journal remains a CPU fixture. This protects
// the origin callback/no-IO boundary without implying native qualification.
type trackingGate struct {
	sync.Mutex
	inside bool
}

func (g *trackingGate) Lock() { g.Mutex.Lock(); g.inside = true }

func (g *trackingGate) Unlock() { g.inside = false; g.Mutex.Unlock() }

type liveJournal struct {
	root journal.Root
}

func (j liveJournal) OpenJournal(_ context.Context, s journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Root:  j.root,
		Scope: s,
	}, nil
}

func (j liveJournal) CommitJournal(context.Context, repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	return nil, errors.New("unused")
}

func (j liveJournal) RetireJournal(_ context.Context, w journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return &journal.RetirementReceipt{
		Write:             journal.CopyRetirement(w),
		PublicationDigest: [32]byte{7},
	}, nil
}

// Deterministic exact-reply journal, without native durability qualification.
type withdrawalJournal struct {
	liveJournal
	writes       []repoport.JournalWrite
	failRevision uint64
}

func (j *withdrawalJournal) CommitJournal(_ context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	if w.PreviousRevision != uint64(len(j.writes)) || w.Revision != w.PreviousRevision+1 {
		return nil, errors.New("crossed fixture revision")
	}
	j.writes = append(j.writes, w)
	if w.Revision == j.failRevision {
		return nil, errors.New("lost fixture reply")
	}
	return &repoport.JournalReceipt{Write: w}, nil
}

func (m *memoryStore) HandoffGuard() owner.Gate { return &m.guard }

func Digest(r handoff.Record) ([32]byte, error) {
	if err := r.Validate(); err != nil {
		return [32]byte{}, err
	}
	raw, e := json.Marshal(r)
	return sha256.Sum256(raw), e
}

func (m *memoryStore) DigestHandoff(r handoff.Record) ([32]byte, error) { return Digest(r) }

func (m *memoryStore) FenceHandoffs(context.Context) error { m.fenced = true; return nil }

func terminateReceipt(t *testing.T, s *Capability, b handoff.Binding, id string, value journal.RetirementReceipt) handoff.Publication {
	t.Helper()
	ctx := context.Background()
	p, err := captured(s, ctx, b, id, &fixtureOrigin{receipt: value})
	if err != nil {
		t.Fatal(err)
	}
	ack, err := acked(s, ctx, handoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	if err := observe(ctx, s, terminal(*p, ack)); err != nil {
		t.Fatal(err)
	}
	return *p
}

func admitOn(s *lifecyclecap.Capability, ctx context.Context, b turn.TurnBinding, digest string) (capabilityport.ReadTurn, error) {
	return s.Admit(ctx, capabilityport.AdmitParams{
		Binding: b,
		Digest:  digest,
	})
}

func prepareOn(s *lifecyclecap.Capability, ctx context.Context, deadline uint64) (*turn.TurnBinding, error) {
	return s.PrepareNext(ctx, deadline)
}

func createOn(s *lifecyclecap.Capability, ctx context.Context, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Create(ctx, input)
}

func followOn(s *lifecyclecap.Capability, ctx context.Context, previous capabilityport.LiveConversation, input conversation.Input) (capabilityport.LiveConversation, error) {
	return s.Follow(ctx, capabilityport.FollowParams{
		Previous: previous,
		Input:    input,
	})
}

func withdrawOn(_ *lifecyclecap.Capability, ctx context.Context, h capabilityport.ReadTurn) error {
	return h.Withdraw(ctx)
}

// The helpers below keep each operation's value shape for the cases and hold the
// operation contract: a refusal has no result, anything else has one.

func captured(s *Capability, ctx context.Context, binding handoff.Binding, id string, origin repoport.CleanRetirement) (*handoff.Publication, error) {
	out, err := s.Capture(ctx, capabilityport.CaptureHandoffParams{
		Binding:   binding,
		HandoffID: id,
		Origin:    origin,
	})
	if (out == nil) == (err == nil) {
		panic("capture result disagrees with its refusal")
	}
	return out, err
}

func acked(s *Capability, ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	out, err := s.Acknowledge(ctx, ack)
	if (out == [32]byte{}) == (err == nil) {
		panic("acknowledgement result disagrees with its refusal")
	}
	return out, err
}

func consumeOnce(s *Capability, ctx context.Context, publication handoff.Publication, consumption handoff.Consumption) (*successor, error) {
	out, err := consume(ctx, s, publication, consumption)
	if (out == nil) == (err == nil) {
		panic("consumption result disagrees with its refusal")
	}
	return out, err
}

// retired returns the original proof only on success.
func retired(s *lifecyclecap.Capability, ctx context.Context) (repoport.CleanRetirement, error) {
	out, err := s.Retire(ctx)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// These direct owning checks are mutation-sensitive: removing the origin or ACK
// requirement alone makes its corresponding regression fail.
func TestClosedRecordRequiresOriginAndACK(t *testing.T) {
	_, m, _ := prepared(t)
	r := handoff.CopyRecord(*m.head.Record)
	r.Stage = handoff.Acknowledged
	r.ACK = &handoff.ACK{Publication: r.Publication}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Run("origin", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.Origin = ""
		if err := bad.Validate(); err == nil {
			t.Fatal("missing origin accepted")
		}
	})
	t.Run("ACK", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.ACK = nil
		if err := bad.Validate(); err == nil {
			t.Fatal("missing initiating host ACK accepted")
		}
	})
}

func TestCheckRefusesInItsOrder(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	s, _ := New(&memoryStore{})
	if err := s.check(context.Background()); err != nil {
		t.Fatal("usable owner refused", err)
	}
	if err := s.check(nil); err != domain.ErrHandoffInvalid {
		t.Fatal("missing context", err)
	}
	if err := s.check(cancelled); err != domain.ErrHandoffCancelled {
		t.Fatal("cancelled context", err)
	}
	s.uncertain = true
	if err := s.check(cancelled); err != domain.ErrHandoffUnknown {
		t.Fatal("uncertainty precedes cancellation", err)
	}
}

func TestUncertainPublicationAtEveryStepIsSticky(t *testing.T) {
	for _, fault := range []string{"error", "nil", "digest", "record", "crossed-digest", "prefix", "cancel"} {
		for _, stage := range []string{"capture", "ACK", "terminal", "consume"} {
			t.Run(fault+"/"+stage, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
				m := &memoryStore{}
				s, _ := New(m)
				b := binding()
				p := handoff.Publication{}
				d := [32]byte{}
				if stage != "capture" {
					v, e := captured(s, ctx, b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
					if e != nil {
						t.Fatal(e)
					}
					p = *v
				}
				if stage == "terminal" || stage == "consume" {
					var e error
					d, e = acked(s, ctx, handoff.ACK{Publication: p})
					if e != nil {
						t.Fatal(e)
					}
				}
				if stage == "consume" {
					if e := observe(ctx, s, terminal(p, d)); e != nil {
						t.Fatal(e)
					}
				}
				m.fault = fault
				var err error
				switch stage {
				case "capture":
					_, err = captured(s, ctx, b, "handoff-1", &fixtureOrigin{receipt: receipt(b)})
				case "ACK":
					_, err = acked(s, ctx, handoff.ACK{Publication: p})
				case "terminal":
					// A completion is judged under its own context: the public
					// observation detaches it, the private steps do not.
					step, e := s.prepare(ctx, terminal(p, d))
					if e != nil {
						err = e
						break
					}
					_, err = step.finalize(ctx)
				case "consume":
					var proof *successor
					proof, err = consumeOnce(s, ctx, p, consumption())
					if proof != nil {
						t.Fatal("unknown consumption minted proof")
					}
				}
				if err != domain.ErrHandoffUnknown {
					t.Fatal("unknown upgraded", err)
				}
				if !m.fenced {
					t.Fatal("unknown publication left unfenced")
				}
				calls := m.calls
				m.fault = ""
				fresh, _ := New(m)
				if _, e := consumeOnce(fresh, context.Background(), p, consumption()); e != domain.ErrHandoffUnknown {
					t.Fatal("uncertain bytes reopened", e)
				}
				if _, e := captured(s, context.Background(), b, "new", &fixtureOrigin{receipt: receipt(b)}); e != domain.ErrHandoffUnknown || m.calls != calls {
					t.Fatal("sticky uncertainty retried", e)
				}
			})
		}
	}
}

func TestMarkUnknownFencesOnceDespiteCancellation(t *testing.T) {
	m := &memoryStore{}
	s, _ := New(m)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.markUnknown(ctx)
	if !s.uncertain || !m.fenced {
		t.Fatal("uncertainty left unfenced", s.uncertain, m.fenced)
	}
	m.fenced = false
	s.markUnknown(ctx)
	if m.fenced {
		t.Fatal("fenced twice")
	}
}

func TestEachMissingEvidence(t *testing.T) {
	s, m, p := prepared(t)
	if err := observe(context.Background(), s, terminal(p, [32]byte{9})); err != domain.ErrHandoffRefused {
		t.Fatal("omitted ACK allowed", err)
	}
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != domain.ErrHandoffRefused {
		t.Fatal("missing ACK/terminal allowed", err)
	}
	if m.calls != 1 {
		t.Fatal("refused operation performed IO")
	}
	s, m, p, d := acknowledged(t)
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != domain.ErrHandoffRefused {
		t.Fatal("missing terminal allowed", err)
	}
	if d == ([32]byte{}) || m.calls != 2 {
		t.Fatal("ACK missing")
	}
	m.head.Record.Origin = ""
	m.head.Digest = [32]byte{8}
	if err := observe(context.Background(), s, terminal(p, d)); err != domain.ErrHandoffUnknown {
		t.Fatal("omitted origin allowed", err)
	}
}

func TestExactChainAndOneShotProof(t *testing.T) {
	s, m, p := terminated(t)
	next, err := consumeOnce(s, context.Background(), p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	if next.scope != consumption().Next || m.head.Record.Stage != handoff.Consumed || m.calls != 4 {
		t.Fatal("missing durable consumption")
	}
	if _, err = consumeOnce(s, context.Background(), p, consumption()); !errors.Is(err, domain.ErrHandoffRefused) {
		t.Fatal("consumption replay", err)
	}
	calls := 0
	if err = next.WithRetirement(context.Background(), func(r *journal.RetirementReceipt) error {
		calls++
		if !journal.SameRetirement(r.Write, receipt(binding()).Write) || r.PublicationDigest != p.ReceiptDigest {
			t.Fatal("origin changed")
		}
		r.Write.Scope.ProfileID = "mutated"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = next.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { calls++; return nil }); !errors.Is(err, domain.ErrHandoffRefused) || calls != 1 {
		t.Fatal("proof replay", err)
	}
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capabilityport.LiveConversation, resultID string) error {
	return c.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  *c.Admission(),
		ResultID: resultID,
	})
}
