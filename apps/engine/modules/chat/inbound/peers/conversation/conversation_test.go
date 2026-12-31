package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	retained "github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// Source-only contract journey uses the actual facade, state owner, SSE encoder
// and bounded backend-lifetime retainer. All browser effects are controlled
// ports. No external Responses endpoint is claimed.
type runningBrowser struct{ browser }

func (*runningBrowser) Observe(r domainbrowser.ObserveRequest) (*domainbrowser.ObserveResponse, error) {
	event := domainbrowser.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, UserTurnID: "user", ReplyID: "reply"}
	switch r.AfterSequence {
	case 0:
		event.Kind = domainbrowser.Accepted
		event.ProviderConversationID = "conversation"
	case 1:
		event.Kind = domainbrowser.AnswerDelta
		event.SegmentID = "before"
		event.Text = "Inspecting fixture; "
	case 2:
		event.Kind = domainbrowser.AnswerDelta
		event.SegmentID = "after"
		event.Text = "read result explained."
	case 3:
		event.Kind = domainbrowser.Completed
	case 4:
		event.Kind = domainbrowser.Quiescent
	default:
		return &domainbrowser.ObserveResponse{}, nil
	}
	return &domainbrowser.ObserveResponse{Events: []domainbrowser.Observation{event}}, nil
}
func runningFacade(t *testing.T) (*conversation.Facade, *runningBrowser, *journal, *memoryresults.Store, conversation.Input) {
	t.Helper()
	_, _, input := fixture(t)
	input.Selection.ToolsEnabled = true
	input.Selection.ConnectorID = "fixture-connector"
	input.Selection.ConnectorGrantID = "fixture-grant"
	input.Required.Connector = true
	b, j := &runningBrowser{}, &journal{}
	memory, err := memoryresults.New(context.Background(), chatRoot, domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, retained.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, lifecycle.Dependencies{Gate: gate.New(), Journal: j, Browser: b, Results: memory, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return conversation.New(lifecycle.For(s)), b, j, memory, input
}
func runningHandle(t *testing.T) (*conversation.Handle, *runningBrowser, *journal, *memoryresults.Store, conversation.Binding) {
	t.Helper()
	f, b, j, m, i := runningFacade(t)
	ctx := context.Background()
	h, err := f.Create(ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := h.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	return h, b, j, m, i.Binding
}
func TestARunningTurnAdmitsItsTaskAndRetainsItsExactAnswer(t *testing.T) {
	h, b, j, m, bound := runningHandle(t)
	ctx := context.Background()
	frames, err := h.Events(ctx, 0)
	if err != nil || len(frames) != 4 {
		t.Fatal("missing incremental prefix")
	}
	if !strings.Contains(string(frames[3].JSON), "Inspecting fixture") {
		t.Fatal("missing useful delta")
	}
	current, err := h.Admission()
	if err != nil {
		t.Fatal(err)
	}
	effects := 0
	if err := current.WithCurrent(ctx, func(binding *admission.TaskBinding) error {
		if binding == nil || binding.TurnID != bound.TurnID || binding.TaskEpoch != bound.TaskEpoch || binding.ParticipantID != bound.ParticipantID {
			t.Fatal("wrong owner")
		}
		effects++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := h.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := h.Result(ctx)
	if err != nil || !result.Complete || result.Text != "Inspecting fixture; read result explained." || result.Binding != bound || result.ConversationID != "conversation" || result.UserTurnID != "user" || result.ReplyID != "reply" {
		t.Fatalf("result=%+v %v", result, err)
	}
	request := store.RetainRequest{Binding: toRetainBinding(bound), Result: turn.Result{ID: result.ResultID, Outcome: turn.Completed, Code: result.Code}, Payload: []byte("changed bytes")}
	selection := domainselection.Selection(result.Requested)
	observed := fixtureFacts(selection).Projection()
	request.Conversation = domainconversation.Retained{ProviderConversationID: result.ConversationID, ProviderUserTurnID: result.UserTurnID, ProviderReplyID: result.ReplyID, Requested: selection, Observed: observed, Complete: true,
		Evidence: domainselection.Evidence{Requested: selection, Admitted: selection, Observed: observed, ResolutionSource: "unknown", AdmissionSource: "chat-policy", PinnedSource: "configured-pinned-scope", ObservationSource: "field-facts", EvidenceID: "witness"}}
	if _, err := m.Retain(ctx, request); !errors.Is(err, retained.Conflict) {
		t.Fatalf("actual bytes were not retained: %v", err)
	}
	request.Payload = []byte(result.Text)
	receipt, err := m.Retain(ctx, request)
	if err != nil || receipt == nil || receipt.Bytes != len(result.Text) {
		t.Fatalf("retained receipt=%+v %v", receipt, err)
	}
	frames, err = h.Events(ctx, 0)
	if err != nil || len(frames) != 9 {
		t.Fatalf("frames=%d %v", len(frames), err)
	}
	for _, frame := range frames {
		if _, err := h.AcknowledgeFrame(ctx, frame.Sequence); err != nil {
			t.Fatal(err)
		}
	}
	// Admission is absent at terminal; an old opaque handle is never a new grant.
	if err := current.WithCurrent(ctx, func(binding *admission.TaskBinding) error {
		if binding != nil {
			t.Fatal("terminal admission reused")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := h.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	if effects != 1 || b.sends != 1 || j.revision == 0 {
		t.Fatal("duplicate effects")
	}
}
func TestAHandleWithoutATurnOwnsNoAdmission(t *testing.T) {
	if _, err := (&conversation.Handle{}).Admission(); err == nil {
		t.Fatal("forged admission")
	}
}
func toRetainBinding(b conversation.Binding) turn.TurnBinding {
	return turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
