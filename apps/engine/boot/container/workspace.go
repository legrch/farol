package container

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// WriteOwner gives the writes of one root their owner, with this process's locks
// and identifiers.
func WriteOwner(base mutationcap.Dependencies, grant func(string) error, claims *claimcap.Capability) (*ownercap.Capability, error) {
	base.Gate = func() gate.Gate { return &sync.Mutex{} }
	return ownercap.New(ownercap.Dependencies{Root: base, Claim: grant, Claims: claims, Valid: envelope.ValidID, NewID: envelope.NewID})
}

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(transfer func(capability.HandoffSlot) *handoffsvc.Service, parts *rootcap.Parts[map[string]envelope.Method]) invocation.Group {
	return bind.Handoff(transfer(capability.HandoffSlot{Project: approvalpeer.Project(approvalct.New(parts.Route)), Read: parts.LendRead, Published: connectorcap.Lent{Owner: parts.Owner, Unavailable: workspacedomain.Unavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *computerOwners) supportOver(log computercapability.RetainedLog) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidencesvc.New(evidencesvc.Dependencies{Log: log,
			Settings: o.settings, Files: evidencerepo.File{}, Timers: systemclock.System{}}))
	}
}
