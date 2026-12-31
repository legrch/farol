package start

import (
	"context"
	"sync"
	"testing"

	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestSleepAndTheOwnerExpireAnObservation(t *testing.T) {
	for _, event := range []capability.ConnectionEvent{capability.ConnectionSuspended, capability.ConnectionStopping, capability.ConnectionClosed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		signal(t, s, event)
		if reports := observe(t, s); len(reports) != 0 || samples(w) != 0 {
			t.Fatal(event, reports, w.calls())
		}
	}
	// An event during the sample ends what it saw before it acts.
	for _, event := range []capability.ConnectionEvent{capability.ConnectionSuspended, capability.ConnectionChanging} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["sample"] = func() { signal(t, s, event) }
		if reports := observe(t, s); len(reports) != 0 || w.called("begin-stop") {
			t.Fatal(event, reports, w.calls())
		}
	}
}

func TestTheConnectionIsAnsweredByTheStartOwner(t *testing.T) {
	ctx := context.Background()
	// The task under way is another's, so no signal looks further.
	targetSlot := slotcap.New(&sync.Mutex{})
	if _, free := targetSlot.Claim(); !free {
		t.Fatal("a new slot is held")
	}
	last := connector.Session{Binding: wire.Binding{RuntimeID: "r"}, Open: true}
	s := New(Dependencies{Slot: targetSlot, Session: lastSession{last: last}, Tunnel: quietTunnel{state: tunnel.State{Running: true, RuntimeGeneration: "r"}}})
	if held := s.State(); held != (connector.Process{Running: true, Runtime: "r", Session: last}) {
		t.Fatalf("%+v", held)
	}
	// Every event reaches the supervision, and a closed one checks nothing.
	for event := capability.ConnectionSuspended; event <= capability.ConnectionAbandoned; event++ {
		s.Signal(ctx, event)
	}
	if !s.supervision.Closed() || !s.abandoned || s.closes != 1 {
		t.Fatal(s.supervision.Closed(), s.abandoned, s.closes)
	}
	if reports := s.Observe(ctx); len(reports) != 0 {
		t.Fatal(reports)
	}
}
