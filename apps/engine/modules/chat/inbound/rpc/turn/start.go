package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ChatStart, *chatv1.TurnStarted]{
	Response: "ChatStarted",
	Ended:    unstarted,
}

// refused is a start that admitted nothing.
func refused(code string) error {
	return &domain.TurnRefusal{Code: code}
}

// unstarted refuses a start that ended before it began: nothing was admitted.
func unstarted(*wire.ChatStart) error {
	return refused("chat_start_invalid")
}

// Start admits the first turn for an account observation. The trusted host calls
// it only after the owner explicitly confirms its retained account observation.
// What is refused here spends no operation.
func (s *Server) Start(ctx context.Context, in *chatv1.TurnStart) (*chatv1.TurnStarted, error) {
	operation := invocation.Operation(ctx)
	if !envelope.ValidID(operation) {
		return nil, capabilityport.ErrOperationRefused
	}
	policy, profiles, err := modelPolicy(in.GetPolicy(), in.GetProfiles())
	if err != nil {
		return nil, refused("chat_start_selection_invalid")
	}
	requested, o := in.GetRequested(), in.GetObservation()
	out, err := s.turns.StartTurn(ctx, turnsvc.StartTurnCommand{
		OperationID:           operation,
		SessionID:             in.GetSessionId(),
		Prompt:                in.GetPrompt(),
		ConfirmedPrincipalKey: in.GetConfirmedPrincipalKey(),
		Policy:                policy,
		Profiles:              profiles,
		Request: selection.ModelRequest{
			Harness:       requested.Harness,
			Model:         requested.Model,
			Effort:        requested.Effort,
			RequestedMode: requested.Mode,
		},
		Observation: approval.AccountObservation{
			State:            o.GetState(),
			Source:           o.GetSource(),
			PrincipalKey:     o.GetPrincipalKey(),
			ObservedAtMillis: o.GetObservedAtMillis(),
			ExpiresAtMillis:  o.GetExpiresAtMillis(),
		},
	})
	if err != nil {
		return nil, err
	}
	return Started(handle(out.Handle, out.Binding), out.Capture), nil
}

// Started is a turn and the model it was made for, as a start answers them; boot
// gives it to the read-only task, whose Send makes such a turn too.
func Started(running *chatv1.TurnHandle, capture selection.Capture) *chatv1.TurnStarted {
	// The resolution is of the captured selection.
	resolution := capture.Resolution
	resolution.Resolved = capture.Selection
	return &chatv1.TurnStarted{
		Handle:     running,
		Selection:  selected(capture.Selection),
		Resolution: resolved(resolution),
		Required:   controlled(capture.Required),
	}
}
