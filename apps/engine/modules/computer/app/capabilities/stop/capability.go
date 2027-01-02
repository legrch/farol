package stop

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// records is the existing protected Computer access owner.
// It retains the original operation and every intent/ACK under one lifetime
// lock. This capability does not create another journal or Settings writer.
type records interface {
	BeginStop(context.Context, journal.StopRequest) (journal.StopEntry, bool, error)
	AdvanceStop(context.Context, string, journal.StopEntry) error
	ObserveOriginalStop(context.Context, string) (journal.StopEntry, error)
	ObserveStopLedger(context.Context) (journal.StopLedger, error)
	ForgetReleasedStop(context.Context) error
}

// bootReader is read by Go before any original Stop effect. Neither wire
// input nor renderer state supplies a boot UUID.
type bootReader interface {
	Current(context.Context) (string, error)
}

type Scope struct {
	ProfileID         string
	OwnerID           string
	ComputerID        string
	BackendGeneration string
	HostLifetimeID    string
}

// Capability is the durable original-stop protocol. It records the one Stop and
// its closure and never dispatches one itself.
type Capability struct {
	store     records
	boot      bootReader
	connector capabilityport.StopConnectorEvidence
	scope     Scope
}

func New(store records, boot bootReader, connector capabilityport.StopConnectorEvidence, scope Scope) *Capability {
	return &Capability{
		store:     store,
		boot:      boot,
		connector: connector,
		scope:     scope,
	}
}

var _ capabilityport.StartStops = (*Capability)(nil)
