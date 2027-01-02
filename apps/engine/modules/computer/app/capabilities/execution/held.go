package execution

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Holder keeps the one route an admission of a root installed, under that
// root's state gate. A wire ID selects none of it.
type Holder struct {
	// state is the state gate of the root a route is held for.
	state   gate.Gate
	unknown func() bool
	route   *Capability // guarded by state
}

// NewHolder holds no route yet. state is the root's state gate and unknown reads
// the root's uncertainty with that gate held.
func NewHolder(state gate.Gate, unknown func() bool) *Holder {
	return &Holder{
		state:   state,
		unknown: unknown,
	}
}

// Install replaces the held route. It takes no gate: the caller holds the state
// gate, inside the commit of the admission that selected the route.
func (h *Holder) Install(route *Capability) {
	h.route = route
}

// Selected is the installed route of a known root, read under the state gate. An
// unknown root serves none.
func (h *Holder) Selected() (capabilityport.ReadRoute, error) {
	h.state.Lock()
	defer h.state.Unlock()
	if h.unknown() || h.route == nil {
		return nil, unavailable()
	}
	return h.route, nil
}

// Admission uses the same store for the returned access and the route.
// The intent owner installs the route only inside its commit.
func Admission(holder *Holder, access func() repoport.AccessRepository, native func() clientport.Files, now clock.Clock, refuse func(error) error) func(current peerport.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (capabilityport.IntentRoute, error) {
	return func(current peerport.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (capabilityport.IntentRoute, error) {
		held := access()
		route, err := NewRoute(held, current, connector.ExecutionCeiling{
			Participant: participant,
			Approval:    approval,
		}, native(), now)
		if err != nil {
			return capabilityport.IntentRoute{}, refuse(err)
		}
		return capabilityport.IntentRoute{
			Access:  held,
			Issuer:  route,
			Clock:   route.Clock,
			Install: func() { holder.Install(route) },
		}, nil
	}
}
