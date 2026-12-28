package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var starting = invocation.Call[wire.ChatStart, *chatv1.TurnStarted]{
	Request: "ChatStart", Response: "ChatStarted", Ended: unstarted,
}

// refused is a start that admitted nothing.
func refused(code string) error { return &turnsvc.Refusal{Code: code} }

// unstarted refuses a start that ended before it began: nothing was admitted.
func unstarted(*wire.ChatStart) error { return refused("chat_start_invalid") }

// Start admits the first turn for an account observation. The trusted host calls
// it only after the owner explicitly confirms its retained account observation.
// What is refused here spends no operation.
func (s *Server) Start(ctx context.Context, in *chatv1.TurnStart) (*chatv1.TurnStarted, error) {
	if in.GetConfirmedPrincipalKey() != in.GetObservation().GetPrincipalKey() {
		return nil, unstarted(nil)
	}
	operation := invocation.Operation(ctx)
	if !envelope.ValidID(operation) {
		return nil, turnsvc.ErrOperationRefused
	}
	policy, profiles, err := modelPolicy(in.GetPolicy(), in.GetProfiles())
	if err != nil {
		return nil, refused("chat_start_selection_invalid")
	}
	requested, o := in.GetRequested(), in.GetObservation()
	out, err := s.turns.Start(ctx, turnsvc.StartCommand{
		OperationID: operation, SessionID: in.GetSessionId(), Prompt: in.GetPrompt(),
		Policy: policy, Profiles: profiles,
		Request:     client.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.Mode},
		Observation: approval.AccountObservation{State: o.GetState(), Source: o.GetSource(), PrincipalKey: o.GetPrincipalKey(), ObservedAtMillis: o.GetObservedAtMillis(), ExpiresAtMillis: o.GetExpiresAtMillis()},
	})
	if err != nil {
		return nil, err
	}
	// The resolution is of the captured selection.
	captured := out.Capture.Resolution
	captured.Resolved = out.Capture.Selection
	return &chatv1.TurnStarted{Handle: handle(out.Handle, out.Binding), Selection: selected(out.Capture.Selection), Resolution: resolved(captured), Required: controlled(out.Capture.Required)}, nil
}
