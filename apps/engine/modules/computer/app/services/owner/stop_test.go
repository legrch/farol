package owner

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/tests/support/commandfixture"
)

type signal struct {
	capabilityport.OwnedCommands
	ctx context.Context
	id  string
}

func (s *signal) StopOwned(ctx context.Context, id string) (bool, error) {
	s.ctx, s.id = ctx, id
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
	if _, err := service.Stop(t.Context(), StopCommand{}); commandfixture.FailureOf(t, err).Code != "PROCESS_INPUT_INVALID" || child.ctx != nil {
		t.Fatal(err)
	}
	out, err := service.Stop(t.Context(), StopCommand{OperationID: "original"})
	if err != nil || !out.Ended || child.id != "original" || child.ctx.Err() != context.Canceled {
		t.Fatal(out, err)
	}
}
