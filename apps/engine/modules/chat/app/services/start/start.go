package start

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

// Account is what one authorized admission carries into the conversation.
type Account struct {
	Approved client.ApprovedAccount
	Owner    client.AccountOwner
	Model    capability.CapturedModel
}

// Admission admits one captured conversation. The owner of the handle registry
// implements it, inside the same critical section as the operation claim.
type Admission interface {
	Admit(context.Context, client.ModelSelectionCapture, *Account) error
}

// StartCommand is one owner-confirmed account observation and configured
// request. The trusted host calls it only after that explicit confirmation.
type StartCommand struct {
	Scope        client.AccountScope
	Policy       client.ModelPolicy
	Request      client.ModelRequest
	Profiles     []client.BrowserModelProfile
	PrincipalKey string
	Observation  approval.AccountObservation
	Clock        client.AccountClock
	Admission    Admission
}

// StartResult is the capture the admitted conversation was built from.
type StartResult struct{ Capture client.ModelSelectionCapture }

// Stage names a step before admission whose failure the caller classifies.
type Stage uint8

const (
	Resolving Stage = iota + 1
	Approving
	Capturing
)

// Failure marks which step before admission failed. Every other error of Start,
// an admission error included, is returned as it is and stays unclassified.
type Failure struct {
	Stage Stage
	Err   error
}

func (f *Failure) Error() string { return f.Err.Error() }
func (f *Failure) Unwrap() error { return f.Err }

// ErrUnconfirmed reports a cancellation observed around admission. It is never a
// refusal.
var ErrUnconfirmed = errors.New("chat_start_unconfirmed")

// ErrUnanswered reports a port that returned neither a value nor an error. It
// is reported only before admission, so nothing was admitted.
var ErrUnanswered = errors.New("chat_start_port_unanswered")

// errNoConsent reports a start composed without consent: no model is captured.
var errNoConsent = errors.New("chat_model_capture_invalid")

// Start resolves the captured model configuration, mints the private approval,
// and then admits the ordinary conversation. There is no Computer admission,
// browser IO or separate grant registry. The order is fixed: nothing is admitted
// unless every earlier step succeeded.
func (s *Service) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	capture, err := s.resolver.Resolve(cmd.Policy, cmd.Request, cmd.Profiles, cmd.PrincipalKey)
	if err != nil {
		return nil, &Failure{Stage: Resolving, Err: err}
	}
	if capture == nil {
		return nil, ErrUnanswered
	}
	owner, err := s.owners.Open(cmd.Scope, cmd.Clock)
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return nil, ErrUnanswered
	}
	approvalID, err := s.newID()
	if err != nil {
		return nil, err
	}
	grant, err := owner.Approve(ctx, approvalID, 0, cmd.Observation)
	if err != nil {
		return nil, &Failure{Stage: Approving, Err: err}
	}
	if grant == nil {
		return nil, ErrUnanswered
	}
	account := &Account{Approved: client.ApprovedAccount{Grant: grant, ApprovalID: approvalID}, Owner: owner}
	if s.consent == nil {
		return nil, &Failure{Stage: Capturing, Err: errNoConsent}
	}
	account.Model, err = s.consent.Capture(ctx, capability.CaptureModelCommand{Account: &account.Approved, Capture: *capture, Scope: cmd.Scope, Observation: cmd.Observation, Clock: cmd.Clock})
	if err != nil {
		return nil, &Failure{Stage: Capturing, Err: err}
	}
	// An admission without a captured model would skip the model recheck.
	if account.Model == nil {
		return nil, ErrUnanswered
	}
	if ctx.Err() != nil {
		return nil, ErrUnconfirmed
	}
	if err := cmd.Admission.Admit(ctx, *capture, account); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ErrUnconfirmed
	}
	return &StartResult{Capture: *capture}, nil
}
