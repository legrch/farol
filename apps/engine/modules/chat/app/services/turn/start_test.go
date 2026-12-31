package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestAStartReachesTheOwnerWhole(t *testing.T) {
	cmd := StartCommand{OperationID: "operation", SessionID: "session", Prompt: "prompt", Policy: domainselection.TaskPolicy{}, Request: domainselection.ModelRequest{}, Profiles: []domainselection.BrowserProfile{{}}, Observation: approval.AccountObservation{PrincipalKey: "principal"}}
	asked := capability.TurnStart{OperationID: "operation", SessionID: "session", Prompt: "prompt", Policy: cmd.Policy, Request: cmd.Request, Profiles: cmd.Profiles, Observation: cmd.Observation}
	passes(t, func(s *Service, ctx context.Context) (*StartResult, error) { return s.Start(ctx, cmd) },
		[]any{"start", asked}, &StartResult{Handle: "handle", Binding: binding})
}
