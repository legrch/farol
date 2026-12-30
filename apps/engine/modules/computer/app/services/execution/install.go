package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Admission uses the same store for the returned access and the route.
// The intent owner installs the route only inside its commit.
func Admission(holder *Holder, access func() repo.AccessRepository, native func() store.Files, clock port.Clock, refuse func(error) error) func(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
	return func(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
		held := access()
		route, err := NewRoute(held, current, Ceiling{Participant: participant, Approval: approval}, native(), clock)
		if err != nil {
			return computercapability.IntentRoute{}, refuse(err)
		}
		return computercapability.IntentRoute{Access: held, Issuer: Borrow(route.Issuer), Clock: route.Clock, Install: func() { holder.Install(route) }}, nil
	}
}

// AdmitExecution keeps an absent lease out of the capability on refusal.
func (route *Route) AdmitExecution(ctx context.Context, kind authority.Capability) (computercapability.Execution, error) {
	lease, err := route.Admit(ctx, kind)
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// ForSlot fixes the route to the participant and approval of the same slot.
func ForSlot(seal connectordomain.ExecutionCeiling) Ceiling {
	return Ceiling{Participant: seal.Participant, Approval: seal.Approval}
}
