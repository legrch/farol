package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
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

// Start admits the turn of an owner-confirmed account. A *turn.Refusal is known to
// have admitted nothing; every other error leaves that unknown.
func (s *Service) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	started, err := s.parts.Turns.Start(ctx, capability.TurnStart{OperationID: cmd.OperationID, SessionID: cmd.SessionID, Prompt: cmd.Prompt, Policy: cmd.Policy, Request: cmd.Request, Profiles: cmd.Profiles, Observation: cmd.Observation})
	if err != nil {
		return nil, err
	}
	return &StartResult{Handle: started.Handle, Binding: started.Binding, Capture: started.Capture}, nil
}
