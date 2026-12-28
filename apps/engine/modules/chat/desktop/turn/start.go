package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (s *Ingress) serveStart(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ChatStart
	if r.OperationID == "" || envelope.DecodeBody(r, "ChatStart", &in) != nil {
		return envelope.InvalidRequest()
	}
	v, err := s.start(ctx, r.OperationID, in)
	return outcome("ChatStarted", v, err)
}

// The trusted host calls start only after the owner explicitly confirms its
// retained account observation. What is refused here spends no operation.
func (s *Ingress) start(ctx context.Context, operation string, in wire.ChatStart) (*wire.ChatStarted, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || envelope.ValidateValue("ChatStart", in) != nil || in.ConfirmedPrincipalKey != in.Observation.PrincipalKey {
		return nil, refusal("chat_start_invalid")
	}
	if !envelope.ValidID(operation) {
		return nil, turnsvc.ErrOperationRefused
	}
	policy, profiles, err := ModelPolicy(in.Policy, in.Profiles)
	if err != nil {
		return nil, refusal("chat_start_selection_invalid")
	}
	requested, o := in.Requested, in.Observation
	out, err := s.turns.Start(ctx, turnsvc.StartCommand{
		OperationID: operation, SessionID: in.SessionId, Prompt: in.Prompt,
		Policy: policy, Profiles: profiles,
		Request:     client.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.Mode},
		Observation: domainapproval.AccountObservation{State: o.State, Source: o.Source, PrincipalKey: o.PrincipalKey, ObservedAtMillis: envelope.Uint(o.ObservedAtMillis), ExpiresAtMillis: envelope.Uint(o.ExpiresAtMillis)},
	})
	if err != nil {
		return nil, err
	}
	resolved, resolution, required := WireCapture(out.Capture)
	return &wire.ChatStarted{Handle: wireHandle(out.Handle, out.Binding), Selection: resolved, Resolution: resolution, Required: required}, nil
}
