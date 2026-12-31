package browser

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

func TestCancelPreservesUnknownAndRefusesACrossedReply(t *testing.T) {
	for _, fault := range []string{"binding", "code", "unknown"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.CancelCommand)
				reply := bridge.CancelledReply{Binding: r.Binding, Status: "unknown"}
				if fault == "binding" {
					reply.Binding.DocumentGeneration++
				}
				if fault == "code" {
					reply.Code = "raw error"
				}
				return reply, nil
			}
			reply, err := a.Cancel(client.CancelRequest{Binding: bindingFixture(), DeadlineMillis: deadline})
			if fault == "unknown" {
				if err != nil || reply.Status != client.CancelUnknown {
					t.Fatal("cancel unknown fabricated terminal")
				}
			} else if reply != nil || err != Unsettled {
				t.Fatal("crossed cancel accepted")
			}
			if len(e.calls) != 1 {
				t.Fatal("cancel retried")
			}
		})
	}
}
