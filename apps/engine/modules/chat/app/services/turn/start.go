package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domainaccount "github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// StartCommand is one owner-confirmed account observation and configured
// request. The trusted host calls it only after that explicit confirmation; the
// caller has checked that the confirmed principal is the observed one, and
// validated the operation ID.
type StartCommand struct {
	OperationID, SessionID, Prompt string
	Policy                         domainselection.TaskPolicy
	Request                        domainselection.ModelRequest
	Profiles                       []domainselection.BrowserProfile
	Observation                    approval.AccountObservation
}

// StartResult names the admitted turn and the capture it was built from.
type StartResult struct {
	Handle  string
	Binding turn.TurnBinding
	Capture domainselection.Capture
}

// Start resolves the captured model configuration, mints the private approval,
// captures the model under it and then admits the ordinary conversation. There is
// no Computer admission, browser IO or separate grant registry. The order is
// fixed: nothing is admitted unless every earlier step succeeded. The claim and
// the whole sequence share one critical section.
func (s *Service) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.claim(ctx, cmd.OperationID); err != nil {
		return nil, err
	}
	capture, err := s.parts.Resolver.Resolve(cmd.Policy, cmd.Request, cmd.Profiles, cmd.Observation.PrincipalKey)
	if err != nil {
		return nil, &Refusal{Code: err.Error(), Err: err}
	}
	if capture == nil {
		return nil, unanswered()
	}
	account, err := s.approve(ctx, cmd, *capture)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errUnconfirmed
	}
	resolution := capture.Resolution
	resolution.Resolved = capture.Selection
	admitted, err := s.admit(ctx, CreateCommand{OperationID: cmd.OperationID, SessionID: cmd.SessionID, Prompt: cmd.Prompt, Required: capture.Required, Selection: capture.Selection, Resolution: resolution}, account)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errUnconfirmed
	}
	return &StartResult{Handle: admitted.Handle, Binding: admitted.Binding, Capture: *capture}, nil
}

// Refusal is a start that is known to have admitted nothing. Every other error of
// Start leaves that unknown.
type Refusal struct {
	Code string
	Err  error
}

func (r *Refusal) Error() string { return r.Code }

func (r *Refusal) Unwrap() error { return r.Err }

var (
	// errUnconfirmed reports a cancellation observed around admission. It is never
	// a refusal.
	errUnconfirmed = errors.New("chat_start_unconfirmed")
	// errUnanswered reports a port that returned neither a value nor an error. It
	// comes only as a Refusal, before admission.
	errUnanswered = errors.New("chat_start_port_unanswered")
)

// approve mints the approval of the observed account and captures the model under
// it. A failure to open the owner or to mint an ID, and one of the approval that
// has no code of its own, stay unclassified.
func (s *Service) approve(ctx context.Context, cmd StartCommand, capture domainselection.Capture) (*approved, error) {
	scope := domainaccount.Scope{ProfileID: s.parts.ProfileID, BackendGeneration: s.parts.BackendGeneration, OwnerID: s.parts.OwnerID, SessionID: cmd.SessionID}
	owner, err := s.parts.Owners.Open(scope, s.parts.Clock)
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return nil, unanswered()
	}
	approvalID, err := s.parts.NewID()
	if err != nil {
		return nil, err
	}
	grant, err := owner.Approve(ctx, approvalID, 0, cmd.Observation)
	if err != nil {
		var code approval.Code
		if errors.As(err, &code) {
			return nil, &Refusal{Code: string(code), Err: err}
		}
		return nil, err
	}
	if grant == nil {
		return nil, unanswered()
	}
	out := &approved{account: client.ApprovedAccount{Grant: grant, ApprovalID: approvalID}}
	out.model, err = s.parts.Consent.Capture(ctx, capability.CaptureModelCommand{Account: &out.account, Capture: capture, Scope: scope, Observation: cmd.Observation, Clock: s.parts.Clock})
	if err != nil {
		return nil, &Refusal{Code: "chat_start_model_capture_invalid", Err: err}
	}
	// An admission without a captured model would skip the model recheck.
	if out.model == nil {
		return nil, unanswered()
	}
	return out, nil
}

func unanswered() error {
	return &Refusal{Code: errUnanswered.Error(), Err: errUnanswered}
}
