package connection

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func TestOnlyAConfirmedDisconnectIsCounted(t *testing.T) {
	w := &world{
		stop:    capabilityport.ConnectionAnswer{Status: Unknown},
		stopped: Done,
	}
	s := serve(t, w)
	s.Stop(t.Context(), StopCommand{By: connection.Owner})
	if got := s.ConfirmedStops(); got != 0 {
		t.Fatal(got)
	}
	w.stop.Status = Done
	s.Stop(t.Context(), StopCommand{By: connection.Owner})
	if got := s.ConfirmedStops(); got != 2 {
		t.Fatal(got)
	}
}
