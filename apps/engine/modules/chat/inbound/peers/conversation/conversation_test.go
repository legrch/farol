package conversation_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// Source-only contract journey uses the actual facade, state owner, SSE encoder
// and bounded backend-lifetime retainer. All browser effects are controlled
// ports. No external Responses endpoint is claimed.
type runningBrowser struct {
	tab
}

func (*runningBrowser) Observe(r browser.ObserveCommand) (*browser.ObserveResponse, error) {
	event := browser.Observation{
		Binding:    r.Binding,
		Sequence:   r.AfterSequence + 1,
		UserTurnID: "user",
		ReplyID:    "reply",
	}
	switch r.AfterSequence {
	case 0:
		event.Kind = browser.Accepted
		event.ProviderConversationID = "conversation"
	case 1:
		event.Kind = browser.AnswerDelta
		event.SegmentID = "before"
		event.Text = "Inspecting fixture; "
	case 2:
		event.Kind = browser.AnswerDelta
		event.SegmentID = "after"
		event.Text = "read result explained."
	case 3:
		event.Kind = browser.Completed
	case 4:
		event.Kind = browser.Quiescent
	default:
		return &browser.ObserveResponse{}, nil
	}
	return &browser.ObserveResponse{Events: []browser.Observation{event}}, nil
}
func runningFacade(t *testing.T) (*lifecyclecap.Capability, *runningBrowser, *trail, *memoryresults.Store, conversationpeer.Input) {
	t.Helper()
	_, _, input := fixture(t)
	input.Selection.ToolsEnabled = true
	input.Selection.ConnectorID = "fixture-connector"
	input.Selection.ConnectorGrantID = "fixture-grant"
	input.Required.Connector = true
	b, j := &runningBrowser{}, &trail{}
	memory, err := memoryresults.New(context.Background(), chatRoot, journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, resultrepo.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	s, err := lifecyclecap.New(context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          j,
		Browser:          b,
		Results:          memory,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, b, j, memory, input
}

// runningTurn is a turn that has been sent and has its first delta, with the
// admission guard of the read intent it was promoted from.
func runningTurn(t *testing.T) (*admissionpeer.Server, *served, *runningBrowser, *trail, *memoryresults.Store, conversationpeer.Binding) {
	t.Helper()
	s, b, j, m, i := runningFacade(t)
	f, service, turns := turnsOver(t, s)
	ctx := context.Background()
	admitted, err := f.AdmitReadIntent(ctx, i.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	current, err := admitted.Current()
	if err != nil {
		t.Fatal(err)
	}
	h, err := promote(ctx, f, admitted, i)
	if err != nil {
		t.Fatal(err)
	}
	mustRetain(t, turns, "handle", i.Binding, h, nil)
	if _, err := service.live.Send(ctx, "handle"); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		observeTurn(t, service)
	}
	return current, service, b, j, m, i.Binding
}
func observeTurn(t *testing.T, service *served) {
	t.Helper()
	if err := service.ObserveTurn(context.Background(), turnsvc.ObserveTurnCommand{
		Handle:         "handle",
		DeadlineMillis: 100,
	}); err != nil {
		t.Fatal(err)
	}
}
func TestARunningTurnAdmitsItsTaskAndRetainsItsExactAnswer(t *testing.T) {
	current, service, b, j, m, bound := runningTurn(t)
	ctx := context.Background()
	events := func() ([]stream.Frame, error) {
		out, err := service.ReadEvents(ctx, turnsvc.ReadEventsQuery{Handle: "handle"})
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
	effects := 0
	if err := current.WithCurrent(ctx, func(binding *admissionpeer.TaskBinding) error {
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
	read, err := service.ReadTurn(ctx, turnsvc.ReadTurnQuery{Handle: "handle"})
	if err != nil {
		t.Fatal(err)
	}
	reply := read.Result
	if !reply.Complete || reply.Text != "Inspecting fixture; read result explained." || reply.Binding != toRetainBinding(bound) || reply.ProviderConversationID != "conversation" || reply.ProviderUserTurnID != "user" || reply.ProviderReplyID != "reply" {
		t.Fatalf("result=%+v %v", reply, err)
	}
	request := repoport.RetainResultParams{
		Binding: toRetainBinding(bound),
		Result: turn.Result{
			ID:      reply.ResultID,
			Outcome: turn.Completed,
			Code:    reply.Code,
		},
		Payload: []byte("changed bytes"),
	}
	chosen := reply.Requested
	observed := fixtureFacts(chosen).Projection()
	request.Conversation = conversation.Retained{
		ProviderConversationID: reply.ProviderConversationID,
		ProviderUserTurnID:     reply.ProviderUserTurnID,
		ProviderReplyID:        reply.ProviderReplyID,
		Requested:              chosen,
		Observed:               observed,
		Complete:               true,
		Evidence: selection.Evidence{
			Requested:         chosen,
			Admitted:          chosen,
			Observed:          observed,
			ResolutionSource:  "unknown",
			AdmissionSource:   "chat-policy",
			PinnedSource:      "configured-pinned-scope",
			ObservationSource: "field-facts",
			EvidenceID:        "witness",
		},
	}
	if _, err := m.RetainResult(ctx, request); !errors.Is(err, resultrepo.Conflict) {
		t.Fatalf("actual bytes were not retained: %v", err)
	}
	request.Payload = []byte(reply.Text)
	receipt, err := m.RetainResult(ctx, request)
	if err != nil || receipt == nil || receipt.Bytes != len(reply.Text) {
		t.Fatalf("retained receipt=%+v %v", receipt, err)
	}
	frames, err = events()
	if err != nil || len(frames) != 9 {
		t.Fatalf("frames=%d %v", len(frames), err)
	}
	for _, frame := range frames {
		if _, err := service.AcknowledgeFrame(ctx, turnsvc.AcknowledgeFrameCommand{
			Handle:   "handle",
			Sequence: frame.Sequence,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Admission is absent at terminal; an old opaque handle is never a new grant.
	if err := current.WithCurrent(ctx, func(binding *admissionpeer.TaskBinding) error {
		if binding != nil {
			t.Fatal("terminal admission reused")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	observeTurn(t, service)
	if err := service.AcknowledgeTurn(ctx, turnsvc.AcknowledgeTurnCommand{
		Handle:   "handle",
		ResultID: reply.ResultID,
	}); err != nil {
		t.Fatal(err)
	}
	if effects != 1 || b.sends != 1 || j.revision == 0 {
		t.Fatal("duplicate effects")
	}
}
func toRetainBinding(b conversationpeer.Binding) turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
		TaskID:            b.TaskID,
		TaskEpoch:         b.TaskEpoch,
		ParticipantID:     b.ParticipantID,
		TurnID:            b.TurnID,
		OperationID:       b.OperationID,
		TurnGeneration:    b.TurnGeneration,
	}
}
