package connection

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func TestLostStopReportsTheOwnerCountAtRegistration(t *testing.T) {
	w := &world{
		stop:    capabilityport.ConnectionAnswer{Status: Done},
		stopped: Done,
	}
	s := serve(t, w)
	g := s
	s.Stop(t.Context(), StopCommand{By: connection.Owner})
	w.stop.Status = Unknown
	if got := g.StopGuide(t.Context()); got.Status != "unknown" || got.StopNumber != 1 || got.StopNumber != g.ConfirmedStops() {
		t.Fatal(got)
	}
}
