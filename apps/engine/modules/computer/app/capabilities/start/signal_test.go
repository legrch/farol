package start

import (
	"context"
	"sync"
	"testing"

	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func TestSleepAndTheOwnerExpireAnObservation(t *testing.T) {
	for _, event := range []capabilityport.ConnectionEvent{capabilityport.ConnectionSuspended, capabilityport.ConnectionStopping, capabilityport.ConnectionClosed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		signal(t, s, event)
		if reports := observe(t, s); len(reports) != 0 || samples(w) != 0 {
			t.Fatal(event, reports, w.calls())
		}
	}
	// An event during the sample ends what it saw before it acts.
	for _, event := range []capabilityport.ConnectionEvent{capabilityport.ConnectionSuspended, capabilityport.ConnectionChanging} {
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
	if free := targetSlot.Claim(); free == nil {
		t.Fatal("a new slot is held")
	}
	last := connector.Session{
		Binding: identity.Binding{RuntimeID: "r"},
		Open:    true,
	}
	s := New(Deps{
		Slot:    targetSlot,
		Session: lastSession{last: last},
		Tunnel: quietTunnel{state: tunnel.State{
			Running:           true,
			RuntimeGeneration: "r",
		}},
	})
	if held := s.State(); held != (connector.Process{
		Running: true,
		Runtime: "r",
		Session: last,
	}) {
		t.Fatalf("%+v", held)
	}
	// Every event reaches the supervision, and a closed one checks nothing.
	for event := capabilityport.ConnectionSuspended; event <= capabilityport.ConnectionAbandoned; event++ {
		s.Signal(ctx, event)
	}
	if !s.supervision.Closed() || !s.abandoned || s.closes != 1 {
		t.Fatal(s.supervision.Closed(), s.abandoned, s.closes)
	}
	if reports := s.Observe(ctx); len(reports) != 0 {
		t.Fatal(reports)
	}
}
