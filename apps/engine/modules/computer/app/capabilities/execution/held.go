package execution

import (
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Holder keeps the one route an admission of a root installed, under that
// root's state gate. A wire ID selects none of it.
type Holder struct {
	// state is the state gate of the root a route is held for.
	state gate.Gate
	root  capabilityport.Uncertainty
	route *Capability // guarded by state
}

// NewHolder holds no route yet. state is the root's state gate and root reports
// the root's uncertainty with that gate held.
func NewHolder(state gate.Gate, root capabilityport.Uncertainty) *Holder {
	return &Holder{
		state: state,
		root:  root,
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
	if h.root.Unknown() || h.route == nil {
		return nil, unavailable()
	}
	return h.route, nil
}

// Routes reads the mounted repository and native files once for each admission.
type Routes struct {
	Holder *Holder
	Root   capabilityport.ExecutionRoot
	Clock  clock.Clock
}

func (r Routes) Route(p capabilityport.ComposeParams) (capabilityport.IntentRoute, error) {
	held := r.Root.Access()
	route, err := NewRoute(held, p.Current, connector.ExecutionCeiling{
		Participant: p.Participant,
		Approval:    p.Approval,
	}, r.Root.Files(), r.Clock)
	if err != nil {
		return capabilityport.IntentRoute{}, workspace.RouteFailure(err)
	}
	return capabilityport.IntentRoute{
		Access:  held,
		Issuer:  route,
		Clock:   route.Clock,
		Install: func() { r.Holder.Install(route) },
	}, nil
}

func (r Routes) Issue(p capabilityport.IssueParams) (capabilityport.IntentIssuer, error) {
	return issue(p.Access, p.Current, p.Clock, p.Participant, p.Approval)
}
