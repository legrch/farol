package connection

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func TestARefusedDisconnectStillCounts(t *testing.T) {
	s := serve(t, &world{stop: capabilityport.ConnectionAnswer{Status: Refused}})
	before := s.OwnerStops()
	s.Stop(t.Context(), StopCommand{By: connection.Owner})
	if got := s.OwnerStops(); got != before+1 {
		t.Fatal(got)
	}
}
