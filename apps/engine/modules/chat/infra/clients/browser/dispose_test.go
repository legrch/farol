package browser

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

func TestDisposePreservesUnknownAndRefusesACrossedReply(t *testing.T) {
	for _, fault := range []string{"binding", "code", "unknown"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd bridge.Command) (bridge.Reply, error) {
				r := cmd.(bridge.DisposeCommand)
				reply := bridge.DisposedReply{Lease: r.Lease, Confirmed: false}
				if fault == "binding" {
					reply.Lease.SlotGeneration++
				}
				if fault == "code" {
					reply.Code = "raw error"
				}
				return reply, nil
			}
			reply, err := a.Dispose(client.DisposeRequest{Lease: leaseFixture(), DeadlineMillis: deadline})
			if fault == "unknown" {
				if err != nil || reply.Confirmed {
					t.Fatal("unconfirmed dispose became cleanup")
				}
			} else if reply != nil || err != Unsettled {
				t.Fatal("crossed dispose accepted")
			}
			if len(e.calls) != 1 {
				t.Fatal("dispose retried")
			}
		})
	}
}
