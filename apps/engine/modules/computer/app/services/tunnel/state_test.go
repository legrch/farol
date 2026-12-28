package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Every state says which of two is later.
func TestEveryStateCarriesARisingRevision(t *testing.T) {
	s := serve(t)
	last := uint64(0)
	for range 3 {
		s.owned()
		got := s.observe(ObserveQuery{}).State.Revision
		if got <= last {
			t.Fatal(got, last)
		}
		last = got
	}
}

func TestStateAndRunningAreThoseOfAJoinedOwner(t *testing.T) {
	var none *Service
	s := serve(t)
	told := func(s *Service) (tunnel.State, bool) {
		t.Helper()
		state, err := s.State(t.Context(), StateQuery{})
		if err != nil {
			t.Fatal(err)
		}
		running, err := s.Running(t.Context(), RunningQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return state.State, running.Running
	}
	for name, without := range map[string]*Service{"no service": none, "no owner": s.Service} {
		if state, running := told(without); running || state != (tunnel.State{}) {
			t.Fatal("a client without an owner:", name)
		}
	}
	s.owned()
	if _, running := told(s.Service); running {
		t.Fatal("running before a start")
	}
	s.owner.state = tunnel.State{Running: true}
	if state, running := told(s.Service); !running || state != s.owner.state {
		t.Fatal("the running client is not told")
	}
}
