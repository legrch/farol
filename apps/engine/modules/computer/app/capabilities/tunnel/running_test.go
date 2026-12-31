package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestStateAndRunningAreThoseOfAJoinedOwner(t *testing.T) {
	s := serve(t)
	told := func() (tunnel.State, bool) {
		t.Helper()
		return s.State(), s.Running()
	}
	if state, running := told(); running || state != (tunnel.State{}) {
		t.Fatal("a client without an owner")
	}
	s.owned()
	if _, running := told(); running {
		t.Fatal("running before a start")
	}
	s.owner.state = tunnel.State{Running: true}
	if state, running := told(); !running || state != s.owner.state {
		t.Fatal("the running client is not told")
	}
}
