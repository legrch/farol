package boot

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

func readChatStateFixture(t *testing.T, s *ChatIngress, h wire.ChatHandle) wire.ChatState {
	t.Helper()
	raw, err := json.Marshal(wire.ChatHandleRequest{HandleId: h.HandleId})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["chat.conversation.state"].Handle(context.Background(), desktop.Request{RequestID: "state-read", Body: raw})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ChatState", out.Data) != nil {
		t.Fatal(out, err)
	}
	var result wire.ChatState
	if err = json.Unmarshal(out.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Handle != h {
		t.Fatal("state selected another handle", result)
	}
	return result
}

func TestChatStateSeparatesResultDeliveryAndRelease(t *testing.T) {
	f := newChatComputerFixture(t)
	owned := f.start(t, "state-lifecycle", chatComputerInput(true))
	ctx := context.Background()
	observe := func() {
		t.Helper()
		if err := owned.handle.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	// The controlled browser reports the final delta, completion and quiescence
	// separately. Reading state must never advance it or acknowledge delivery.
	observe()
	observe()
	result, err := owned.handle.Result(ctx)
	if err != nil || result == nil || !result.Complete || result.Acknowledged {
		t.Fatal("expected a completed result awaiting delivery", err)
	}
	want := wire.ChatState{
		Handle: chatWireHandle(owned), ConversationId: result.ConversationID,
		Phase: "result-ready", HasResult: true,
	}
	check := func() {
		t.Helper()
		writes, prepares := len(f.journal.entries), f.physical.prepares
		sends, observations := f.physical.sends, f.physical.observes
		for range 2 {
			if got := readChatStateFixture(t, f.ingress, want.Handle); got != want {
				t.Fatalf("state = %+v, want %+v", got, want)
			}
		}
		if len(f.journal.entries) != writes || f.physical.prepares != prepares ||
			f.physical.sends != sends || f.physical.observes != observations {
			t.Fatal("reading state wrote to the journal or advanced the browser")
		}
	}
	check()
	if err := owned.handle.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	want.Phase, want.DeliveryAcknowledged = "delivered", true
	check()
	observe()
	want.LifecycleSettled, want.Released, want.FollowReady = true, true, true
	check()
}

func TestChatStateProjectsReleasedOriginalAndLatestSuccessor(t *testing.T) {
	f, s, a := readIntentFixture(t)
	ctx := context.Background()
	promote := readIntentPromotion(a)
	h, err := s.promoteRead(ctx, "promote", promote)
	if err != nil {
		t.Fatal(err)
	}
	initial := readChatStateFixture(t, f.ingress, *h)
	if initial.HasResult || initial.FollowReady || initial.Released || initial.DeliveryAcknowledged || initial.LifecycleSettled {
		t.Fatal(initial)
	}
	if _, err = f.ingress.facade.PrepareNext(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	owned, err := f.ingress.get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err = owned.send(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err = owned.handle.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	if readChatStateFixture(t, f.ingress, *h).HasResult {
		t.Fatal("delta mistaken for terminal result")
	}
	result := f.finish(t, owned)
	writes, sends := len(f.journal.entries), f.physical.sends
	for n := 0; n < 3; n++ {
		observed := readChatStateFixture(t, f.ingress, *h)
		if !observed.HasResult || !observed.DeliveryAcknowledged || !observed.LifecycleSettled || !observed.Released || !observed.FollowReady || observed.ConversationId != result.ConversationID {
			t.Fatal(observed)
		}
	}
	if len(f.journal.entries) != writes || f.physical.sends != sends {
		t.Fatal("state read had effects")
	}
	next := chatComputerInput(false)
	next.Selection, next.Resolution = promote.Selection, promote.Resolution
	next.PreviousHandle = &h.HandleId
	successor, err := f.ingress.create(ctx, "follow", next)
	if err != nil {
		t.Fatal(err)
	}
	old := readChatStateFixture(t, f.ingress, *h)
	latest := readChatStateFixture(t, f.ingress, *successor)
	if old.FollowReady || !old.Released || latest.HasResult || latest.FollowReady || successor.Binding.TaskId != h.Binding.TaskId {
		t.Fatal(old, latest)
	}
}

func TestChatStateRefusesAnEffectEnvelopeOrUnknownHandle(t *testing.T) {
	f, s, a := readIntentFixture(t)
	h, err := s.promoteRead(context.Background(), "promote", readIntentPromotion(a))
	if err != nil {
		t.Fatal(err)
	}
	method, ok := f.ingress.Methods()["chat.conversation.state"]
	if !ok || method.Handle == nil || method.Concurrent || method.AfterReply != nil {
		t.Fatal("expected a serialized state read without a delivery callback")
	}
	valid := chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: h.HandleId})
	before := readChatStateFixture(t, f.ingress, *h)
	writes := len(f.journal.entries)
	for _, tc := range []struct{ name, operation, body string }{
		{"effect", "unwanted-effect", valid},
		{"unowned", "", `{"handleId":"unowned"}`},
		{"duplicate", "", `{"handleId":"unowned",` + valid[1:]},
		{"extra", "", `{"prompt":"unexpected",` + valid[1:]},
		{"trailing", "", valid + ` {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := method.Handle(context.Background(), desktop.Request{RequestID: "read", OperationID: tc.operation, Body: []byte(tc.body)})
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal("expected an empty invalid-request refusal", out, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := method.Handle(ctx, desktop.Request{RequestID: "cancelled", Body: []byte(valid)})
	var failure *conversation.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "CHAT_LIFECYCLE_CANCELLED" || failure.Retry != "never" {
		t.Fatal("expected cancellation from the live owner without a state payload", out, err)
	}
	if after := readChatStateFixture(t, f.ingress, *h); after != before || len(f.journal.entries) != writes || f.physical.sends != 0 {
		t.Fatal("invalid or cancelled state request mutated the conversation")
	}
}

// An unknown source carries no claim: admitted and observed values stay absent
// and a fact without a source is reported as unknown.
func TestChatEvidenceOmitsUnknownSources(t *testing.T) {
	selection := conversation.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorID: "connector", ConnectorGrantID: "grant"}
	admitted := selection
	admitted.ModelID = "admitted"
	evidence := conversation.SelectionEvidence{Requested: selection, Admitted: admitted, AdmissionSource: "unknown", ObservationSource: "unknown", PinnedSource: "pinned", ResolutionSource: "configured", EvidenceID: "evidence",
		Resolution: conversation.ModelResolution{RequestedAlias: "alias", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: selection, ConfigSHA256: "digest", TranslationID: "translation"}}
	wantSelection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "account", ModelId: "model", Effort: "low", Mode: "standard", ToolsEnabled: true, ConnectorId: "connector", ConnectorGrantId: "grant"}
	want := wire.ChatSelectionEvidence{PinnedSource: "pinned", Requested: wantSelection, ResolutionSource: "configured", AdmissionSource: "unknown", ObservationSource: "unknown", EvidenceId: "evidence",
		Resolution: wire.BrowserResolution{RequestedAlias: "alias", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: wantSelection, ConfigSHA256: "digest", TranslationId: "translation"}}
	if got := chatWireEvidence(evidence); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	evidence.AdmissionSource, evidence.ObservationSource = "owner-approved", "public-control"
	evidence.Observed = conversation.SelectionFacts{Model: conversation.ControlFact{Source: "public-control", Value: "model", Literal: "Model"}, Effort: conversation.ControlFact{Value: "effort", Literal: "Effort"}, ObservedAtMillis: 9007199254740993}
	got := chatWireEvidence(evidence)
	if got.Admitted == nil || got.Admitted.ModelId != "admitted" || got.Observed == nil {
		t.Fatalf("%+v", got)
	}
	facts := wire.BrowserSelectionFacts{Model: wire.BrowserControlFact{Source: "public-control", Value: "model", Literal: "Model"}, Effort: wire.BrowserControlFact{Source: "unknown", Value: "effort", Literal: "Effort"}, Mode: wire.BrowserControlFact{Source: "unknown"}, Connector: wire.BrowserControlFact{Source: "unknown"}, ObservedAtMillis: "9007199254740993"}
	if *got.Observed != facts {
		t.Fatalf("%+v", *got.Observed)
	}
}
