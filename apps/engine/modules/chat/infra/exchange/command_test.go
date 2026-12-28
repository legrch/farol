package exchange

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

func TestEveryCommandHasItsLeaseAndDeadline(t *testing.T) {
	lease := bridge.Lease{Identity: bridge.Identity{ProfileID: "profile", TurnGeneration: 11}, BackendGeneration: "backend", SlotOrdinal: 3, SlotGeneration: 12}
	binding := bridge.Binding{Lease: lease, ViewID: "view"}
	for i, command := range []bridge.Command{
		bridge.PrepareCommand{Lease: lease, DeadlineMillis: 101},
		bridge.VerifySendCommand{Binding: binding, DeadlineMillis: 102},
		bridge.SendCommand{Binding: binding, DeadlineMillis: 103},
		bridge.ObserveCommand{Binding: binding, DeadlineMillis: 104},
		bridge.CancelCommand{Binding: binding, DeadlineMillis: 105},
		bridge.DisposeCommand{Lease: lease, DeadlineMillis: 106},
	} {
		if got, deadline, ok := bounds(command); !ok || got != lease || deadline != uint64(101+i) {
			t.Fatalf("%T: %v %d %t", command, got, deadline, ok)
		}
	}
	if _, _, ok := bounds(nil); ok {
		t.Fatal("no command has a lease")
	}
}
