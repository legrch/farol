package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestEverySnapshotCarriesARisingRevisionAndTheStopsBeforeIt(t *testing.T) {
	s := serve(t)
	first := s.Snapshot()
	s.owned()
	s.owner.state = tunnel.State{Running: true}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	second := s.Snapshot()
	if second.Revision <= first.Revision || first.Stops != 0 || second.Stops != 1 || !second.Running {
		t.Fatal(first, second)
	}
}
