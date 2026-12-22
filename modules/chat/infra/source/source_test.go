package source_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/services/checkpoint"
	"github.com/legrch/farol/modules/chat/app/services/lifecycle"
	domainbrowser "github.com/legrch/farol/modules/chat/domain/browser"
	"github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	domainjournal "github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/domain/turn"
	"github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/chat/infra/source"
)

// Actual lifecycle/queue/output/results/context selector and materializer. Only
// disk journal, Browser observations and selected disclosure are controlled;
// no live credentials, native durability, provider call or shipping is proved.
type journal struct{ revision uint64 }

func (*journal) OpenFresh(_ context.Context, scope domainjournal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: scope, Root: domainjournal.Root{Device: 1, Inode: 2, OwnerUID: 1000}}, nil
}
func (j *journal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.PreviousRevision != j.revision || w.Revision != j.revision+1 {
		return nil, errors.New("fixture CAS conflict")
	}
	j.revision = w.Revision
	return &repo.JournalReceipt{Write: w}, nil
}

type browser struct {
	events []domainbrowser.Observation
	sent   int
}

func (*browser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	state, id := domainbrowser.ProviderHome, ""
	if r.Target.Mode == conversation.OwnedSaved {
		state, id = domainbrowser.ProviderBound, r.Target.ConversationID
	}
	return &client.PrepareResponse{Readiness: client.Ready, Saved: state == domainbrowser.ProviderBound, Binding: domainbrowser.Binding{ProviderState: state, ConversationID: id, Lease: r.Lease, ViewID: "view", ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration}}, nil
}
func (*browser) VerifySend(r domainbrowser.VerifySendRequest) (*domainbrowser.SendVerification, error) {
	facts := selection.Facts{ObservedAtMillis: 1, Model: selection.ControlFact{Value: r.Requested.ModelID, Literal: "Model", Source: selection.FactPublicControl}, Effort: selection.ControlFact{Value: r.Requested.Effort, Literal: "Effort", Source: selection.FactPublicControl}}
	return &domainbrowser.SendVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: facts, IntentDigest: r.IntentDigest, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, EvidenceID: "verify-" + r.Binding.Lease.Identity.OperationID}, nil
}
func (b *browser) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.sent++
	return &client.SendResponse{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: client.Submitted}, nil
}
func (b *browser) Observe(r domainbrowser.ObserveRequest) (*domainbrowser.ObserveResponse, error) {
	if r.AfterSequence >= uint64(len(b.events)) {
		return &domainbrowser.ObserveResponse{}, nil
	}
	e := b.events[r.AfterSequence]
	e.Binding, e.Sequence = r.Binding, r.AfterSequence+1
	if e.Kind == domainbrowser.Accepted && r.Binding.ProviderState == domainbrowser.ProviderHome {
		e.ProviderConversationID = "original-provider-conversation"
	}
	return &domainbrowser.ObserveResponse{Events: []domainbrowser.Observation{e}}, nil
}
func (*browser) Cancel(r client.CancelRequest) (*client.CancelResponse, error) {
	return &client.CancelResponse{Binding: r.Binding, Status: client.CancelUnknown}, nil
}
func (*browser) Dispose(r client.DisposeRequest) (*client.DisposeResponse, error) {
	return &client.DisposeResponse{Lease: r.Lease, Confirmed: true}, nil
}

type disclosure struct {
	mu        sync.Mutex
	binding   budget.Binding
	revoked   bool
	callbacks int
}

func (d *disclosure) WithCurrent(ctx context.Context, inspect func(budget.Binding) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.revoked {
		return budget.Stale
	}
	n := d.callbacks
	if n < 0 {
		return nil
	}
	if n == 0 {
		n = 1
	}
	for range n {
		if err := inspect(d.binding); err != nil {
			return err
		}
	}
	return nil
}

type estimate struct{}

func (estimate) EstimateTokens(raw string) (int, error) { return len(raw), nil }
func inputs() (capability.ConversationInput, budget.Binding) {
	b := turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn-original-1", OperationID: "operation-original-1", TurnGeneration: 1}
	s := selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low"}
	return capability.ConversationInput{Binding: b, Selection: s, Required: selection.RequiredControls{Model: true, Effort: true}, Prompt: "original user prompt <α>"}, budget.Binding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, AccountID: s.AccountID, Provider: s.Provider, ModelID: s.ModelID, Effort: s.Effort, CapabilityEpoch: "capability-original"}
}
func owner(t *testing.T) (*lifecycle.Service, *browser, capability.ConversationInput, budget.Binding) {
	t.Helper()
	ctx := context.Background()
	i, binding := inputs()
	scope := domainjournal.Scope{ProfileID: i.Binding.ProfileID, BackendGeneration: i.Binding.BackendGeneration}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	browser := &browser{}
	s, err := lifecycle.New(ctx, scope, lifecycle.Dependencies{Gate: gate.New(), Journal: &journal{}, Browser: browser, Results: retained, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, browser, i, binding
}
func complete(t *testing.T, s *lifecycle.Service, b *browser, i capability.ConversationInput) (*lifecycle.Conversation, capability.ConversationInput) {
	t.Helper()
	ctx := context.Background()
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.events = []domainbrowser.Observation{{Kind: domainbrowser.Accepted, UserTurnID: "provider-user-original"}, {Kind: domainbrowser.AnswerDelta, UserTurnID: "provider-user-original", ReplyID: "provider-reply-original", SegmentID: "segment-original", Text: "original answer β"}, {Kind: domainbrowser.Completed, UserTurnID: "provider-user-original", ReplyID: "provider-reply-original"}, {Kind: domainbrowser.Quiescent, UserTurnID: "provider-user-original", ReplyID: "provider-reply-original"}}
	if err = c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err = c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := c.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	if err = c.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	next := i
	next.Binding.TurnID = "turn-original-2"
	next.Binding.OperationID = "operation-original-2"
	next.Binding.TurnGeneration = 2
	next.Prompt = "current original user intent γ"
	return c, next
}
func adapter(t *testing.T, c *lifecycle.Conversation, binding budget.Binding) (*source.Source, *disclosure) {
	t.Helper()
	lease, err := c.CaptureContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d := &disclosure{binding: binding}
	source, err := source.New(context.Background(), lease, d, binding, intent.SHA256{})
	if err != nil {
		t.Fatal(err)
	}
	return source, d
}
func TestActualLifecycleOriginalContextMaterializesPlan(t *testing.T) {
	s, b, i, binding := owner(t)
	first, next := complete(t, s, b, i)
	latest, err := followOn(s, context.Background(), first, next)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := adapter(t, latest, binding)
	selector, err := checkpoint.New(checkpoint.Dependencies{Gate: gate.New(), Source: source, Digests: intent.SHA256{}, Estimator: estimate{}, Codec: codec.Checkpoint{}})
	if err != nil {
		t.Fatal(err)
	}
	policy := budget.Policy{Limit: budget.Metrics{Bytes: 65536, CodePoints: 65536, EstimatedTokens: 65536}, Reserve: budget.Metrics{Bytes: 100, CodePoints: 100, EstimatedTokens: 100}}
	prepared, err := selector.Prepare(context.Background(), checkpoint.PrepareCommand{Binding: binding, CheckpointID: "checkpoint-original", OperationID: "context-operation-original", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := selector.MaterializePlan(context.Background(), checkpoint.MaterializePlanQuery{Prepared: prepared.Prepared, Binding: binding})
	if err != nil {
		t.Fatal(err)
	}
	view, err := planned.Plan.View(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Items) != 3 || view.Items[0].Content != i.Prompt || view.Items[1].Content != "original answer β" || view.Items[2].Content != next.Prompt {
		t.Fatalf("original history lost: %+v", view.Items)
	}
	if view.Window.Events[0].ID != "provider-user-original" || view.Window.Events[1].ID != "provider-reply-original" || view.Window.Events[2].ID != next.Binding.TurnID || view.Window.Events[0].Turn.OperationID != i.Binding.OperationID || view.Window.Events[2].Turn.OperationID != next.Binding.OperationID {
		t.Fatal("original event/turn identities lost")
	}
	if view.Receipt.Source.Binding != binding || view.Receipt.Policy != policy || view.Receipt.IdentityHash == view.Receipt.InputHash || b.sent != 1 {
		t.Fatal("correlation/budget or effect invariant")
	}
	copy, err := source.Read(context.Background(), binding)
	if err != nil {
		t.Fatal(err)
	}
	copy.Events[0].Text = "mutated copy"
	copy.Events[0].ID = "mutated"
	if err = source.Check(context.Background(), view.Receipt.Source); err != nil {
		t.Fatal(err)
	}
	copy, err = source.Read(context.Background(), binding)
	if err != nil || copy.Events[0].Text != i.Prompt {
		t.Fatal("read changed retained source")
	}
	for _, edit := range []func(*budget.SourceRef){func(r *budget.SourceRef) { r.SHA256 = strings.Repeat("0", 64) }, func(r *budget.SourceRef) { r.Revision++ }, func(r *budget.SourceRef) { r.FirstEventID = "foreign" }, func(r *budget.SourceRef) { r.Binding.CapabilityEpoch = "fresh" }} {
		r := view.Receipt.Source
		edit(&r)
		if err = source.Check(context.Background(), r); !errors.Is(err, budget.Stale) {
			t.Fatal("partial source identity accepted")
		}
	}
}
func TestOriginalDisclosureLeaseNeverReacquired(t *testing.T) {
	for _, change := range []string{"revoked", "account", "epoch", "zero-callback", "duplicate-callback", "cancelled"} {
		t.Run(change, func(t *testing.T) {
			s, _, i, binding := owner(t)
			c, err := createOn(s, context.Background(), i)
			if err != nil {
				t.Fatal(err)
			}
			source, d := adapter(t, c, binding)
			ctx := context.Background()
			d.mu.Lock()
			switch change {
			case "revoked":
				d.revoked = true
			case "account":
				d.binding.AccountID = "other"
			case "epoch":
				d.binding.CapabilityEpoch = "fresh"
			case "zero-callback":
				d.callbacks = -1
			case "duplicate-callback":
				d.callbacks = 2
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			d.mu.Unlock()
			if _, err = source.Read(ctx, binding); !errors.Is(err, budget.Stale) {
				t.Fatalf("original disclosure became current: %v", err)
			}
		})
	}
}
func TestOriginalSourceLeaseRejectsLateFollowAndFreeze(t *testing.T) {
	s, b, i, binding := owner(t)
	first, next := complete(t, s, b, i)
	source, _ := adapter(t, first, binding)
	latest, err := followOn(s, context.Background(), first, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = source.Read(context.Background(), binding); !errors.Is(err, budget.Stale) {
		t.Fatal("late follow did not fence original source")
	}
	latestSource, _ := adapter(t, latest, binding)
	if err = freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = latestSource.Read(context.Background(), binding); !errors.Is(err, budget.Stale) {
		t.Fatal("frozen source exposed")
	}
}
func TestSourceRefusesCrossedSelectionBeforeDisclosure(t *testing.T) {
	s, _, i, binding := owner(t)
	c, err := createOn(s, context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := c.CaptureContext(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// An absent original lease is refused, including a typed nil one.
	var absent *lifecycle.ContextLease
	for _, got := range []func() (*source.Source, error){
		func() (*source.Source, error) {
			return source.New(context.Background(), nil, &disclosure{binding: binding}, binding, intent.SHA256{})
		},
		func() (*source.Source, error) {
			return source.New(context.Background(), absent, &disclosure{binding: binding}, binding, intent.SHA256{})
		},
	} {
		if s, err := got(); s != nil || err != domaincheckpoint.Invalid {
			t.Fatal("absent lease accepted", s, err)
		}
	}
	for _, change := range []string{"profile", "backend", "owner", "account", "provider", "model", "effort"} {
		t.Run(change, func(t *testing.T) {
			crossed := binding
			switch change {
			case "profile":
				crossed.ProfileID = "other"
			case "backend":
				crossed.BackendGeneration = "other"
			case "owner":
				crossed.OwnerID = "other"
			case "account":
				crossed.AccountID = "other"
			case "provider":
				crossed.Provider = "other"
			case "model":
				crossed.ModelID = "other"
			case "effort":
				crossed.Effort = "other"
			}
			if _, err = source.New(context.Background(), lease, &disclosure{binding: crossed}, crossed, intent.SHA256{}); !errors.Is(err, budget.Stale) {
				t.Fatalf("crossed source qualified: %v", err)
			}
		})
	}
}

func TestActualSourceGateHoldsOriginalOwnerAndPreservesCallbackFailure(t *testing.T) {
	s, _, i, binding := owner(t)
	c, err := createOn(s, context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := adapter(t, c, binding)
	selector, err := checkpoint.New(checkpoint.Dependencies{Gate: gate.New(), Source: source, Digests: intent.SHA256{}, Estimator: estimate{}, Codec: codec.Checkpoint{}})
	if err != nil {
		t.Fatal(err)
	}
	policy := budget.Policy{Limit: budget.Metrics{Bytes: 65536, CodePoints: 65536, EstimatedTokens: 65536}}
	prepared, err := selector.Prepare(context.Background(), checkpoint.PrepareCommand{Binding: binding, CheckpointID: "checkpoint-gate", OperationID: "operation-gate", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	window, err := selector.Window(context.Background(), checkpoint.WindowQuery{Prepared: prepared.Prepared})
	if err != nil {
		t.Fatal(err)
	}
	exactFailure := errors.New("original callback failure")
	calls := 0
	if err = source.WithCurrent(context.Background(), window.Window.Source, func() error { calls++; return exactFailure }); err != exactFailure || calls != 1 {
		t.Fatalf("callback wasn't exact: %v / %d", err, calls)
	}
	started := make(chan struct{})
	completed := make(chan error, 1)
	if err = source.WithCurrent(context.Background(), window.Window.Source, func() error {
		// The callback performs no owner reentry. A separate goroutine requests
		// the ordinary owner action; it cannot finish until this guard exits.
		go func() { close(started); completed <- freezeOn(s, context.Background()) }()
		<-started
		select {
		case <-completed:
			t.Error("source fence did not retain original owner gate")
		default:
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = <-completed; err != nil {
		t.Fatal(err)
	}
	calls = 0
	if err = source.WithCurrent(context.Background(), window.Window.Source, func() error { calls++; return nil }); err == nil || calls != 0 {
		t.Fatal("frozen source invoked guarded consumer")
	}
	foreign := window.Window.Source
	foreign.SHA256 = strings.Repeat("a", 64)
	if err = source.WithCurrent(context.Background(), foreign, func() error { t.Fatal("partial reference entered source"); return nil }); err == nil {
		t.Fatal("foreign source accepted")
	}
}

func prepareOn(s *lifecycle.Service, ctx context.Context, deadline uint64) (*domainbrowser.Binding, error) {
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

func freezeOn(s *lifecycle.Service, ctx context.Context) error {
	_, err := s.FreezeAdmissions(ctx, lifecycle.FreezeAdmissionsCommand{})
	return err
}
