package turn

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Start resolves the captured model configuration, mints the private approval,
// captures the model under it and then admits the ordinary conversation. There is
// no Computer admission, browser IO or separate grant registry. The order is
// fixed: nothing is admitted unless every earlier step succeeded. The claim and
// the whole sequence share one critical section.
func (c *Capability) Start(ctx context.Context, asked capabilityport.TurnStart) (*capabilityport.StartedTurn, error) {
	c.parts.Gate.Lock()
	defer c.parts.Gate.Unlock()
	if err := c.claim(ctx, asked.OperationID); err != nil {
		return nil, err
	}
	capture, err := c.parts.Resolver.Resolve(capabilityport.ResolveParams{
		Policy:    asked.Policy,
		Requested: asked.Request,
		Profiles:  asked.Profiles,
		AccountID: asked.Observation.PrincipalKey,
	})
	if err != nil {
		return nil, &domain.TurnRefusal{
			Code: err.Error(),
			Err:  err,
		}
	}
	if capture == nil {
		return nil, unanswered()
	}
	principal, err := c.approve(ctx, asked, *capture)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errUnconfirmed
	}
	resolution := capture.Resolution
	resolution.Resolved = capture.Selection
	handle, binding, err := c.admit(ctx, capabilityport.NewTurn{
		OperationID: asked.OperationID,
		SessionID:   asked.SessionID,
		Prompt:      asked.Prompt,
		Required:    capture.Required,
		Selection:   capture.Selection,
		Resolution:  resolution,
	}, principal)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errUnconfirmed
	}
	return &capabilityport.StartedTurn{
		Handle:  handle,
		Binding: binding,
		Capture: *capture,
	}, nil
}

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
func (c *Capability) approve(ctx context.Context, asked capabilityport.TurnStart, capture selection.Capture) (*approved, error) {
	scope := account.Scope{
		ProfileID:         c.parts.ProfileID,
		BackendGeneration: c.parts.BackendGeneration,
		OwnerID:           c.parts.OwnerID,
		SessionID:         asked.SessionID,
	}
	owner, err := c.parts.Owners.Open(capabilityport.OpenParams{
		Scope: scope,
		Clock: c.parts.Clock,
	})
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return nil, unanswered()
	}
	approvalID, err := c.parts.IDs.NewID()
	if err != nil {
		return nil, err
	}
	grant, err := owner.Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       approvalID,
		ExpectedRevision: 0,
		Observation:      asked.Observation,
	})
	if err != nil {
		var code domain.ApprovalCode
		if errors.As(err, &code) {
			return nil, &domain.TurnRefusal{
				Code: string(code),
				Err:  err,
			}
		}
		return nil, err
	}
	if grant == nil {
		return nil, unanswered()
	}
	out := &approved{account: capabilityport.ApprovedAccount{
		Grant:      grant,
		ApprovalID: approvalID,
	}}
	out.model, err = c.parts.Consent.Capture(ctx, capabilityport.CaptureModelParams{
		Account:     &out.account,
		Capture:     capture,
		Scope:       scope,
		Observation: asked.Observation,
		Clock:       c.parts.Clock,
	})
	if err != nil {
		return nil, &domain.TurnRefusal{
			Code: "chat_start_model_capture_invalid",
			Err:  err,
		}
	}
	// An admission without a captured model would skip the model recheck.
	if out.model == nil {
		return nil, unanswered()
	}
	return out, nil
}

func unanswered() error {
	return &domain.TurnRefusal{
		Code: errUnanswered.Error(),
		Err:  errUnanswered,
	}
}
