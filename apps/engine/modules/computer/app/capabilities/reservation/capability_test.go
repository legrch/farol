package reservation

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// world is every port of the reservation: what each answers, the failure a test
// gives it and what runs inside a call.
type world struct {
	capabilityport.AuthorityRecords
	capabilityport.OriginalStops
	capabilityport.Admissions
	capabilityport.AuthorityStarts
	capabilityport.AuthoritySlot

	saved    *document.Object
	failures map[string]bool
	on       map[string]func()

	closed   bool
	running  bool
	starting bool
	busy     bool
	checking bool
	claimed  bool
	pending  bool
}

func (w *world) reached(point string) {
	if run := w.on[point]; run != nil {
		delete(w.on, point)
		run()
	}
}

func (w *world) Current(context.Context) *document.Object {
	w.reached("read")
	return w.saved
}

func (w *world) Status(context.Context) (journal.StopLedger, error) {
	ledger := journal.StopLedger{}
	if w.pending {
		ledger.Entries = []journal.StopEntry{{Phase: journal.StopEffectIntent}}
	}
	w.reached("status")
	if w.failures["status"] {
		return ledger, errors.New("PORT_FAILURE")
	}
	return ledger, nil
}

func (w *world) Facts() host.Facts { return host.Facts{Closed: w.closed} }

func (w *world) State() connector.Process {
	return connector.Process{
		Running:  w.running,
		Starting: w.starting,
	}
}

func (w *world) Claim() func() {
	if w.busy || w.claimed || w.checking {
		return nil
	}
	w.claimed = true
	return func() {
		w.reached("freed")
		w.claimed = false
	}
}

func open(t *testing.T) (*Capability, *world) {
	t.Helper()
	w := &world{
		saved:    document.New(),
		failures: map[string]bool{},
		on:       map[string]func(){},
	}
	return New(Deps{
		Records: w,
		Stops:   w,
		Desktop: w,
		Starts:  w,
		Slot:    w,
	}), w
}

// A panic of a port leaves neither the authority nor the slot held, on the way
// to the reservation, at its release, and where the release of the slot panics.
func TestAPanicFreesTheReservation(t *testing.T) {
	panics := func(run func()) {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		run()
	}
	for _, point := range []string{"status", "read", "freed"} {
		s, w := open(t)
		w.on[point] = func() { panic(point) }
		panics(func() {
			release := s.ReserveKeyChange(context.Background()).Release
			release()
		})
		if point == "read" {
			// The hook of a point runs once: the publication reads again.
			w.on[point] = func() { panic(point) }
			panics(func() { _, _ = s.HoldPublication(context.Background()) })
		}
		if held := s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderStart}).Release; held == nil {
			t.Error(point, "the authority is kept")
		}
		if point != "freed" && w.claimed {
			t.Error(point, "the slot is kept")
		}
	}
}
