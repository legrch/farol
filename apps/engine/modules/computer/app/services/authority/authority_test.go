package authority

import (
	"fmt"
	"sync"
	"testing"

	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
)

// world is the desktop as a hold asks it, beside the real slot.
type world struct {
	capabilityport.Admissions
	closed bool
}

func (w *world) Facts() host.Facts { return host.Facts{Closed: w.closed} }

func open(t *testing.T) (*Service, *world) {
	t.Helper()
	w, ids := &world{}, 0
	return New(Deps{
		Desktop: w,
		Slot:    slotcap.New(&sync.Mutex{}),
		Timers:  connectorclient.Holds{},
		IDs:     freshIDs(func() string { ids++; return fmt.Sprintf("id-%d", ids) }),
	}), w
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}
