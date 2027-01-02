package handoff

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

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
			if p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: r}); p != nil || !errors.Is(err, domain.ErrHandoffNonempty) || m.calls != 0 {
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

func TestCaptureRejectsMissingOriginAndNonempty(t *testing.T) {
	for _, name := range []string{"nil-origin", "nil-turns", "nonempty-turns", "zero-digest", "scope", "root", "revision", "prior-history"} {
		t.Run(name, func(t *testing.T) {
			m := &memoryStore{}
			s, _ := New(m)
			b := binding()
			r := receipt(b)
			var o repoport.CleanRetirement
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

func TestNextCaptureRequiresConsumedGeneration(t *testing.T) {
	s, m, p := terminated(t)
	if _, err := consumeOnce(s, context.Background(), p, consumption()); err != nil {
		t.Fatal(err)
	}
	b := binding()
	b.HostLifetimeID = "host-2"
	b.ChildLaunchID = "child-2"
	if _, err := captured(s, context.Background(), b, "handoff-2", &fixtureOrigin{receipt: receipt(b)}); err != domain.ErrHandoffRefused {
		t.Fatal("old generation origin", err)
	}
	b.BackendGeneration = "generation-2"
	if _, err := captured(s, context.Background(), b, "handoff-2", &fixtureOrigin{receipt: receipt(b)}); err != nil || m.head.Record.Stage != handoff.Captured {
		t.Fatal("matching actual successor refused", err)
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
	if p, err := captured(s, context.Background(), b, "handoff", &fixtureOrigin{receipt: r}); p != nil || !errors.Is(err, domain.ErrHandoffNonempty) || m.calls != 0 {
		t.Fatal("impossible live registry admitted", err)
	}
}

func TestActualLiveRetireCopiesBeforePersistence(t *testing.T) {
	b := binding()
	g := &trackingGate{}
	actual, err := lifecyclecap.New(context.Background(), journal.Scope{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
	}, lifecyclecap.Deps{
		Gate:             g,
		Journal:          liveJournal{root: b.ChatRoot},
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
	})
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

// Constructed hostile-record fixtures do not establish live origin, storage,
// actual browser cleanup, process terminal or host-drain evidence.
func completedReceipt(b handoff.Binding) journal.RetirementReceipt {
	r := cancelledReceipt(b)
	a := &r.Write.Turns[0]
	slot := turn.Reservation{
		Identity:          a.Snapshot.Identity,
		Ordinal:           1,
		Generation:        1,
		BackendGeneration: b.BackendGeneration,
	}
	physical := turn.Binding{
		Reservation: slot,
		Document: turn.Document{
			ProviderState:      turn.ProviderBound,
			ViewID:             "view",
			ViewGeneration:     1,
			DocumentGeneration: 1,
			ConversationID:     "provider-conversation",
		},
	}
	a.Snapshot = turn.Snapshot{
		Identity:     slot.Identity,
		Phase:        turn.Delivered,
		Reserved:     true,
		Reservation:  slot,
		Bound:        true,
		Binding:      physical,
		SendIntent:   true,
		Accepted:     true,
		DeltaCount:   1,
		LastSequence: 2,
		HasResult:    true,
		Result: turn.Result{
			ID:      a.Binding.OperationID,
			Outcome: turn.Completed,
			Code:    "PROVIDER_COMPLETED",
		},
		DeliveryAcknowledged: true,
		LifecycleSettled:     true,
	}
	a.AcknowledgedRevision, a.SettledRevision, a.ReleasedRevision = 10, 11, 12
	a.Quiescence = turn.QuiescenceEvidence{
		Binding:   physical,
		ResultID:  a.Binding.OperationID,
		Sequence:  4,
		Confirmed: true,
	}
	a.ResultPublication = journal.ResultPublication{
		Version: 1,
		Root:    b.ChatRoot,
		StorageRoot: journal.Root{
			Device:   b.ChatRoot.Device,
			Inode:    b.ChatRoot.Inode + 1,
			OwnerUID: b.ChatRoot.OwnerUID,
		},
		Digest:       [32]byte{5},
		EncodedBytes: 1024,
	}
	r.Write.PreviousRevision, r.Write.Revision = 12, 13
	return r
}

func TestCompletedHandoffRequiresEveryDurableDeliveryBoundary(t *testing.T) {
	b := binding()
	for name, mutate := range map[string]func(*journal.RetirementTurn){
		"valid":                       func(*journal.RetirementTurn) {},
		"missing-reference":           func(r *journal.RetirementTurn) { r.ResultPublication = journal.ResultPublication{} },
		"crossed-root":                func(r *journal.RetirementTurn) { r.ResultPublication.Root.Inode++ },
		"missing-digest":              func(r *journal.RetirementTurn) { r.ResultPublication.Digest = [32]byte{} },
		"missing-storage":             func(r *journal.RetirementTurn) { r.ResultPublication.StorageRoot = journal.Root{} },
		"wrong-backend":               func(r *journal.RetirementTurn) { r.Binding.BackendGeneration = "other" },
		"missing-epoch":               func(r *journal.RetirementTurn) { r.Binding.TaskEpoch = 0 },
		"no-send":                     func(r *journal.RetirementTurn) { r.Snapshot.SendIntent = false },
		"no-accept":                   func(r *journal.RetirementTurn) { r.Snapshot.Accepted = false },
		"no-delta":                    func(r *journal.RetirementTurn) { r.Snapshot.DeltaCount = 0 },
		"unknown":                     func(r *journal.RetirementTurn) { r.Snapshot.Result.Outcome = turn.UnknownOutcome },
		"refused":                     func(r *journal.RetirementTurn) { r.Snapshot.Result.Outcome = turn.Refused },
		"wrong-result":                func(r *journal.RetirementTurn) { r.Snapshot.Result.ID = "other" },
		"wrong-code":                  func(r *journal.RetirementTurn) { r.Snapshot.Result.Code = "COMPLETED" },
		"not-delivered":               func(r *journal.RetirementTurn) { r.Snapshot.Phase = turn.ResultReady },
		"no-ack":                      func(r *journal.RetirementTurn) { r.Snapshot.DeliveryAcknowledged = false },
		"no-settlement":               func(r *journal.RetirementTurn) { r.Snapshot.LifecycleSettled = false },
		"no-cleanup":                  func(r *journal.RetirementTurn) { r.Quiescence.Confirmed = false },
		"stale-cleanup":               func(r *journal.RetirementTurn) { r.Quiescence.Sequence = r.Snapshot.LastSequence },
		"crossed-cleanup":             func(r *journal.RetirementTurn) { r.Quiescence.Binding.Document.DocumentGeneration++ },
		"home":                        func(r *journal.RetirementTurn) { r.Snapshot.Binding.Document.ProviderState = turn.ProviderHome },
		"legacy-unqualified-document": func(r *journal.RetirementTurn) { r.Snapshot.Binding.Document.ProviderState = "" },
		"crossed-reservation":         func(r *journal.RetirementTurn) { r.Snapshot.Reservation.Ordinal = turn.Slots },
		"outstanding-tool":            func(r *journal.RetirementTurn) { r.Snapshot.OutstandingCallID = "call" },
		"missing-ack-revision":        func(r *journal.RetirementTurn) { r.AcknowledgedRevision = 0 },
		"crossed-ack-revision":        func(r *journal.RetirementTurn) { r.AcknowledgedRevision = r.SettledRevision },
		"release-before-ack":          func(r *journal.RetirementTurn) { r.ReleasedRevision = r.AcknowledgedRevision },
		"release-before-cleanup":      func(r *journal.RetirementTurn) { r.ReleasedRevision = r.SettledRevision },
		"release-after-retirement":    func(r *journal.RetirementTurn) { r.ReleasedRevision++ },
		"stale-disposal":              func(r *journal.RetirementTurn) { r.Disposal.ResultID = "result" },
	} {
		t.Run(name, func(t *testing.T) {
			r := completedReceipt(b)
			mutate(&r.Write.Turns[0])
			store := &memoryStore{}
			service, _ := New(store)
			p, err := captured(service, context.Background(), b, "handoff", &fixtureOrigin{receipt: r})
			if name == "valid" {
				if err != nil || p == nil || store.calls != 1 {
					t.Fatal("known complete receipt refused", err)
				}
			} else if err == nil || p != nil || store.calls != 0 {
				t.Fatal("unsafe receipt published", err)
			}
		})
	}
}

func TestCompletedAndNeverDispatchedRegistryKeepsDistinctCleanupRevisions(t *testing.T) {
	b := binding()
	r := completedReceipt(b)
	cancelled := cancelledReceipt(b).Write.Turns[0]
	cancelled.Binding.OperationID, cancelled.Binding.TurnID = "z-cancelled", "cancelled-turn"
	cancelled.Snapshot.Identity.OperationID, cancelled.Snapshot.Identity.TurnID = cancelled.Binding.OperationID, cancelled.Binding.TurnID
	cancelled.AcknowledgedRevision = 15
	r.Write.Turns = append(r.Write.Turns, cancelled)
	r.Write.PreviousRevision, r.Write.Revision = 15, 16
	for _, overlap := range []bool{false, true} {
		copy := r
		copy.Write = journal.CopyRetirement(r.Write)
		if overlap {
			copy.Write.Turns[1].AcknowledgedRevision = copy.Write.Turns[0].SettledRevision
		}
		store := &memoryStore{}
		service, _ := New(store)
		p, err := captured(service, context.Background(), b, "handoff", &fixtureOrigin{receipt: copy})
		if !overlap {
			if p == nil || err != nil {
				t.Fatal("mixed clean registry refused", err)
			}
		} else if p != nil || err == nil || store.calls != 0 {
			t.Fatal("overlapping cleanup revisions accepted")
		}
	}
}

func TestCompletedHandoffUsesActualOneBasedWorkerOrdinals(t *testing.T) {
	for _, ordinal := range []uint8{0, 1, turn.Slots, turn.Slots + 1} {
		r := completedReceipt(binding())
		a := &r.Write.Turns[0]
		a.Snapshot.Reservation.Ordinal = ordinal
		a.Snapshot.Binding.Reservation.Ordinal = ordinal
		a.Quiescence.Binding.Reservation.Ordinal = ordinal
		store := &memoryStore{}
		service, _ := New(store)
		p, err := captured(service, context.Background(), binding(), "handoff", &fixtureOrigin{receipt: r})
		valid := ordinal >= 1 && ordinal <= turn.Slots
		if valid && (err != nil || p == nil || store.calls != 1) {
			t.Errorf("real worker %d refused: %v", ordinal, err)
		}
		if !valid && (err == nil || p != nil || store.calls != 0) {
			t.Errorf("invalid worker %d accepted", ordinal)
		}
	}
}

// Real lifecycle and handoff owners with CPU browser, storage, terminal and
// host-drain fixtures. This is not native/provider/restart qualification.
type completedBrowser struct {
	sends int
}

func (*completedBrowser) Prepare(r browser.PrepareCommand) (*clientport.PrepareResult, error) {
	b := turn.Binding{
		Reservation: r.Lease,
		Document: turn.Document{
			ProviderState:      turn.ProviderHome,
			ViewID:             "view",
			ViewGeneration:     r.Lease.Generation,
			DocumentGeneration: r.Lease.Generation,
		},
	}
	saved := r.Target.Mode == conversation.OwnedSaved
	if saved {
		b.Document.ProviderState, b.Document.ConversationID = turn.ProviderBound, r.Target.ConversationID
	}
	return &clientport.PrepareResult{
		Binding:   b,
		Readiness: clientport.Ready,
		Saved:     saved,
	}, nil
}

func (*completedBrowser) VerifySend(r browser.VerifySendCommand) (*browser.SendVerification, error) {
	return &browser.SendVerification{
		Binding:            r.Binding,
		Pinned:             r.Requested,
		Required:           r.Required,
		PreviousUserTurnID: r.PreviousUserTurnID,
		PreviousReplyID:    r.PreviousReplyID,
		IntentDigest:       r.IntentDigest,
		EvidenceID:         "verify-" + r.Binding.Reservation.Identity.OperationID,
		Observed: selection.Facts{
			Model: selection.ControlFact{
				Value:   r.Requested.ModelID,
				Literal: "Model",
				Source:  selection.FactPublicControl,
			},
			ObservedAtMillis: 1,
		},
	}, nil
}

func (b *completedBrowser) Send(r browser.SendCommand) (*clientport.SendResult, error) {
	b.sends++
	return &clientport.SendResult{
		Binding:        r.Binding,
		VerificationID: r.Verification.EvidenceID,
		Status:         clientport.Submitted,
	}, nil
}

func (*completedBrowser) Observe(r browser.ObserveCommand) (*browser.ObserveResponse, error) {
	e := browser.Observation{
		Binding:    r.Binding,
		Sequence:   r.AfterSequence + 1,
		UserTurnID: "user-" + r.Binding.Reservation.Identity.OperationID,
	}
	switch r.AfterSequence {
	case 0:
		e.Kind = browser.Accepted
		if r.Binding.Document.ProviderState == turn.ProviderHome {
			e.ProviderConversationID = "provider-conversation"
		}
	case 1:
		e.Kind, e.ReplyID, e.SegmentID, e.Text = browser.AnswerDelta, "reply-"+r.Binding.Reservation.Identity.OperationID, "segment", "retained answer"
	case 2:
		e.Kind, e.ReplyID = browser.Completed, "reply-"+r.Binding.Reservation.Identity.OperationID
	case 3:
		e.Kind, e.ReplyID = browser.Quiescent, "reply-"+r.Binding.Reservation.Identity.OperationID
	default:
		return &browser.ObserveResponse{}, nil
	}
	return &browser.ObserveResponse{Events: []browser.Observation{e}}, nil
}

type completedResults struct {
	root         journal.Root
	records      map[string]repoport.RetainResultParams
	publications map[string]journal.ResultPublication
	reads        int
}

func (s *completedResults) RetainResult(_ context.Context, r repoport.RetainResultParams) (*repoport.RetainReceipt, error) {
	key := r.Binding.OperationID
	p := journal.ResultPublication{
		Version: 1,
		Root:    s.root,
		StorageRoot: journal.Root{
			Device:   s.root.Device,
			Inode:    s.root.Inode + 1,
			OwnerUID: s.root.OwnerUID,
		},
		Digest:       [32]byte{byte(len(s.records) + 1)},
		EncodedBytes: 1024,
	}
	r.Payload = append([]byte(nil), r.Payload...)
	s.records[key], s.publications[key] = r, p
	return &repoport.RetainReceipt{
		Binding:      r.Binding,
		Result:       r.Result,
		Bytes:        len(r.Payload),
		Conversation: r.Conversation,
		Publication:  p,
	}, nil
}

func (s *completedResults) ReadResult(_ context.Context, r repoport.ReadResultParams) (*repoport.RetainResultParams, error) {
	s.reads++
	v, ok := s.records[r.Binding.OperationID]
	if !ok || v.Binding != r.Binding || v.Result != r.Result || s.publications[r.Binding.OperationID] != r.Publication {
		return nil, domain.ErrHandoffRefused
	}
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}

func (*completedResults) FenceResults(context.Context) error { panic("unexpected uncertainty") }

func TestActualTwoTurnRetirementCarriesDurableResultsThroughHandoff(t *testing.T) {
	ctx := context.Background()
	bound := binding()
	j := &withdrawalJournal{liveJournal: liveJournal{root: bound.ChatRoot}}
	b := &completedBrowser{}
	results := &completedResults{
		root:         bound.ChatRoot,
		records:      make(map[string]repoport.RetainResultParams),
		publications: make(map[string]journal.ResultPublication),
	}
	s, err := lifecyclecap.New(ctx, receipt(bound).Write.Scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          b,
		Results:          results,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	i := conversation.Input{
		Binding: cancelledReceipt(bound).Write.Turns[0].Binding,
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "account",
			ModelID:   "model",
			Effort:    "low",
		},
		Required: selection.RequiredControls{Model: true},
		Prompt:   "synthetic handoff prompt",
	}
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if _, err := prepareOn(s, ctx, 100); err != nil {
			t.Fatal(err)
		}
		if err := c.Send(ctx, 100); err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 3; k++ {
			if err := c.Observe(ctx, 100); err != nil {
				t.Fatal(err)
			}
		}
		r, err := c.Result(ctx)
		if err != nil || !r.Complete {
			t.Fatal("missing completed result", err)
		}
		if err := acknowledgeOn(ctx, c, r.ResultID); err != nil {
			t.Fatal(err)
		}
		if err := c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			i.Binding.OperationID, i.Binding.TurnID = "operation-2", "turn-2"
			i.Binding.TurnGeneration++
			c, err = followOn(s, ctx, c, i)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	origin, err := retired(s, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b.sends != 2 || results.reads != 2 {
		t.Fatal("retirement lost result or repeated provider work")
	}
	store := &memoryStore{}
	service, _ := New(store)
	p, err := captured(service, ctx, bound, "handoff", origin)
	if err != nil {
		t.Fatal(err)
	}
	want := journal.CopyRetirement(store.head.Record.Receipt.Write)
	if len(want.Turns) != 2 {
		t.Fatal("incomplete retired registry")
	}
	for _, v := range want.Turns {
		if v.ResultPublication != results.publications[v.Binding.OperationID] || j.writes[v.AcknowledgedRevision-1].Entry.Kind != "acknowledge" || j.writes[v.SettledRevision-1].Entry.Kind != "settle" || j.writes[v.ReleasedRevision-1].Entry.Kind != "release" {
			t.Fatal("original publication or cleanup revision lost")
		}
	}
	ack, err := acked(service, ctx, handoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	if err := observe(ctx, service, terminal(*p, ack)); err != nil {
		t.Fatal(err)
	}
	next, err := consumeOnce(service, ctx, *p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	if err := next.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		if !journal.SameRetirement(r.Write, want) {
			t.Fatal("consumed proof changed results")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b.sends != 2 || len(results.records) != 2 {
		t.Fatal("handoff executed replacement work")
	}
}

func TestActualWithdrawReadIntentRetireAndHandoff(t *testing.T) {
	for _, name := range []string{"read", "multiple", "queued-cancel"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			g := &trackingGate{}
			j := &withdrawalJournal{liveJournal: liveJournal{root: b.ChatRoot}}
			deps := lifecyclecap.Deps{
				Gate:             g,
				Journal:          j,
				ResultBytesLimit: lifecyclecap.OutputBytesLimit,
			}
			if name == "queued-cancel" {
				deps.Browser, deps.Results = &completedBrowser{}, &completedResults{}
				deps.Codec = lifecyclerepo.Codec{}
			}
			actual, err := lifecyclecap.New(ctx, receipt(b).Write.Scope, deps)
			if err != nil {
				t.Fatal(err)
			}
			fixed := cancelledReceipt(b).Write.Turns[0].Binding
			ids := []string{"operation"}
			if name == "multiple" {
				ids = []string{"operation-z", "operation-a"}
			}
			var handles []capabilityport.BoundTurn
			for _, id := range ids {
				fixed.OperationID, fixed.TurnID = id, id
				if name == "queued-cancel" {
					i := conversation.Input{
						Binding: fixed,
						Selection: selection.Selection{
							Provider:  "farol",
							Alias:     "chatgpt",
							AccountID: "account",
							ModelID:   "model",
							Effort:    "low",
						},
						Required: selection.RequiredControls{Model: true},
						Prompt:   "fixture",
					}
					c, err := createOn(actual, ctx, i)
					if err != nil {
						t.Fatal(err)
					}
					// An exact repeat of the admission answers the turn's handle.
					target := conversation.Target{
						Mode:       conversation.NewSaved,
						Required:   i.Required,
						Selection:  i.Selection,
						Resolution: i.Resolution,
					}
					intended, err := lifecyclerepo.Codec{}.EncodeTurnIntent(repoport.EncodeTurnIntentParams{
						Binding: fixed,
						Target:  target,
						Prompt:  i.Prompt,
					})
					if err != nil || c == nil {
						t.Fatal(err)
					}
					digest := hexdigest.Of(intended)
					if err != nil {
						t.Fatal(err)
					}
					h, err := admitOn(actual, ctx, fixed, digest)
					if err != nil {
						t.Fatal(err)
					}
					handles = append(handles, h)
					continue
				}
				h, err := admitOn(actual, ctx, fixed, strings.Repeat("a", 64))
				if err != nil {
					t.Fatal(err)
				}
				if err := withdrawOn(actual, ctx, h); err != nil {
					t.Fatal(err)
				}
				handles = append(handles, h)
			}
			origin, err := retired(actual, ctx)
			if err != nil {
				t.Fatal(err)
			}
			if name == "queued-cancel" && (len(j.writes) != 4 || j.writes[1].Entry.Kind != "enqueue" || j.writes[2].Entry.Kind != "cancel") {
				t.Fatal("the queued turn was not cancelled before handoff")
			}
			for _, h := range handles {
				if err := h.WithCurrent(ctx, func(c *capabilityport.CurrentTurn) error {
					if c != nil {
						t.Fatal("closed read remained current")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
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
			if err := next.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
				if !journal.SameRetirement(r.Write, w) {
					t.Fatal("consumed proof lost original receipt")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := next.WithRetirement(ctx, func(*journal.RetirementReceipt) error { t.Fatal("proof replay callback"); return nil }); !errors.Is(err, domain.ErrHandoffRefused) {
				t.Fatal("proof replay", err)
			}
			if _, err := consumeOnce(s, ctx, *p, consumption()); !errors.Is(err, domain.ErrHandoffRefused) {
				t.Fatal("consumption replay", err)
			}
		})
	}
}

func TestActualUnknownWithdrawalCannotSupplyHandoffOrigin(t *testing.T) {
	for _, revision := range []uint64{2, 3} {
		t.Run(map[uint64]string{
			2: "cancel",
			3: "ACK",
		}[revision], func(t *testing.T) {
			ctx := context.Background()
			b := binding()
			j := &withdrawalJournal{
				liveJournal:  liveJournal{root: b.ChatRoot},
				failRevision: revision,
			}
			actual, err := lifecyclecap.New(ctx, receipt(b).Write.Scope, lifecyclecap.Deps{
				Gate:             &sync.Mutex{},
				Journal:          j,
				ResultBytesLimit: lifecyclecap.OutputBytesLimit,
			})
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
			if origin != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) {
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
