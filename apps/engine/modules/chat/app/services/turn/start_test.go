package turn

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestAStartReachesTheOwnerWhole(t *testing.T) {
	cmd := StartTurnCommand{
		OperationID:           "operation",
		ConfirmedPrincipalKey: "principal",
		SessionID:             "session",
		Prompt:                "prompt",
		Policy:                selection.TaskPolicy{},
		Request:               selection.ModelRequest{},
		Profiles:              []selection.BrowserProfile{{}},
		Observation:           approval.AccountObservation{PrincipalKey: "principal"},
	}
	asked := capabilityport.TurnStart{
		OperationID: "operation",
		SessionID:   "session",
		Prompt:      "prompt",
		Policy:      cmd.Policy,
		Request:     cmd.Request,
		Profiles:    cmd.Profiles,
		Observation: cmd.Observation,
	}
	passes(t, func(s *Service, ctx context.Context) (*StartTurnResult, error) { return s.StartTurn(ctx, cmd) },
		[]any{"start", asked}, &StartTurnResult{
			Handle:  "handle",
			Binding: binding,
		})
}

// An account that is not the confirmed one is refused before the owner is asked.
func TestAStartOfAnotherAccountReachesNoOwner(t *testing.T) {
	o := &owner{}
	s, err := New(Deps{Turns: o})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.StartTurn(context.Background(), StartTurnCommand{
		ConfirmedPrincipalKey: "other",
		Observation:           approval.AccountObservation{PrincipalKey: "principal"},
	})
	var refusal *domain.TurnRefusal
	if out != nil || !errors.As(err, &refusal) || refusal.Code != "chat_start_invalid" || len(o.asked) != 0 {
		t.Fatal(out, err, o.asked)
	}
}
