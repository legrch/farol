package connection

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
)

func TestAnEventReachesItsOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for i, event := range []service.Event{service.Sleep, service.Wake, service.Network, service.Sample} {
		answers(t, call(t, methods, "computer.connector.signal", string(event), `{"kind":"`+string(event)+`"}`), `{"status":"done"}`)
		if owner.calls[i] != (service.SignalCommand{Event: event}) {
			t.Fatal(owner.calls)
		}
	}
	if owner.reads != 0 {
		t.Fatal(owner.reads)
	}
}
