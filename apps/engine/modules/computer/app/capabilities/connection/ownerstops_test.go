package connection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func TestARefusedDisconnectStillCounts(t *testing.T) {
	s := serve(t, &world{stop: capability.ConnectionAnswer{Status: Refused}})
	before := s.OwnerStops()
	s.Stop(t.Context(), StopCommand{By: connectiondomain.Owner})
	if got := s.OwnerStops(); got != before+1 {
		t.Fatal(got)
	}
}
