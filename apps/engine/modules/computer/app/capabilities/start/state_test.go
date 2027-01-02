package start

import (
	"context"
	"sync"
	"testing"

	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func state(t *testing.T, s *Capability) connector.Process {
	t.Helper()
	return s.State()
}

func TestStateSaysWhatIsUnderWayAndWhatIsOpen(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.binding = nil
	if got := state(t, s); got != (connector.Process{}) {
		t.Fatalf("%+v", got)
	}
	var during connector.Process
	w.hooks["open"] = func() { during = state(t, s) }
	if outcome := run(t, s, connector.StartByOwner); outcome.Status != connector.RecordDone {
		t.Fatal(outcome.Code)
	}
	session := connector.Session{
		Binding: *w.binding,
		Open:    true,
	}
	if during != (connector.Process{Starting: true}) || state(t, s) != (connector.Process{
		Running: true,
		Session: session,
	}) {
		t.Fatalf("%+v %+v", during, state(t, s))
	}
	w.unresolved = true
	if got := state(t, s); !got.Unresolved || got.Unrecorded {
		t.Fatalf("%+v", got)
	}
}

// A connector that goes while it is looked at is never told with the session of
// another moment.
func TestASessionIsToldWithItsOwnTunnelAlone(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.running = true
	old := *w.binding
	next := old
	next.RuntimeID = "next"
	looks := 0
	w.hooks["tunnel-state"] = func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		switch looks++; looks {
		case 1:
			w.running, w.binding, w.ended = false, nil, connector.Session{
				Binding: old,
				Ended:   connector.EndedByLoss,
			}
		case 2, 3:
			w.running, w.binding = true, &next
		}
	}
	if got := state(t, s); got != (connector.Process{
		Running: true,
		Session: connector.Session{
			Binding: next,
			Open:    true,
		},
	}) {
		t.Fatalf("%+v", got)
	}
}

// Every way to stop the connector says why it closed the session.
func TestASessionKeepsWhyItEnded(t *testing.T) {
	ctx := context.Background()
	for want, end := range map[connector.SessionEnd]func(*world, *Capability){
		connector.EndedByOwner: func(_ *world, s *Capability) { stop(t, s, ctx, capabilityport.ConnectionStop{Owner: true}) },
		connector.EndedByQuit:  func(_ *world, s *Capability) { stop(t, s, ctx, capabilityport.ConnectionStop{}) },
		connector.EndedByChange: func(w *world, s *Capability) {
			w.reserved, w.claimed = true, true
			if result := s.Drain(ctx); result.Status != connector.RecordDone {
				t.Fatal(result)
			}
		},
	} {
		w, s := newWorld(t, "stopped")
		w.running = true
		binding := *w.binding
		end(w, s)
		if got := state(t, s); got != (connector.Process{Session: connector.Session{
			Binding: binding,
			Ended:   want,
		}}) {
			t.Fatalf("%s: %+v", want, got)
		}
	}
}

// A recovery closes the session of the lost transport as lost before it opens
// the next one.
func TestALostSessionIsToldAsLost(t *testing.T) {
	w, s, original := lost(t)
	var between connector.Process
	w.hooks["open"] = func() { between = state(t, s) }
	if result := recovery(t, s, original); result.Status != connector.RecordDone {
		t.Fatal(result.Status, result.Code)
	}
	if want := (connector.Session{
		Binding: original.Binding,
		Ended:   connector.EndedByLoss,
	}); between.Session != want || between.Running {
		t.Fatalf("%+v", between)
	}
	if after := state(t, s); !after.Session.Open || after.Session.Binding == original.Binding || after.Session.Ended != "" {
		t.Fatalf("%+v", after)
	}
}

// A runtime which nothing could record stays open in this process.
func TestARuntimeThatCouldNotBeRecordedIsUnresolved(t *testing.T) {
	_, s := newWorld(t, "stopped")
	s.lose()
	if got := state(t, s); !got.Unresolved || !got.Unrecorded || got.Running || got.Starting {
		t.Fatalf("%+v", got)
	}
}

type quietTunnel struct {
	capabilityport.StartTunnel
	state tunnel.State
}

type lastSession struct {
	capabilityport.StartSession
	last connector.Session
}

func (h lastSession) Last() connector.Session { return h.last }

func (t quietTunnel) State() tunnel.State { return t.state }

func TestStateTellsAnEndedClientFromItsOwnedGroup(t *testing.T) {
	for _, exit := range []*tunnel.Exit{nil, {}, {Exited: true}} {
		s := New(Deps{
			Slot:    slotcap.New(&sync.Mutex{}),
			Session: lastSession{},
			Tunnel: quietTunnel{state: tunnel.State{
				Running: true,
				Exit:    exit,
			}},
		})
		if got := s.State(); !got.Running || got.Ended != (exit != nil) {
			t.Fatalf("%+v: %+v", exit, got)
		}
	}
}

// A client that ended still runs for the owner of its starts, which has to settle
// it.
func TestAClientThatEndedStillRuns(t *testing.T) {
	for name, state := range map[string]tunnel.State{
		"a known end":       {Running: true, Exit: &tunnel.Exit{Exited: true}},
		"an end nobody saw": {Running: true, Exit: &tunnel.Exit{}},
	} {
		s := New(Deps{
			Session: lastSession{},
			Tunnel:  quietTunnel{state: state},
		})
		if !s.State().Running {
			t.Error(name)
		}
	}
}
