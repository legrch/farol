package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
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
// retained account observation. The claim and the whole sequence up to
// admission share one critical section.
func (s *Ingress) start(ctx context.Context, operation string, in wire.ChatStart) (*wire.ChatStarted, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || envelope.ValidateValue("ChatStart", in) != nil || in.ConfirmedPrincipalKey != in.Observation.PrincipalKey {
		return nil, refusal("chat_start_invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.claim(ctx, operation); err != nil {
		return nil, err
	}
	policy, profiles, err := ModelPolicy(in.Policy, in.Profiles)
	if err != nil {
		return nil, refusal("chat_start_selection_invalid")
	}
	requested, o := in.Requested, in.Observation
	admission := &admission{ingress: s, operation: operation, session: in.SessionId, prompt: in.Prompt}
	out, err := s.starts.Start(ctx, start.StartCommand{
		Scope:  client.AccountScope{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.owner, SessionID: in.SessionId},
		Policy: policy, Profiles: profiles,
		Request:      client.ModelRequest{Harness: requested.Harness, Model: requested.Model, Effort: requested.Effort, RequestedMode: requested.Mode},
		PrincipalKey: in.ConfirmedPrincipalKey,
		Observation:  domainapproval.AccountObservation{State: o.State, Source: o.Source, PrincipalKey: o.PrincipalKey, ObservedAtMillis: envelope.Uint(o.ObservedAtMillis), ExpiresAtMillis: envelope.Uint(o.ExpiresAtMillis)},
		Clock:        s.clock,
		Admission:    admission,
	})
	if err != nil {
		return nil, startFailure(err)
	}
	resolved, resolution, required := WireCapture(out.Capture)
	return &wire.ChatStarted{Handle: admission.handle, Selection: resolved, Resolution: resolution, Required: required}, nil
}

// admission is the start sequence's way into the registry. Start runs on the
// goroutine that already holds mu.
type admission struct {
	ingress                    *Ingress
	operation, session, prompt string
	handle                     wire.ChatHandle
}

func (a *admission) Admit(ctx context.Context, capture client.ModelSelectionCapture, account *start.Account) error {
	resolved, resolution, required := WireCapture(capture)
	handle, err := a.ingress.admit(ctx, a.operation, wire.ChatCreate{SessionId: a.session, Prompt: a.prompt, Selection: resolved, Resolution: resolution, Required: required}, account)
	if err != nil {
		return err
	}
	a.handle = *handle
	return nil
}

// startFailure classifies only the known refusals that precede admission. A
// cancellation around admission, an admission error and anything unexpected stay
// unknown.
func startFailure(err error) error {
	if errors.Is(err, start.ErrUnanswered) {
		return refusal(err.Error())
	}
	var failure *start.Failure
	if !errors.As(err, &failure) {
		return err
	}
	switch failure.Stage {
	case start.Resolving:
		return refusal(failure.Err.Error())
	case start.Approving:
		var code domainapproval.Code
		if errors.As(failure.Err, &code) {
			return refusal(code)
		}
	case start.Capturing:
		return refusal("chat_start_model_capture_invalid")
	}
	return failure.Err
}
