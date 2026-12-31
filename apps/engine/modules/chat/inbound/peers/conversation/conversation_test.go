package conversation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	domain "github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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
func runningFacade(t *testing.T) (*lifecycle.Service, *runningBrowser, *journal, *memoryresults.Store, conversation.Input) {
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
	return s, b, j, memory, input
}

// runningHandle is a turn that has been sent and has its first delta.
func runningHandle(t *testing.T) (*conversation.Handle, *turn.Service, *runningBrowser, *journal, *memoryresults.Store, conversation.Binding) {
	t.Helper()
	s, b, j, m, i := runningFacade(t)
	f, service, turns := turnsOver(t, s)
	ctx := context.Background()
	h := mustPromote(t, f, i)
	mustRetain(t, turns, "handle", i.Binding, h, nil)
	if _, err := service.Next(ctx, turn.NextCommand{DeadlineMillis: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(ctx, turn.SendCommand{Handle: "handle", DeadlineMillis: 100}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		observeTurn(t, service)
	}
	return h, service, b, j, m, i.Binding
}
func observeTurn(t *testing.T, service *turn.Service) {
	t.Helper()
	if _, err := service.Observe(context.Background(), turn.ObserveCommand{Handle: "handle", DeadlineMillis: 100}); err != nil {
		t.Fatal(err)
	}
}
func TestARunningTurnAdmitsItsTaskAndRetainsItsExactAnswer(t *testing.T) {
	h, service, b, j, m, bound := runningHandle(t)
	ctx := context.Background()
	events := func() ([]stream.Frame, error) {
		out, err := service.Events(ctx, turn.EventsQuery{Handle: "handle"})
		if err != nil {
			return nil, err
		}
		return out.Frames, nil
	}
	frames, err := events()
	if err != nil || len(frames) != 4 {
		t.Fatal("missing incremental prefix")
	}
	if !strings.Contains(string(frames[3].Data), "Inspecting fixture") {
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
		observeTurn(t, service)
	}
	read, err := service.Read(ctx, turn.ReadQuery{Handle: "handle"})
	if err != nil {
		t.Fatal(err)
	}
	result := read.Result
	if !result.Complete || result.Text != "Inspecting fixture; read result explained." || result.Binding != toRetainBinding(bound) || result.ProviderConversationID != "conversation" || result.ProviderUserTurnID != "user" || result.ProviderReplyID != "reply" {
		t.Fatalf("result=%+v %v", result, err)
	}
	request := store.RetainRequest{Binding: toRetainBinding(bound), Result: domain.Result{ID: result.ResultID, Outcome: domain.Completed, Code: result.Code}, Payload: []byte("changed bytes")}
	selection := result.Requested
	observed := fixtureFacts(selection).Projection()
	request.Conversation = domainconversation.Retained{ProviderConversationID: result.ProviderConversationID, ProviderUserTurnID: result.ProviderUserTurnID, ProviderReplyID: result.ProviderReplyID, Requested: selection, Observed: observed, Complete: true,
		Evidence: domainselection.Evidence{Requested: selection, Admitted: selection, Observed: observed, ResolutionSource: "unknown", AdmissionSource: "chat-policy", PinnedSource: "configured-pinned-scope", ObservationSource: "field-facts", EvidenceID: "witness"}}
	if _, err := m.Retain(ctx, request); !errors.Is(err, retained.Conflict) {
		t.Fatalf("actual bytes were not retained: %v", err)
	}
	request.Payload = []byte(result.Text)
	receipt, err := m.Retain(ctx, request)
	if err != nil || receipt == nil || receipt.Bytes != len(result.Text) {
		t.Fatalf("retained receipt=%+v %v", receipt, err)
	}
	frames, err = events()
	if err != nil || len(frames) != 9 {
		t.Fatalf("frames=%d %v", len(frames), err)
	}
	for _, frame := range frames {
		if _, err := service.AcknowledgeFrame(ctx, turn.AcknowledgeFrameCommand{Handle: "handle", Sequence: frame.Sequence}); err != nil {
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
	observeTurn(t, service)
	if _, err := service.Acknowledge(ctx, turn.AcknowledgeCommand{Handle: "handle", ResultID: result.ResultID}); err != nil {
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
func toRetainBinding(b conversation.Binding) domain.TurnBinding {
	return domain.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
