package browser

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func request() ObserveCommand {
	return ObserveCommand{
		Binding: turn.Binding{
			Reservation: turn.Reservation{
				Identity: turn.Identity{
					ProfileID:   "fixture-profile",
					OwnerID:     "fixture-owner",
					SessionID:   "fixture-session",
					TaskID:      "fixture-task",
					TurnID:      "fixture-turn",
					OperationID: "fixture-operation",
					Generation:  7,
				},
				BackendGeneration: "fixture-backend",
				Ordinal:           1,
				Generation:        2,
			},
			Document: turn.Document{
				ViewID:             "fixture-view",
				ViewGeneration:     3,
				DocumentGeneration: 4,
				ConversationID:     "fixture-conversation",
			},
		},
		AfterSequence:  8,
		DeadlineMillis: 1000,
	}
}

func response(count int, text string) *ObserveResponse {
	req := request()
	res := &ObserveResponse{}
	for n := 0; n < count; n++ {
		res.Events = append(res.Events, Observation{
			Binding:          req.Binding,
			Sequence:         req.AfterSequence + uint64(n) + 1,
			ObservedAtMillis: 900,
			Kind:             AnswerDelta,
			Text:             text,
		})
	}
	return res
}

func TestObservationPageBounds(t *testing.T) {
	req := request()
	if err := ValidateObserveResponse(req, response(MaxObserveEvents, "")); err != nil {
		t.Fatal(err)
	}
	if err := ValidateObserveResponse(req, response(4, strings.Repeat("a", MaxObserveTextBytes))); err != nil {
		t.Fatal(err)
	}
	for _, res := range []*ObserveResponse{nil, response(MaxObserveEvents+1, ""), response(1, strings.Repeat("a", MaxObserveTextBytes+1)), response(5, strings.Repeat("a", MaxObserveTextBytes)), response(1, string([]byte{255}))} {
		if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveInvalid) {
			t.Fatal(err)
		}
	}
	// A rune count below the bound can still exceed the UTF-8 byte bound.
	if err := ValidateObserveResponse(req, response(1, strings.Repeat("🙂", MaxObserveTextBytes/4+1))); !errors.Is(err, domain.ErrObserveInvalid) {
		t.Fatal(err)
	}
	req.Limit = 1
	if err := ValidateObserveResponse(req, response(2, "x")); !errors.Is(err, domain.ErrObserveInvalid) {
		t.Fatal(err)
	}
	req.Limit = MaxObserveEvents + 1
	if err := ValidateObserveResponse(req, response(1, "x")); !errors.Is(err, domain.ErrObserveInvalid) {
		t.Fatal(err)
	}
	req = request()
	res := response(4, strings.Repeat("a", MaxObserveTextBytes))
	res.Events[0].Code = "CLASSIFIED"
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveInvalid) {
		t.Fatal("codes omitted from page bytes", err)
	}
}

func TestObservationCorrelationAndGap(t *testing.T) {
	req := request()
	res := response(1, "synthetic")
	res.Events[0].Binding.Document.DocumentGeneration++
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveCorrelation) {
		t.Fatal(err)
	}
	res = response(1, "synthetic")
	res.Events[0].Sequence++
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveSequence) {
		t.Fatal(err)
	}
	res = response(1, "synthetic")
	res.Events[0].Kind = "arbitrary"
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveInvalid) {
		t.Fatal(err)
	}
	res = response(1, "synthetic")
	res.Gap = true
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveGap) {
		t.Fatal(err)
	}
	req.AfterSequence = ^uint64(0)
	res = response(1, "synthetic")
	res.Events[0].Sequence = 0
	if err := ValidateObserveResponse(req, res); !errors.Is(err, domain.ErrObserveSequence) {
		t.Fatal("sequence wrapped", err)
	}
}

func TestObservationCodesAreClassifiedMetadata(t *testing.T) {
	for _, code := range []string{"", "A", "COMPLETED", "TOOL_2", strings.Repeat("A", 120)} {
		res := response(1, "synthetic")
		res.Events[0].Code = code
		if err := ValidateObserveResponse(request(), res); err != nil {
			t.Fatalf("classified code %q: %v", code, err)
		}
	}
	for _, code := range []string{string([]byte{255}), "\x00", "RAW\nEXCEPTION", "RAW\tEXCEPTION", "raw provider exception", "_CLASSIFIED", "2FA", "failed", "STATUS🙂", strings.Repeat("A", 121)} {
		res := response(1, "synthetic")
		res.Events[0].Code = code
		if err := ValidateObserveResponse(request(), res); !errors.Is(err, domain.ErrObserveInvalid) {
			t.Fatalf("unclassified code %q accepted: %v", code, err)
		}
	}
}

func TestHomeAcceptedCIDIsSeparateFromImmutablePhysicalEcho(t *testing.T) {
	binding := turn.Binding{Document: turn.Document{
		ProviderState:  turn.ProviderHome,
		ConversationID: "",
	}}
	request := ObserveCommand{
		Binding: binding,
		Limit:   1,
	}
	event := Observation{
		Binding:                binding,
		Kind:                   Accepted,
		Sequence:               1,
		UserTurnID:             "user",
		ProviderConversationID: "real-cid",
	}
	if err := ValidateObserveResponse(request, &ObserveResponse{Events: []Observation{event}}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Observation){func(e *Observation) { e.ProviderConversationID = "" }, func(e *Observation) { e.ProviderConversationID = "invalid id" }, func(e *Observation) { e.Binding.Document.ConversationID = "real-cid" }, func(e *Observation) { e.Kind = AnswerDelta }} {
		copy := event
		change(&copy)
		if err := ValidateObserveResponse(request, &ObserveResponse{Events: []Observation{copy}}); err == nil {
			t.Fatal("invalid CID adoption accepted")
		}
	}
}
