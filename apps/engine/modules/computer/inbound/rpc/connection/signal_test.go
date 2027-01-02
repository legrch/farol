package connection

import (
	"testing"

	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
)

func TestAnEventReachesItsOwner(t *testing.T) {
	owner := &recorder{}
	methods := served(t, owner)
	for i, event := range []connectioncap.Event{"sleep", "wake", "network", "sample"} {
		answers(t, call(t, methods, "computer.connector.signal", string(event), `{"kind":"`+string(event)+`"}`), `{"status":"done"}`)
		if owner.calls[i] != event {
			t.Fatal(owner.calls)
		}
	}
	if owner.reads != 0 {
		t.Fatal(owner.reads)
	}
}
