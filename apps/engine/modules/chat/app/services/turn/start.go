package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// StartTurnCommand is one owner-confirmed account observation and configured
// request. The trusted host calls it only after that explicit confirmation; the
// caller has validated the operation ID.
type StartTurnCommand struct {
	OperationID string
	SessionID   string
	Prompt      string
	// ConfirmedPrincipalKey is the principal the owner confirmed.
	ConfirmedPrincipalKey string
	Policy                selection.TaskPolicy
	Request               selection.ModelRequest
	Profiles              []selection.BrowserProfile
	Observation           approval.AccountObservation
}

// StartTurnResult names the admitted turn and the capture it was built from.
type StartTurnResult struct {
	Handle  string
	Binding turn.TurnBinding
	Capture selection.Capture
}

// StartTurn admits the turn of an owner-confirmed account. A *domain.TurnRefusal is known to
// have admitted nothing; every other error leaves that unknown.
func (s *Service) StartTurn(ctx context.Context, cmd StartTurnCommand) (*StartTurnResult, error) {
	if cmd.ConfirmedPrincipalKey != cmd.Observation.PrincipalKey {
		return nil, &domain.TurnRefusal{Code: "chat_start_invalid"}
	}
	started, err := s.parts.Turns.Start(ctx, capabilityport.TurnStart{
		OperationID: cmd.OperationID,
		SessionID:   cmd.SessionID,
		Prompt:      cmd.Prompt,
		Policy:      cmd.Policy,
		Request:     cmd.Request,
		Profiles:    cmd.Profiles,
		Observation: cmd.Observation,
	})
	if err != nil {
		return nil, err
	}
	return &StartTurnResult{
		Handle:  started.Handle,
		Binding: started.Binding,
		Capture: started.Capture,
	}, nil
}
