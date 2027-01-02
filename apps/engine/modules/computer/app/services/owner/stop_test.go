package owner

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/tests/support/commandfixture"
)

type signal struct {
	capabilityport.OwnedCommands
	ctx    context.Context
	params capabilityport.StopOwnedParams
}

func (s *signal) StopOwned(ctx context.Context, params capabilityport.StopOwnedParams) (bool, error) {
	s.ctx, s.params = ctx, params
	return true, nil
}

func TestStopChecksTheOriginalOperationAndBoundsTheWait(t *testing.T) {
	child := &signal{}
	service := New(Deps{
		Commands: child,
		Valid:    func(id string) bool { return id == "original" },
		WithTimeout: func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			if d != 10*time.Second {
				t.Fatal(d)
			}
			return context.WithTimeout(ctx, d)
		},
	})
	if _, err := service.Stop(t.Context(), StopCommand{Client: identity.ChatGPT}); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" || child.ctx != nil {
		t.Fatal(err)
	}
	out, err := service.Stop(t.Context(), StopCommand{
		Client:      identity.ClaudeLocal,
		OperationID: "original",
	})
	if err != nil || !out.Ended || child.params.OperationID != "original" || child.params.Client != identity.ClaudeLocal || child.ctx.Err() != context.Canceled {
		t.Fatal(out, err)
	}
}
