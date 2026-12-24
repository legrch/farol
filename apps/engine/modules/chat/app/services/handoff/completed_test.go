package handoff

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// Constructed hostile-record fixtures do not establish live origin, storage,
// actual browser cleanup, process terminal or host-drain evidence.
func completedReceipt(b domainhandoff.Binding) journal.RetirementReceipt {
	r := cancelledReceipt(b)
	a := &r.Write.Turns[0]
	slot := turn.Reservation{Identity: a.Snapshot.Identity, Ordinal: 1, Generation: 1, BackendGeneration: b.BackendGeneration}
	physical := turn.Binding{Reservation: slot, Document: turn.Document{ProviderState: turn.ProviderBound, ViewID: "view", ViewGeneration: 1, DocumentGeneration: 1, ConversationID: "provider-conversation"}}
	a.Snapshot = turn.Snapshot{Identity: slot.Identity, Phase: turn.Delivered, Reserved: true, Reservation: slot, Bound: true, Binding: physical, SendIntent: true, Accepted: true, DeltaCount: 1, LastSequence: 2, HasResult: true, Result: turn.Result{ID: a.Binding.OperationID, Outcome: turn.Completed, Code: "PROVIDER_COMPLETED"}, DeliveryAcknowledged: true, LifecycleSettled: true}
	a.AcknowledgedRevision, a.SettledRevision, a.ReleasedRevision = 10, 11, 12
	a.Quiescence = turn.QuiescenceEvidence{Binding: physical, ResultID: a.Binding.OperationID, Sequence: 4, Confirmed: true}
	a.ResultPublication = journal.ResultPublication{Version: 1, Root: b.ChatRoot, StorageRoot: journal.Root{Device: b.ChatRoot.Device, Inode: b.ChatRoot.Inode + 1, OwnerUID: b.ChatRoot.OwnerUID}, Digest: [32]byte{5}, EncodedBytes: 1024}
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
type completedBrowser struct{ sends int }

func (*completedBrowser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	b := browser.Binding{ProviderState: browser.ProviderHome, Lease: r.Lease, ViewID: "view", ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration}
	saved := r.Target.Mode == conversation.OwnedSaved
	if saved {
		b.ProviderState, b.ConversationID = browser.ProviderBound, r.Target.ConversationID
	}
	return &client.PrepareResponse{Binding: b, Readiness: client.Ready, Saved: saved}, nil
}

func (*completedBrowser) VerifySend(r browser.VerifySendRequest) (*browser.SendVerification, error) {
	return &browser.SendVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, EvidenceID: "verify-" + r.Binding.Lease.Identity.OperationID, Observed: selection.Facts{Model: selection.ControlFact{Value: r.Requested.ModelID, Literal: "Model", Source: selection.FactPublicControl}, ObservedAtMillis: 1}}, nil
}

func (b *completedBrowser) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.sends++
	return &client.SendResponse{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: client.Submitted}, nil
}

func (*completedBrowser) Observe(r browser.ObserveRequest) (*browser.ObserveResponse, error) {
	e := browser.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, UserTurnID: "user-" + r.Binding.Lease.Identity.OperationID}
	switch r.AfterSequence {
	case 0:
		e.Kind = browser.Accepted
		if r.Binding.ProviderState == browser.ProviderHome {
			e.ProviderConversationID = "provider-conversation"
		}
	case 1:
		e.Kind, e.ReplyID, e.SegmentID, e.Text = browser.AnswerDelta, "reply-"+r.Binding.Lease.Identity.OperationID, "segment", "retained answer"
	case 2:
		e.Kind, e.ReplyID = browser.Completed, "reply-"+r.Binding.Lease.Identity.OperationID
	case 3:
		e.Kind, e.ReplyID = browser.Quiescent, "reply-"+r.Binding.Lease.Identity.OperationID
	default:
		return &browser.ObserveResponse{}, nil
	}
	return &browser.ObserveResponse{Events: []browser.Observation{e}}, nil
}

func (*completedBrowser) Cancel(client.CancelRequest) (*client.CancelResponse, error) {
	panic("unexpected cancellation")
}

func (*completedBrowser) Dispose(client.DisposeRequest) (*client.DisposeResponse, error) {
	panic("unexpected disposal")
}

type completedResults struct {
	root         journal.Root
	records      map[string]store.RetainRequest
	publications map[string]journal.ResultPublication
	reads        int
}

func (s *completedResults) Retain(_ context.Context, r store.RetainRequest) (*store.RetainReceipt, error) {
	key := r.Binding.OperationID
	p := journal.ResultPublication{Version: 1, Root: s.root, StorageRoot: journal.Root{Device: s.root.Device, Inode: s.root.Inode + 1, OwnerUID: s.root.OwnerUID}, Digest: [32]byte{byte(len(s.records) + 1)}, EncodedBytes: 1024}
	r.Payload = append([]byte(nil), r.Payload...)
	s.records[key], s.publications[key] = r, p
	return &store.RetainReceipt{Binding: r.Binding, Result: r.Result, Bytes: len(r.Payload), Conversation: r.Conversation, Publication: p}, nil
}

func (s *completedResults) Read(_ context.Context, r store.ResultRead) (*store.RetainRequest, error) {
	s.reads++
	v, ok := s.records[r.Binding.OperationID]
	if !ok || v.Binding != r.Binding || v.Result != r.Result || s.publications[r.Binding.OperationID] != r.Publication {
		return nil, Refused
	}
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}

func (*completedResults) Fence(context.Context) error { panic("unexpected uncertainty") }

func TestActualTwoTurnRetirementCarriesDurableResultsThroughHandoff(t *testing.T) {
	ctx := context.Background()
	bound := binding()
	j := &withdrawalJournal{liveJournal: liveJournal{root: bound.ChatRoot}}
	b := &completedBrowser{}
	results := &completedResults{root: bound.ChatRoot, records: make(map[string]store.RetainRequest), publications: make(map[string]journal.ResultPublication)}
	s, err := lifecycle.New(ctx, receipt(bound).Write.Scope, lifecycle.Dependencies{Gate: &sync.Mutex{}, Journal: j, Browser: b, Results: results, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	i := capability.ConversationInput{Binding: cancelledReceipt(bound).Write.Turns[0].Binding, Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}, Required: selection.RequiredControls{Model: true}, Prompt: "synthetic handoff prompt"}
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
		if err := c.Acknowledge(ctx, r.ResultID); err != nil {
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
	handoff, _ := New(store)
	p, err := captured(handoff, ctx, bound, "handoff", origin)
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
	ack, err := acked(handoff, ctx, domainhandoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	if err := observe(ctx, handoff, terminal(*p, ack)); err != nil {
		t.Fatal(err)
	}
	next, err := consumeOnce(handoff, ctx, *p, consumption())
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Proof.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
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
