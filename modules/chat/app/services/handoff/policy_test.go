package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/domain/browser"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/modules/chat/domain/owner"
	"github.com/legrch/farol/modules/chat/domain/turn"
)

// Memory ports qualify policy only, not native durability, processes or host ACK.
type memoryStore struct {
	guard  sync.Mutex
	fenced bool
	head   repo.HandoffHead
	fault  string
	calls  int
	// finalized counts completions of prepared steps.
	finalized int
	inside    *bool
}

func (m *memoryStore) Load(context.Context) (*repo.HandoffHead, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	if m.fenced {
		return nil, Unknown
	}
	if m.head.Record == nil {
		return &repo.HandoffHead{}, nil
	}
	r := handoff.CopyRecord(*m.head.Record)
	return &repo.HandoffHead{Record: &r, Digest: m.head.Digest, EmptyRetirementChain: m.head.EmptyRetirementChain}, nil
}
func (m *memoryStore) Publish(ctx context.Context, expected [32]byte, r handoff.Record) (*repo.HandoffHead, error) {
	if m.inside != nil && *m.inside {
		panic("IO inside origin callback")
	}
	m.calls++
	if expected != m.head.Digest {
		return nil, Refused
	}
	if err := ValidateTransition(m.head.Record, m.head.Digest, r); err != nil {
		return nil, err
	}
	return m.commit(ctx, r)
}

// commit makes r the head and answers with the configured reply fault.
func (m *memoryStore) commit(ctx context.Context, r handoff.Record) (*repo.HandoffHead, error) {
	digest, _ := Digest(r)
	r = handoff.CopyRecord(r)
	emptyChain := (m.head.Record == nil || m.head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0
	m.head = repo.HandoffHead{Record: &r, Digest: digest, EmptyRetirementChain: emptyChain}
	switch m.fault {
	case "error":
		return nil, errors.New("lost publication")
	case "nil":
		return nil, nil
	case "digest":
		return &repo.HandoffHead{Record: &r, Digest: [32]byte{}}, nil
	case "crossed-digest":
		return &repo.HandoffHead{Record: &r, Digest: [32]byte{5}}, nil
	case "record":
		r.Origin = ""
		return &repo.HandoffHead{Record: &r, Digest: digest}, nil
	case "prefix":
		return &repo.HandoffHead{Record: &r, Digest: digest, EmptyRetirementChain: !emptyChain}, nil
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
	if err := ValidateTransition(m.head.Record, m.head.Digest, r); err != nil {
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

func (p *memoryStep) Finalize(ctx context.Context) (*repo.HandoffHead, error) {
	p.store.finalized++
	if p.expected != p.store.head.Digest {
		return nil, Refused
	}
	return p.store.commit(ctx, p.record)
}
func (p *memoryStep) Abandon(context.Context) error {
	p.store.fenced = true
	return nil
}

// observe records the terminal and completes it at once, as the recorder does
// when the host confirms its reply.
func observe(ctx context.Context, s *Service, t handoff.Terminal) error {
	step, err := observed(s, ctx, t)
	if err != nil {
		return err
	}
	_, err = step.Finalize(ctx)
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

func TestNeverDispatchedReceiptRejectsEachBoundaryBeforePublication(t *testing.T) {
	mutations := map[string]func(*journal.RetirementTurn){
		"profile":                 func(r *journal.RetirementTurn) { r.Binding.ProfileID = "other" },
		"backend":                 func(r *journal.RetirementTurn) { r.Binding.BackendGeneration = "other" },
		"owner":                   func(r *journal.RetirementTurn) { r.Binding.OwnerID = ""; r.Snapshot.Identity.OwnerID = "" },
		"session":                 func(r *journal.RetirementTurn) { r.Binding.SessionID = ""; r.Snapshot.Identity.SessionID = "" },
		"task":                    func(r *journal.RetirementTurn) { r.Binding.TaskID = ""; r.Snapshot.Identity.TaskID = "" },
		"participant":             func(r *journal.RetirementTurn) { r.Binding.ParticipantID = "" },
		"turn":                    func(r *journal.RetirementTurn) { r.Binding.TurnID = ""; r.Snapshot.Identity.TurnID = "" },
		"operation":               func(r *journal.RetirementTurn) { r.Binding.OperationID = ""; r.Snapshot.Identity.OperationID = "" },
		"generation":              func(r *journal.RetirementTurn) { r.Binding.TurnGeneration = 0; r.Snapshot.Identity.Generation = 0 },
		"identity-profile":        func(r *journal.RetirementTurn) { r.Snapshot.Identity.ProfileID = "other" },
		"identity-owner":          func(r *journal.RetirementTurn) { r.Snapshot.Identity.OwnerID = "other" },
		"identity-session":        func(r *journal.RetirementTurn) { r.Snapshot.Identity.SessionID = "other" },
		"identity-task":           func(r *journal.RetirementTurn) { r.Snapshot.Identity.TaskID = "other" },
		"identity-turn":           func(r *journal.RetirementTurn) { r.Snapshot.Identity.TurnID = "other" },
		"identity-operation":      func(r *journal.RetirementTurn) { r.Snapshot.Identity.OperationID = "other" },
		"identity-generation":     func(r *journal.RetirementTurn) { r.Snapshot.Identity.Generation++ },
		"not-closed-phase":        func(r *journal.RetirementTurn) { r.Snapshot.Phase = turn.Admitted },
		"unknown-phase":           func(r *journal.RetirementTurn) { r.Snapshot.Phase = turn.Unknown },
		"delivered-phase":         func(r *journal.RetirementTurn) { r.Snapshot.Phase = turn.Delivered },
		"reserved":                func(r *journal.RetirementTurn) { r.Snapshot.Reserved = true },
		"stale-reservation":       func(r *journal.RetirementTurn) { r.Snapshot.Reservation.Ordinal = 1 },
		"bound":                   func(r *journal.RetirementTurn) { r.Snapshot.Bound = true },
		"stale-binding":           func(r *journal.RetirementTurn) { r.Snapshot.Binding.Reservation.Ordinal = 1 },
		"provider-home":           func(r *journal.RetirementTurn) { r.Snapshot.Binding.Document.ProviderState = turn.ProviderHome },
		"provider-conversation":   func(r *journal.RetirementTurn) { r.Snapshot.Binding.Document.ConversationID = "conversation" },
		"send-intent":             func(r *journal.RetirementTurn) { r.Snapshot.SendIntent = true },
		"accepted":                func(r *journal.RetirementTurn) { r.Snapshot.Accepted = true },
		"delta":                   func(r *journal.RetirementTurn) { r.Snapshot.DeltaCount = 1 },
		"sequence":                func(r *journal.RetirementTurn) { r.Snapshot.LastSequence = 1 },
		"outstanding-call":        func(r *journal.RetirementTurn) { r.Snapshot.OutstandingCallID = "call" },
		"missing-result":          func(r *journal.RetirementTurn) { r.Snapshot.HasResult = false },
		"missing-result-id":       func(r *journal.RetirementTurn) { r.Snapshot.Result.ID = "" },
		"unknown-outcome":         func(r *journal.RetirementTurn) { r.Snapshot.Result.Outcome = turn.UnknownOutcome },
		"completed-outcome":       func(r *journal.RetirementTurn) { r.Snapshot.Result.Outcome = turn.Completed },
		"wrong-code":              func(r *journal.RetirementTurn) { r.Snapshot.Result.Code = "CANCEL_AFTER_SEND" },
		"unacknowledged":          func(r *journal.RetirementTurn) { r.Snapshot.DeliveryAcknowledged = false },
		"unsettled":               func(r *journal.RetirementTurn) { r.Snapshot.LifecycleSettled = false },
		"missing-ack-revision":    func(r *journal.RetirementTurn) { r.AcknowledgedRevision = 0 },
		"early-ack-revision":      func(r *journal.RetirementTurn) { r.AcknowledgedRevision = 2 },
		"retirement-ack-revision": func(r *journal.RetirementTurn) { r.AcknowledgedRevision = 4 },
		"settled-revision":        func(r *journal.RetirementTurn) { r.SettledRevision = 1 },
		"released-revision":       func(r *journal.RetirementTurn) { r.ReleasedRevision = 2 },
		"quiescence":              func(r *journal.RetirementTurn) { r.Quiescence.Confirmed = true },
		"stale-quiescence":        func(r *journal.RetirementTurn) { r.Quiescence.ResultID = "result" },
		"disposal":                func(r *journal.RetirementTurn) { r.Disposal.Confirmed = true },
		"stale-disposal":          func(r *journal.RetirementTurn) { r.Disposal.ResultID = "result" },
		"invented-publication": func(r *journal.RetirementTurn) {
			r.ResultPublication = completedReceipt(binding()).Write.Turns[0].ResultPublication
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			b := binding()
			r := cancelledReceipt(b)
			mutate(&r.Write.Turns[0])
			m := &memoryStore{}
			s, _ := New(m)
			if p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: r}); p != nil || !errors.Is(err, Nonempty) || m.calls != 0 {
				t.Fatal("unsafe turn admitted or published", err)
			}
		})
	}
}

func TestNeverDispatchedReceiptIdentitySyntaxAndRevisionBounds(t *testing.T) {
	for _, name := range []string{"whitespace", "control", "invalid-utf8", "oversized", "missing-history", "short-history", "revision-gap", "overflow", "zero-digest", "scope", "root", "nil-turns"} {
		t.Run(name, func(t *testing.T) {
			b := binding()
			r := cancelledReceipt(b)
			switch name {
			case "whitespace":
				r.Write.Turns[0].Binding.ParticipantID = "bad id"
			case "control":
				r.Write.Turns[0].Binding.ParticipantID = "bad\x7f"
			case "invalid-utf8":
				r.Write.Turns[0].Binding.ParticipantID = string([]byte{255})
			case "oversized":
				r.Write.Turns[0].Binding.ParticipantID = strings.Repeat("x", 121)
			case "missing-history":
				r.Write.PreviousRevision, r.Write.Revision = 0, 1
			case "short-history":
				r.Write.PreviousRevision, r.Write.Revision = 2, 3
			case "revision-gap":
				r.Write.Revision++
			case "overflow":
				r.Write.PreviousRevision, r.Write.Revision = math.MaxUint64-1, math.MaxUint64
			case "zero-digest":
				r.PublicationDigest = [32]byte{}
			case "scope":
				r.Write.Scope.BackendGeneration = "other"
			case "root":
				r.Write.Root.Inode++
			case "nil-turns":
				r.Write.Turns = nil
			}
			m := &memoryStore{}
			s, _ := New(m)
			if p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: r}); p != nil || err == nil || m.calls != 0 {
				t.Fatal("invalid receipt admitted", err)
			}
		})
	}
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
func TestProofFailureCannotReplay(t *testing.T) {
	s, _, p := terminated(t)
	next, err := consumeOnce(s, context.Background(), p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("constructor failed")
	if err = next.Proof.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { return sentinel }); err != sentinel {
		t.Fatal(err)
	}
	if err = next.Proof.WithRetirement(context.Background(), func(*journal.RetirementReceipt) error { return nil }); err != Refused {
		t.Fatal("failed launch replay", err)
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
func TestCaptureRejectsMissingOriginAndNonempty(t *testing.T) {
	for _, name := range []string{"nil-origin", "nil-turns", "nonempty-turns", "zero-digest", "scope", "root", "revision", "prior-history"} {
		t.Run(name, func(t *testing.T) {
			m := &memoryStore{}
			s, _ := New(m)
			b := binding()
			r := receipt(b)
			var o repo.CleanRetirement
			switch name {
			case "nil-origin":
			case "nil-turns":
				r.Write.Turns = nil
			case "nonempty-turns":
				r.Write.Turns = []journal.RetirementTurn{{}}
			case "zero-digest":
				r.PublicationDigest = [32]byte{}
			case "scope":
				r.Write.Scope.BackendGeneration = "other"
			case "root":
				r.Write.Root.Inode++
			case "revision":
				r.Write.Revision++
			case "prior-history":
				r.Write.PreviousRevision = 1
				r.Write.Revision = 2
			}
			if name != "nil-origin" {
				o = &fixtureOrigin{receipt: r}
			}
			if _, err := captured(s, context.Background(), b, "handoff", o); err == nil || m.calls != 0 {
				t.Fatal("invalid origin admitted", err)
			}
		})
	}
}
func TestCrossedACKAndTerminal(t *testing.T) {
	mutations := map[string]func(*handoff.Publication){
		"profile": func(p *handoff.Publication) { p.Binding.ProfileID = "other" }, "parent-device": func(p *handoff.Publication) { p.Binding.ParentRoot.Device++ }, "parent-inode": func(p *handoff.Publication) { p.Binding.ParentRoot.Inode++ }, "parent-uid": func(p *handoff.Publication) { p.Binding.ParentRoot.OwnerUID++ }, "chat-device": func(p *handoff.Publication) { p.Binding.ChatRoot.Device++ }, "chat-inode": func(p *handoff.Publication) { p.Binding.ChatRoot.Inode++ }, "chat-uid": func(p *handoff.Publication) { p.Binding.ChatRoot.OwnerUID++ }, "generation": func(p *handoff.Publication) { p.Binding.BackendGeneration = "other" }, "build": func(p *handoff.Publication) { p.Binding.BuildID = "other" }, "host": func(p *handoff.Publication) { p.Binding.HostLifetimeID = "other" }, "child": func(p *handoff.Publication) { p.Binding.ChildLaunchID = "other" }, "handoff": func(p *handoff.Publication) { p.HandoffID = "other" }, "digest": func(p *handoff.Publication) { p.ReceiptDigest[0]++ },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			s, m, p := prepared(t)
			bad := p
			mutate(&bad)
			if _, err := acked(s, context.Background(), handoff.ACK{Publication: bad}); err != Refused || m.calls != 1 {
				t.Fatal("crossed ACK", err)
			}
			d, err := acked(s, context.Background(), handoff.ACK{Publication: p})
			if err != nil {
				t.Fatal(err)
			}
			if err = observe(context.Background(), s, terminal(bad, d)); err != Refused || m.calls != 2 {
				t.Fatal("crossed child", err)
			}
		})
	}
}
func TestTerminalRejectsUnknownSignalForcedAndBeforeKnownACK(t *testing.T) {
	for _, name := range []string{"signal", "exit1", "no-code", "kind", "stop-missing", "forced", "no-ACK", "crossed-ACK"} {
		t.Run(name, func(t *testing.T) {
			s, m, p, d := acknowledged(t)
			event := terminal(p, d)
			switch name {
			case "signal":
				event.Signal = "SIGTERM"
			case "exit1":
				n := 1
				event.ExitCode = &n
			case "no-code":
				event.ExitCode = nil
			case "kind":
				event.Kind = "EOF"
			case "stop-missing":
				event.StopMode = ""
			case "forced":
				event.StopMode = handoff.ForcedStop
			case "no-ACK":
				event.KnownACKDigest = [32]byte{}
			case "crossed-ACK":
				event.KnownACKDigest[0]++
			}
			if err := observe(context.Background(), s, event); err == nil || m.calls != 2 {
				t.Fatal("unclean terminal admitted", err)
			}
		})
	}
}
func TestInvalidSuccessorAndReplay(t *testing.T) {
	for _, name := range []string{"old-generation", "missing-generation", "cross-profile", "missing-attempt"} {
		t.Run(name, func(t *testing.T) {
			s, m, p := terminated(t)
			c := consumption()
			switch name {
			case "old-generation":
				c.Next.BackendGeneration = p.Binding.BackendGeneration
			case "missing-generation":
				c.Next.BackendGeneration = ""
			case "cross-profile":
				c.Next.ProfileID = "other"
			case "missing-attempt":
				c.AttemptID = ""
			}
			if proof, err := consumeOnce(s, context.Background(), p, c); err == nil || proof != nil || m.calls != 3 {
				t.Fatal("bad successor", err)
			}
		})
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
func TestNextCaptureRequiresConsumedGeneration(t *testing.T) {
	s, m, p := terminated(t)
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != nil {
		t.Fatal(err)
	}
	b := binding()
	b.HostLifetimeID = "host-2"
	b.ChildLaunchID = "child-2"
	if _, err := captured(s, context.Background(), b, "handoff-2", &fixtureOrigin{receipt: receipt(b)}); err != Refused {
		t.Fatal("old generation origin", err)
	}
	b.BackendGeneration = "generation-2"
	if _, err := captured(s, context.Background(), b, "handoff-2", &fixtureOrigin{receipt: receipt(b)}); err != nil || m.head.Record.Stage != handoff.Captured {
		t.Fatal("matching actual successor refused", err)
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

func TestNeverDispatchedRegistryOrderUniquenessAndEveryTurn(t *testing.T) {
	b := binding()
	r := cancelledReceipt(b)
	first := r.Write.Turns[0]
	second := first
	first.Binding.OperationID, first.Binding.TurnID = "a", "a"
	first.Snapshot.Identity.OperationID, first.Snapshot.Identity.TurnID = "a", "a"
	second.Binding.OperationID, second.Binding.TurnID = "z", "z"
	second.Snapshot.Identity.OperationID, second.Snapshot.Identity.TurnID = "z", "z"
	second.AcknowledgedRevision = 6
	r.Write.PreviousRevision, r.Write.Revision = 6, 7
	r.Write.Turns = []journal.RetirementTurn{first, second}
	for _, name := range []string{"valid", "unordered", "duplicate-operation", "duplicate-logical-turn", "duplicate-ACK", "unsafe-second", "short-history"} {
		t.Run(name, func(t *testing.T) {
			bad := r
			bad.Write = journal.CopyRetirement(r.Write)
			switch name {
			case "unordered":
				bad.Write.Turns[0], bad.Write.Turns[1] = bad.Write.Turns[1], bad.Write.Turns[0]
			case "duplicate-operation":
				bad.Write.Turns[1].Binding.OperationID = "a"
				bad.Write.Turns[1].Snapshot.Identity.OperationID = "a"
			case "duplicate-logical-turn":
				bad.Write.Turns[1].Binding.TurnID = "a"
				bad.Write.Turns[1].Snapshot.Identity.TurnID = "a"
			case "duplicate-ACK":
				bad.Write.Turns[1].AcknowledgedRevision = 3
			case "unsafe-second":
				bad.Write.Turns[1].Snapshot.SendIntent = true
			case "short-history":
				bad.Write.PreviousRevision, bad.Write.Revision = 5, 6
				bad.Write.Turns[1].AcknowledgedRevision = 5
			}
			m := &memoryStore{}
			s, _ := New(m)
			p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: bad})
			if name == "valid" {
				if err != nil || p == nil || m.calls != 1 {
					t.Fatal("complete ordered turns refused", err)
				}
			} else if err == nil || p != nil || m.calls != 0 {
				t.Fatal("unsafe registry admitted", err)
			}
		})
	}
}

func TestNeverDispatchedRegistryCannotExceedLiveQueueCapacity(t *testing.T) {
	b := binding()
	r := cancelledReceipt(b)
	first := r.Write.Turns[0]
	r.Write.Turns = make([]journal.RetirementTurn, turn.MaxRequests+1)
	for n := range r.Write.Turns {
		actual := first
		id := fmt.Sprintf("operation-%04d", n)
		actual.Binding.OperationID, actual.Binding.TurnID = id, id
		actual.Snapshot.Identity.OperationID, actual.Snapshot.Identity.TurnID = id, id
		actual.AcknowledgedRevision = 3 * (uint64(n) + 1)
		r.Write.Turns[n] = actual
	}
	r.Write.PreviousRevision = 3 * uint64(len(r.Write.Turns))
	r.Write.Revision = r.Write.PreviousRevision + 1
	m := &memoryStore{}
	s, _ := New(m)
	if p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: r}); p != nil || !errors.Is(err, Nonempty) || m.calls != 0 {
		t.Fatal("impossible live registry admitted", err)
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
				if err := ValidateRecord(bad); err != nil {
					t.Fatal("fixture must otherwise be admissible", err)
				}
				if err := ValidateTransition(m.head.Record, d, bad); !errors.Is(err, Refused) {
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
func TestActualLiveRetireCopiesBeforePersistence(t *testing.T) {
	b := binding()
	g := &trackingGate{}
	actual, err := lifecycle.New(context.Background(), journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, lifecycle.Dependencies{Gate: g, Journal: liveJournal{root: b.ChatRoot}})
	if err != nil {
		t.Fatal(err)
	}
	proof, err := retired(actual, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := &memoryStore{inside: &g.inside}
	s, _ := New(m)
	if _, err = captured(s, context.Background(), b, "handoff", proof); err != nil {
		t.Fatal(err)
	}
	if m.head.Record.Receipt.Write.Turns == nil || len(m.head.Record.Receipt.Write.Turns) != 0 {
		t.Fatal("lost actual explicit empty registry")
	}
}

func (m *memoryStore) Guard() domainowner.Gate { return &m.guard }
func Digest(r handoff.Record) ([32]byte, error) {
	if err := ValidateRecord(r); err != nil {
		return [32]byte{}, err
	}
	raw, e := json.Marshal(r)
	return sha256.Sum256(raw), e
}

func (m *memoryStore) Digest(r handoff.Record) ([32]byte, error) { return Digest(r) }
func TestSuccessorRequiresExactNewHostAndRoots(t *testing.T) {
	for _, name := range []string{"missing-binding", "old-host", "old-child", "cross-parent", "cross-chat", "cross-generation"} {
		t.Run(name, func(t *testing.T) {
			s, m, p := terminated(t)
			c := consumption()
			switch name {
			case "missing-binding":
				c.NextBinding = handoff.Binding{}
			case "old-host":
				c.NextBinding.HostLifetimeID = p.Binding.HostLifetimeID
			case "old-child":
				c.NextBinding.ChildLaunchID = p.Binding.ChildLaunchID
			case "cross-parent":
				c.NextBinding.ParentRoot.Inode++
			case "cross-chat":
				c.NextBinding.ChatRoot.Inode++
			case "cross-generation":
				c.NextBinding.BackendGeneration = "other"
			}
			if proof, err := consumeOnce(s, context.Background(), p, c); err == nil || proof != nil || m.calls != 3 {
				t.Fatal("crossed next binding admitted", err)
			}
		})
	}
}

// These direct owning checks are mutation-sensitive: removing the origin or ACK
// requirement alone makes its corresponding regression fail.
func TestClosedRecordRequiresOriginAndACK(t *testing.T) {
	_, m, _ := prepared(t)
	r := handoff.CopyRecord(*m.head.Record)
	r.Stage = handoff.Acknowledged
	r.ACK = &handoff.ACK{Publication: r.Publication}
	if err := ValidateRecord(r); err != nil {
		t.Fatal(err)
	}
	t.Run("origin", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.Origin = ""
		if err := ValidateRecord(bad); err == nil {
			t.Fatal("missing origin accepted")
		}
	})
	t.Run("ACK", func(t *testing.T) {
		bad := handoff.CopyRecord(r)
		bad.ACK = nil
		if err := ValidateRecord(bad); err == nil {
			t.Fatal("missing initiating host ACK accepted")
		}
	})
}

func (m *memoryStore) Fence(context.Context) error { m.fenced = true; return nil }

func TestPersistedTerminalCannotReplaceIndependentHostDrainWitness(t *testing.T) {
	_, disk, publication := terminated(t)
	// Recorder bytes survive, but its result was lost before trusted host drain.
	// A fresh service sees valid-looking terminal without any UNKNOWN marker.
	fresh, err := New(disk)
	if err != nil {
		t.Fatal(err)
	}
	attempt := consumption()
	attempt.PreviousHostDrainConfirmed = false
	if proof, err := consumeOnce(fresh, context.Background(), publication, attempt); !errors.Is(err, Refused) || proof != nil {
		t.Fatal("unknown host completion minted successor", err)
	}
	if disk.calls != 3 {
		t.Fatal("unknown host completion appended")
	}
}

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

func TestCrossBuildEmptyChainKeepsBuildsAndOneShotProof(t *testing.T) {
	ctx := context.Background()
	m := &memoryStore{}
	s, _ := New(m)
	b := binding()
	for cycle := 1; cycle <= 2; cycle++ {
		original := receipt(b)
		p := terminateReceipt(t, s, b, fmt.Sprintf("handoff-%d", cycle), original)
		c := consumption()
		c.NextBinding = b
		c.NextBinding.BuildID = fmt.Sprintf("build-%d", cycle+1)
		c.NextBinding.BackendGeneration = fmt.Sprintf("generation-%d", cycle+1)
		c.NextBinding.HostLifetimeID = fmt.Sprintf("host-%d", cycle+1)
		c.NextBinding.ChildLaunchID = fmt.Sprintf("child-%d", cycle+1)
		c.Next.BackendGeneration, c.AttemptID = c.NextBinding.BackendGeneration, fmt.Sprintf("attempt-%d", cycle+1)
		successor, err := consumeOnce(s, ctx, p, c)
		if err != nil || successor == nil || successor.Scope != c.Next {
			t.Fatal("empty cross-build successor refused", err)
		}
		if !m.head.EmptyRetirementChain || m.head.Record.Publication != p || m.head.Record.Consumption.NextBinding != c.NextBinding || m.head.Record.Version != 1 {
			t.Fatal("cross-build consumption changed provenance or format")
		}
		if err := successor.Proof.WithRetirement(ctx, func(got *journal.RetirementReceipt) error {
			if !journal.SameRetirement(got.Write, original.Write) || got.PublicationDigest != original.PublicationDigest {
				t.Fatal("successor rewrote original receipt")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := successor.Proof.WithRetirement(ctx, func(*journal.RetirementReceipt) error { t.Fatal("replayed proof"); return nil }); err != Refused {
			t.Fatal("cross-build proof replay", err)
		}
		calls := m.calls
		fresh, _ := New(m)
		if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != Refused || m.calls != calls {
			t.Fatal("cross-build consumption replay", err)
		}
		b, s = c.NextBinding, fresh
	}
}

func TestCrossBuildConsumeRefusesNonemptyCurrentOrAncestorBeforePublication(t *testing.T) {
	for _, kind := range []string{"cancelled", "completed", "cancelled-ancestor", "completed-ancestor", "missing-prefix"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			m := &memoryStore{}
			s, _ := New(m)
			b := binding()
			value := cancelledReceipt(b)
			if strings.HasPrefix(kind, "completed") {
				value = completedReceipt(b)
			} else if kind == "missing-prefix" {
				value = receipt(b)
			}
			p := terminateReceipt(t, s, b, "handoff-1", value)
			c := consumption()
			if strings.HasSuffix(kind, "ancestor") {
				if _, err := consumeOnce(s, ctx, p, c); err != nil {
					t.Fatal("same-build nonempty consumption refused", err)
				}
				b = c.NextBinding
				p = terminateReceipt(t, s, b, "handoff-2", receipt(b))
				c.Next.BackendGeneration, c.NextBinding.BackendGeneration = "generation-3", "generation-3"
				c.NextBinding.HostLifetimeID, c.NextBinding.ChildLaunchID, c.AttemptID = "host-3", "child-3", "attempt-3"
			}
			if kind == "missing-prefix" {
				m.head.EmptyRetirementChain = false
			}
			c.NextBinding.BuildID = "new-build"
			before, calls := m.head.Digest, m.calls
			fresh, _ := New(m)
			if got, err := consumeOnce(fresh, ctx, p, c); got != nil || err != Refused || m.calls != calls || m.fenced || m.head.Digest != before {
				t.Fatal("incompatible prefix published or became unknown", err)
			}
		})
	}
}

func TestCrossBuildConsumeUnknownNeverAdmitsAnotherBuild(t *testing.T) {
	for _, fault := range []string{"error", "nil", "digest", "record", "crossed-digest", "prefix", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			s, m, p := terminated(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			c := consumption()
			c.NextBinding.BuildID = "new-build"
			m.fault = fault
			if got, err := consumeOnce(s, ctx, p, c); got != nil || err != Unknown {
				t.Fatal("unknown cross-build consumption minted proof", err)
			}
			calls := m.calls
			m.fault = ""
			fresh, _ := New(m)
			c.NextBinding.BuildID = "another-build"
			if got, err := consumeOnce(fresh, context.Background(), p, c); got != nil || err != Unknown || m.calls != calls || !m.fenced {
				t.Fatal("new build erased uncertainty", err)
			}
		})
	}
}

func TestOpenerReturnsNewsOwnerOrError(t *testing.T) {
	if owner, err := (Opener{}).Open(nil); err != Invalid || owner != nil {
		t.Fatalf("Open(nil) = %v, %v", owner, err)
	}
}

// ObserveTerminal publishes nothing by itself: the head stays Acknowledged
// until the caller finalizes. A lost or cancelled preparation is unknown and
// fences; a finalized step is consumable.
func TestTerminalStaysProvisionalUntilFinalized(t *testing.T) {
	ctx := context.Background()
	s, m, p, d := acknowledged(t)
	step, err := observed(s, ctx, terminal(p, d))
	if err != nil || step == nil || m.head.Record.Stage != handoff.Acknowledged || m.finalized != 0 || m.fenced {
		t.Fatal("the terminal was completed by its observation", err)
	}
	head, err := step.Finalize(ctx)
	if err != nil || head.Record.Stage != handoff.Terminated || head.Digest != m.head.Digest || m.finalized != 1 {
		t.Fatal("the finalized terminal was not published", err)
	}
	if _, err := consumeOnce(s, ctx, p, consumption()); err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"prepare-error", "prepare-nil", "prepare-cancel"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			s, m, p, d := acknowledged(t)
			m.fault = fault
			step, err := observed(s, ctx, terminal(p, d))
			if step != nil || err != Unknown || !m.fenced || m.head.Record.Stage != handoff.Acknowledged {
				t.Fatal("a lost preparation was not unknown and fenced", err)
			}
		})
	}
}

// Abandoning fences the store and leaves the owner unknown; nothing completes
// the step afterwards.
func TestAbandonedTerminalIsNeverCompleted(t *testing.T) {
	ctx := context.Background()
	s, m, p, d := acknowledged(t)
	step, err := observed(s, ctx, terminal(p, d))
	if err != nil {
		t.Fatal(err)
	}
	if err := step.Abandon(ctx); err != nil || !m.fenced {
		t.Fatal("abandonment did not reach the store", err)
	}
	if head, err := step.Finalize(ctx); head != nil || err != Unknown || m.finalized != 0 {
		t.Fatal("an abandoned terminal was completed", err)
	}
	if _, err := consumeOnce(s, ctx, p, consumption()); err != Unknown {
		t.Fatal("an abandoned terminal did not leave the owner unknown", err)
	}
}

// A completion whose context ends, before or during the store's work, is
// UNKNOWN and fences, never a cancellation the caller could read as no effect.
func TestCancelledTerminalCompletionIsUnknown(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx = context.WithValue(ctx, cancelKey{}, context.CancelFunc(cancel))
			s, m, p, d := acknowledged(t)
			step, err := observed(s, ctx, terminal(p, d))
			if err != nil {
				t.Fatal(err)
			}
			if when == "before" {
				cancel()
			} else {
				m.fault = "cancel"
			}
			if head, err := step.Finalize(ctx); head != nil || err != Unknown || !m.fenced {
				t.Fatal("a cancelled completion was not unknown and fenced", err, m.fenced)
			}
		})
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

func createOn(s *lifecycle.Service, ctx context.Context, input capability.ConversationInput) (*lifecycle.Conversation, error) {
	r, err := s.CreateConversation(ctx, lifecycle.CreateConversationCommand{Input: input})
	if r == nil {
		return nil, err
	}
	return r.Conversation, err
}

func followOn(s *lifecycle.Service, ctx context.Context, previous *lifecycle.Conversation, input capability.ConversationInput) (*lifecycle.Conversation, error) {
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

func observed(s *Service, ctx context.Context, terminal handoff.Terminal) (repo.HandoffPreparation, error) {
	out, err := s.ObserveTerminal(ctx, ObserveTerminalCommand{Terminal: terminal})
	if (out == nil) == (err == nil) {
		panic("observation result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out.Preparation, nil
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

// filledRecord gives every leaf of a record its own non-zero value, in one
// fixed order, so two of them are equal and share nothing.
func filledRecord() handoff.Record {
	var r handoff.Record
	n := 0
	var fill func(reflect.Value)
	fill = func(v reflect.Value) {
		n++
		switch v.Kind() {
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 2, 2))
			fill(v.Index(0))
			fill(v.Index(1))
		case reflect.Array:
			for i := range v.Len() {
				fill(v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				fill(v.Field(i))
			}
		case reflect.String:
			v.SetString(fmt.Sprintf("value-%d", n))
		case reflect.Int:
			v.SetInt(int64(n))
		case reflect.Uint8, reflect.Uint32, reflect.Uint64:
			v.SetUint(uint64(n % 200))
		case reflect.Bool:
			v.SetBool(true)
		default:
			panic(v.Kind())
		}
	}
	fill(reflect.ValueOf(&r).Elem())
	return r
}

// changes lists every single change of one record: each leaf altered, each
// optional part removed and each list shortened.
func changes(v reflect.Value, path string, out *[]func(), names *[]string) {
	add := func(name string, f func()) { *names, *out = append(*names, name), append(*out, f) }
	switch v.Kind() {
	case reflect.Pointer:
		add(path+" removed", func() { v.SetZero() })
		changes(v.Elem(), path, out, names)
	case reflect.Slice:
		add(path+" shortened", func() { v.Set(v.Slice(0, v.Len()-1)) })
		add(path+" removed", func() { v.SetZero() })
		for i := range v.Len() {
			changes(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out, names)
		}
	case reflect.Array:
		for i := range v.Len() {
			changes(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out, names)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			changes(v.Field(i), path+"."+v.Type().Field(i).Name, out, names)
		}
	case reflect.String:
		add(path, func() { v.SetString(v.String() + "x") })
	case reflect.Int:
		add(path, func() { v.SetInt(v.Int() + 1) })
	case reflect.Uint8, reflect.Uint32, reflect.Uint64:
		add(path, func() { v.SetUint(v.Uint() ^ 1) })
	case reflect.Bool:
		add(path, func() { v.SetBool(!v.Bool()) })
	default:
		panic(v.Kind())
	}
}

// A published reply is accepted only as the whole admitted record.
func TestSameRecordComparesEveryValue(t *testing.T) {
	a := filledRecord()
	if !sameRecord(a, filledRecord()) || !sameRecord(handoff.Record{}, handoff.Record{}) {
		t.Fatal("equal records differ")
	}
	count := 0
	for n := 0; ; n++ {
		b := filledRecord()
		var apply []func()
		var names []string
		changes(reflect.ValueOf(&b).Elem(), "Record", &apply, &names)
		if n == len(apply) {
			count = n
			break
		}
		apply[n]()
		if sameRecord(a, b) || sameRecord(b, a) {
			t.Errorf("%s: not compared", names[n])
		}
	}
	if count < 100 {
		t.Fatal("too few changes", count)
	}
	listed, empty := handoff.Record{}, handoff.Record{}
	empty.Receipt.Write.Turns = []journal.RetirementTurn{}
	if sameRecord(listed, empty) || !sameRecord(empty, empty) {
		t.Fatal("an absent turn list equals an empty one")
	}
}
