package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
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
func (*memoryStore) HistoryPage(context.Context, repo.HistoryAnchor, string, uint32) (*repo.HistoryPage, error) {
	return nil, Refused
}
func (*memoryStore) HistoryFind(context.Context, repo.HistoryAnchor, string, repo.HistoryKey) (*repo.HistoryMatch, error) {
	return nil, Refused
}
func (*memoryStore) HistoryTail(context.Context, repo.HistoryAnchor, string, string) (*repo.HistoryMatch, error) {
	return nil, Refused
}

func (m *memoryStore) Load(context.Context) (*handoff.Head, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	if m.fenced {
		return nil, Unknown
	}
	if m.head.Record == nil {
		return &handoff.Head{}, nil
	}
	r := handoff.CopyRecord(*m.head.Record)
	return &handoff.Head{Record: &r, Digest: m.head.Digest, EmptyRetirementChain: m.head.EmptyRetirementChain}, nil
}
func (m *memoryStore) Publish(ctx context.Context, expected [32]byte, r handoff.Record) (*handoff.Head, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	m.calls++
	if expected != m.head.Digest {
		return nil, Refused
	}
	if err := r.ValidateTransition(m.head.Record, m.head.Digest); err != nil {
		return nil, err
	}
	return m.commit(ctx, r)
}

// commit makes r the head and answers with the configured reply fault.
func (m *memoryStore) commit(ctx context.Context, r handoff.Record) (*handoff.Head, error) {
	digest, _ := Digest(r)
	r = handoff.CopyRecord(r)
	emptyChain := (m.head.Record == nil || m.head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	m.head = handoff.Head{Record: &r, Digest: digest, EmptyRetirementChain: emptyChain}
	switch m.fault {
	case "error":
		return nil, errors.New("lost publication")
	case "nil":
		return nil, nil
	case "digest":
		return &handoff.Head{Record: &r, Digest: [32]byte{}}, nil
	case "crossed-digest":
		return &handoff.Head{Record: &r, Digest: [32]byte{5}}, nil
	case "record":
		r.Origin = ""
		return &handoff.Head{Record: &r, Digest: digest}, nil
	case "prefix":
		return &handoff.Head{Record: &r, Digest: digest, EmptyRetirementChain: !emptyChain}, nil
	case "cancel":
		if cancel, ok := ctx.Value(cancelKey{}).(context.CancelFunc); ok {
			cancel()
		}
	}
	return m.Load(ctx)
}

// Prepare holds the Terminated step back until Finalize publishes it; the
// "prepare-" faults are its own reply, the others that of Finalize.
func (m *memoryStore) Prepare(ctx context.Context, expected [32]byte, r handoff.Record) (repo.HandoffPreparation, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	m.calls++
	if expected != m.head.Digest || r.Stage != handoff.Terminated {
		return nil, Refused
	}
	if err := r.ValidateTransition(m.head.Record, m.head.Digest); err != nil {
		return nil, err
	}
	step := &memoryStep{store: m, expected: expected, record: handoff.CopyRecord(r)}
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
		return nil, Refused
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

// observe records the terminal and completes it at once, as the recorder does
// when the host confirms its reply.
func observe(ctx context.Context, s *Service, t handoff.Terminal) error {
	_, err := observed(s, ctx, t)
	return err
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
	return handoff.Binding{ProfileID: "profile", BackendGeneration: "generation-1", BuildID: "build", HostLifetimeID: "host-1", ChildLaunchID: "child-1", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}
func receipt(b handoff.Binding) journal.RetirementReceipt {
	return journal.RetirementReceipt{Write: journal.RetirementWrite{Scope: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, Root: b.ChatRoot, PreviousRevision: 0, Revision: 1, Turns: []journal.RetirementTurn{}}, PublicationDigest: [32]byte{7}}
}

// Value fixture for hostile receipt sensitivity, not an actual retirement proof.
func cancelledReceipt(b handoff.Binding) journal.RetirementReceipt {
	r := receipt(b)
	fixed := turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}
	identity := turn.Identity{ProfileID: fixed.ProfileID, OwnerID: fixed.OwnerID, SessionID: fixed.SessionID, TaskID: fixed.TaskID, TurnID: fixed.TurnID, OperationID: fixed.OperationID, Generation: fixed.TurnGeneration}
	r.Write.PreviousRevision, r.Write.Revision = 3, 4
	r.Write.Turns = []journal.RetirementTurn{{Binding: fixed, AcknowledgedRevision: 3, Snapshot: turn.Snapshot{Identity: identity, Phase: turn.Cancelled, HasResult: true, Result: turn.Result{ID: "result", Outcome: turn.CancelledOutcome, Code: "NOT_DISPATCHED"}, DeliveryAcknowledged: true, LifecycleSettled: true}}}
	return r
}

func prepared(t *testing.T) (*Service, *memoryStore, handoff.Publication) {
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
func acknowledged(t *testing.T) (*Service, *memoryStore, handoff.Publication, [32]byte) {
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
	return handoff.Terminal{Publication: p, KnownACKDigest: d, Kind: handoff.NormalExit, StopMode: handoff.GracefulStop, ExitCode: &zero}
}
func terminated(t *testing.T) (*Service, *memoryStore, handoff.Publication) {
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
	return handoff.Consumption{PreviousHostDrainConfirmed: true, Next: journal.Scope{ProfileID: "profile", BackendGeneration: "generation-2"}, AttemptID: "attempt-2", NextBinding: b}
}

func TestExactChainAndOneShotProof(t *testing.T) {
	s, m, p := terminated(t)
	next, err := consumeOnce(s, context.Background(), p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	if next.Scope != consumption().Next || m.head.Record.Stage != handoff.Consumed || m.calls != 4 {
		t.Fatal("missing durable consumption")
	}
	if _, err = consumeOnce(s, context.Background(), p, consumption()); !errors.Is(err, Refused) {
		t.Fatal("consumption replay", err)
	}
	calls := 0
	if err = next.Proof.WithRetirement(context.Background(), func(r *journal.RetirementReceipt) error {
		calls++
		if !journal.SameRetirement(r.Write, receipt(binding()).Write) || r.PublicationDigest != p.ReceiptDigest {
			t.Fatal("origin changed")
		}
		r.Write.Scope.ProfileID = "mutated"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = next.Proof.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { calls++; return nil }); !errors.Is(err, Refused) || calls != 1 {
		t.Fatal("proof replay", err)
	}
}
func TestEachMissingEvidence(t *testing.T) {
	s, m, p := prepared(t)
	if err := observe(context.Background(), s, terminal(p, [32]byte{9})); err != Refused {
		t.Fatal("omitted ACK allowed", err)
	}
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != Refused {
		t.Fatal("missing ACK/terminal allowed", err)
	}
	if m.calls != 1 {
		t.Fatal("refused operation performed IO")
	}
	s, m, p, d := acknowledged(t)
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != Refused {
		t.Fatal("missing terminal allowed", err)
	}
	if d == ([32]byte{}) || m.calls != 2 {
		t.Fatal("ACK missing")
	}
	m.head.Record.Origin = ""
	m.head.Digest = [32]byte{8}
	if err := observe(context.Background(), s, terminal(p, d)); err != Unknown {
		t.Fatal("omitted origin allowed", err)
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
					err = observe(ctx, s, terminal(p, d))
				case "consume":
					var proof *ConsumeResult
					proof, err = consumeOnce(s, ctx, p, consumption())
					if proof != nil {
						t.Fatal("unknown consumption minted proof")
					}
				}
				if err != Unknown {
					t.Fatal("unknown upgraded", err)
				}
				calls := m.calls
				m.fault = ""
				fresh, _ := New(m)
				if _, e := consumeOnce(fresh, context.Background(), p, consumption()); e != Unknown {
					t.Fatal("uncertain bytes reopened", e)
				}
				if _, e := captured(s, context.Background(), b, "new", &fixtureOrigin{receipt: receipt(b)}); e != Unknown || m.calls != calls {
					t.Fatal("sticky uncertainty retried", e)
				}
			})
		}
	}
}

// Use actual live Service.Retire; journal remains a CPU fixture. This protects
// the origin callback/no-IO boundary without implying native qualification.
type trackingGate struct {
	sync.Mutex
	inside bool
}

func (g *trackingGate) Lock()   { g.Mutex.Lock(); g.inside = true }
func (g *trackingGate) Unlock() { g.inside = false; g.Mutex.Unlock() }

type liveJournal struct{ root journal.Root }

func (j liveJournal) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Root: j.root, Scope: s}, nil
}
func (j liveJournal) Commit(context.Context, repo.JournalWrite) (*repo.JournalReceipt, error) {
	return nil, errors.New("unused")
}
func (j liveJournal) Retire(_ context.Context, w journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return &journal.RetirementReceipt{Write: journal.CopyRetirement(w), PublicationDigest: [32]byte{7}}, nil
}

// Deterministic exact-reply journal, without native durability qualification.
type withdrawalJournal struct {
	liveJournal
	writes       []repo.JournalWrite
	failRevision uint64
}

func (j *withdrawalJournal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.PreviousRevision != uint64(len(j.writes)) || w.Revision != w.PreviousRevision+1 {
		return nil, errors.New("crossed fixture revision")
	}
	j.writes = append(j.writes, w)
	if w.Revision == j.failRevision {
		return nil, errors.New("lost fixture reply")
	}
	return &repo.JournalReceipt{Write: w}, nil
}

func TestActualWithdrawReadIntentRetireAndHandoff(t *testing.T) {
	for _, name := range []string{"read", "multiple", "queued-cancel"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			g := &trackingGate{}
			j := &withdrawalJournal{liveJournal: liveJournal{root: b.ChatRoot}}
			actual, err := lifecycle.New(ctx, receipt(b).Write.Scope, lifecycle.Dependencies{Gate: g, Journal: j})
			if err != nil {
				t.Fatal(err)
			}
			fixed := cancelledReceipt(b).Write.Turns[0].Binding
			ids := []string{"operation"}
			if name == "multiple" {
				ids = []string{"operation-z", "operation-a"}
			}
			for _, id := range ids {
				fixed.OperationID, fixed.TurnID = id, id
				h, err := admitOn(actual, ctx, fixed, strings.Repeat("a", 64))
				if err != nil {
					t.Fatal(err)
				}
				if name == "queued-cancel" {
					if _, err := applyOn(actual, ctx, h, lifecycle.Change{Action: lifecycle.Enqueue}); err != nil {
						t.Fatal(err)
					}
					if _, err := cancelOn(actual, ctx, h, "result"); err != nil {
						t.Fatal(err)
					}
					if _, err := applyOn(actual, ctx, h, lifecycle.Change{Action: lifecycle.Acknowledge, ResultID: "result"}); err != nil {
						t.Fatal(err)
					}
				} else if err := withdrawOn(actual, ctx, h); err != nil {
					t.Fatal(err)
				}
				if err := h.WithCurrent(ctx, func(c *capability.CurrentTurn) error {
					if c != nil {
						t.Fatal("closed read remained current")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			origin, err := retired(actual, ctx)
			if err != nil {
				t.Fatal(err)
			}
			m := &memoryStore{inside: &g.inside}
			s, _ := New(m)
			p, err := captured(s, ctx, b, "handoff", origin)
			if err != nil {
				t.Fatal(err)
			}
			w := m.head.Record.Receipt.Write
			if len(w.Turns) != len(ids) || w.PreviousRevision != uint64(len(j.writes)) {
				t.Fatal("actual turns/history lost")
			}
			for _, retired := range w.Turns {
				entry := j.writes[retired.AcknowledgedRevision-1].Entry
				if entry.Kind != "acknowledge" || !entry.Closed || entry.Binding != retired.Binding || entry.After != retired.Snapshot {
					t.Fatal("ACK revision is not exact original transition")
				}
			}
			d, err := acked(s, ctx, handoff.ACK{Publication: *p})
			if err != nil {
				t.Fatal(err)
			}
			// Terminal and host drain are explicit fixtures, not process evidence.
			if err := observe(ctx, s, terminal(*p, d)); err != nil {
				t.Fatal(err)
			}
			next, err := consumeOnce(s, ctx, *p, consumption())
			if err != nil {
				t.Fatal(err)
			}
			if err := next.Proof.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
				if !journal.SameRetirement(r.Write, w) {
					t.Fatal("consumed proof lost original receipt")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := next.Proof.WithRetirement(ctx, func(*journal.RetirementReceipt) error { t.Fatal("proof replay callback"); return nil }); !errors.Is(err, Refused) {
				t.Fatal("proof replay", err)
			}
			if _, err := consumeOnce(s, ctx, *p, consumption()); !errors.Is(err, Refused) {
				t.Fatal("consumption replay", err)
			}
		})
	}
}

func TestActualUnknownWithdrawalCannotSupplyHandoffOrigin(t *testing.T) {
	for _, revision := range []uint64{2, 3} {
		t.Run(map[uint64]string{2: "cancel", 3: "ACK"}[revision], func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			j := &withdrawalJournal{liveJournal: liveJournal{root: b.ChatRoot}, failRevision: revision}
			actual, err := lifecycle.New(ctx, receipt(b).Write.Scope, lifecycle.Dependencies{Gate: &sync.Mutex{}, Journal: j})
			if err != nil {
				t.Fatal(err)
			}
			h, err := admitOn(actual, ctx, cancelledReceipt(b).Write.Turns[0].Binding, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			if err := withdrawOn(actual, ctx, h); err == nil {
				t.Fatal("unknown withdrawal succeeded")
			}
			origin, err := retired(actual, ctx)
			if origin != nil || !errors.Is(err, lifecycle.Unsettled) {
				t.Fatal("unknown minted origin", err)
			}
			m := &memoryStore{}
			s, _ := New(m)
			if p, err := captured(s, ctx, b, "handoff", origin); p != nil || err == nil || m.calls != 0 {
				t.Fatal("unknown origin captured", err)
			}
			if uint64(len(j.writes)) != revision {
				t.Fatal("unknown journal retried")
			}
		})
	}
}

func TestNeverDispatchedHandoffKeepsHostAndSuccessorFences(t *testing.T) {
	for _, name := range []string{"before-ACK", "crossed-ACK", "unknown-terminal", "forced-stop", "cross-build", "missing-drain", "old-host", "old-child", "cross-root", "receipt-change"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			origin := &fixtureOrigin{receipt: cancelledReceipt(b)}
			m := &memoryStore{}
			s, _ := New(m)
			p, err := captured(s, ctx, b, "handoff", origin)
			if err != nil {
				t.Fatal(err)
			}
			if name == "before-ACK" {
				if err := observe(ctx, s, terminal(*p, [32]byte{1})); !errors.Is(err, Refused) || m.calls != 1 {
					t.Fatal("missing host ACK accepted", err)
				}
				return
			}
			d, err := acked(s, ctx, handoff.ACK{Publication: *p})
			if err != nil {
				t.Fatal(err)
			}
			if name == "receipt-change" {
				bad := handoff.CopyRecord(*m.head.Record)
				bad.Stage = handoff.Terminated
				event := terminal(*p, d)
				bad.Terminal = &event
				bad.Receipt.Write.Turns[0].Binding.TaskEpoch++
				if err := bad.Validate(); err != nil {
					t.Fatal("fixture must otherwise be admissible", err)
				}
				if err := bad.ValidateTransition(m.head.Record, d); !errors.Is(err, Refused) {
					t.Fatal("original receipt replaced", err)
				}
				return
			}
			event := terminal(*p, d)
			switch name {
			case "crossed-ACK":
				event.KnownACKDigest[0]++
			case "unknown-terminal":
				event.Kind = "EOF"
			case "forced-stop":
				event.StopMode = handoff.ForcedStop
			}
			if name == "crossed-ACK" || name == "unknown-terminal" || name == "forced-stop" {
				if err := observe(ctx, s, event); err == nil || m.calls != 2 {
					t.Fatal("unclean terminal accepted", err)
				}
				return
			}
			if err := observe(ctx, s, event); err != nil {
				t.Fatal(err)
			}
			c := consumption()
			switch name {
			case "cross-build":
				c.NextBinding.BuildID = "other"
			case "missing-drain":
				c.PreviousHostDrainConfirmed = false
			case "old-host":
				c.NextBinding.HostLifetimeID = b.HostLifetimeID
			case "old-child":
				c.NextBinding.ChildLaunchID = b.ChildLaunchID
			case "cross-root":
				c.NextBinding.ChatRoot.Inode++
			}
			if next, err := consumeOnce(s, ctx, *p, c); next != nil || !errors.Is(err, Refused) || m.calls != 3 {
				t.Fatal("unsafe successor accepted", err)
			}
		})
	}
}
func (m *memoryStore) Guard() domainowner.Gate { return &m.guard }
func Digest(r handoff.Record) ([32]byte, error) {
	if err := r.Validate(); err != nil {
		return [32]byte{}, err
	}
	raw, e := json.Marshal(r)
	return sha256.Sum256(raw), e
}

func (m *memoryStore) Digest(r handoff.Record) ([32]byte, error) { return Digest(r) }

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

func (m *memoryStore) Fence(context.Context) error { m.fenced = true; return nil }

func terminateReceipt(t *testing.T, s *Service, b handoff.Binding, id string, value journal.RetirementReceipt) handoff.Publication {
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

func TestOpenerReturnsNewsOwnerOrError(t *testing.T) {
	if owner, err := (Opener{}).Open(nil); err != Invalid || owner != nil {
		t.Fatalf("Open(nil) = %v, %v", owner, err)
	}
}

func admitOn(s *lifecycle.Service, ctx context.Context, b turn.TurnBinding, digest string) (*lifecycle.Handle, error) {
	r, err := s.Admit(ctx, lifecycle.AdmitCommand{Binding: b, Digest: digest})
	if r == nil {
		return nil, err
	}
	return r.Admission, err
}

func applyOn(s *lifecycle.Service, ctx context.Context, h *lifecycle.Handle, change lifecycle.Change) (*turn.Snapshot, error) {
	r, err := s.Apply(ctx, lifecycle.ApplyCommand{Admission: h, Change: change})
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}

func cancelOn(s *lifecycle.Service, ctx context.Context, h *lifecycle.Handle, resultID string) (*turn.Snapshot, error) {
	r, err := s.Cancel(ctx, lifecycle.CancelCommand{Admission: h, ResultID: resultID})
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}

func prepareOn(s *lifecycle.Service, ctx context.Context, deadline uint64) (*browser.Binding, error) {
	r, err := s.PrepareNext(ctx, lifecycle.PrepareNextCommand{DeadlineMillis: deadline})
	if r == nil {
		return nil, err
	}
	return &r.Binding, err
}

func createOn(s *lifecycle.Service, ctx context.Context, input domainconversation.Input) (*lifecycle.Conversation, error) {
	r, err := s.CreateConversation(ctx, lifecycle.CreateConversationCommand{Input: input})
	if r == nil {
		return nil, err
	}
	return r.Conversation, err
}

func followOn(s *lifecycle.Service, ctx context.Context, previous *lifecycle.Conversation, input domainconversation.Input) (*lifecycle.Conversation, error) {
	r, err := s.FollowConversation(ctx, lifecycle.FollowConversationCommand{Previous: previous, Input: input})
	if r == nil {
		return nil, err
	}
	return r.Conversation, err
}

func withdrawOn(s *lifecycle.Service, ctx context.Context, h *lifecycle.Handle) error {
	_, err := s.WithdrawReadIntent(ctx, lifecycle.WithdrawReadIntentCommand{Admission: h})
	return err
}

// The helpers below keep each operation's value shape for the cases and hold the
// operation contract: a refusal has no result, anything else has one.

func captured(s *Service, ctx context.Context, binding handoff.Binding, id string, origin repo.CleanRetirement) (*handoff.Publication, error) {
	out, err := s.Capture(ctx, CaptureCommand{Binding: binding, HandoffID: id, Origin: origin})
	if (out == nil) == (err == nil) {
		panic("capture result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return &out.Publication, nil
}

func acked(s *Service, ctx context.Context, ack handoff.ACK) ([32]byte, error) {
	out, err := s.Acknowledge(ctx, AcknowledgeCommand{ACK: ack})
	if (out == nil) == (err == nil) {
		panic("acknowledgement result disagrees with its refusal")
	}
	if err != nil {
		return [32]byte{}, err
	}
	return out.Digest, nil
}

func observed(s *Service, ctx context.Context, terminal handoff.Terminal) (*ObserveTerminalResult, error) {
	out, err := For(s, func(context.Context) error { return nil }).ObserveTerminal(ctx, ObserveTerminalCommand{Terminal: terminal})
	if (out == nil) == (err == nil) {
		panic("observation result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func consumeOnce(s *Service, ctx context.Context, publication handoff.Publication, consumption handoff.Consumption) (*ConsumeResult, error) {
	out, err := s.Consume(ctx, ConsumeCommand{Publication: publication, Consumption: consumption})
	if (out == nil) == (err == nil) {
		panic("consumption result disagrees with its refusal")
	}
	return out, err
}

// retired keeps the retirement operation's value shape for the cases.
func retired(s *lifecycle.Service, ctx context.Context) (repo.CleanRetirement, error) {
	out, err := s.Retire(ctx, lifecycle.RetireCommand{})
	if err != nil {
		return nil, err
	}
	return out.Retirement, nil
}
