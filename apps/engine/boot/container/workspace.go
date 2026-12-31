package container

import (
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	taskport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/approval"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// WriteOwner gives the writes of one root their owner, with this process's locks
// and identifiers.
func WriteOwner(base mutation.Dependencies, grant func(string) error, claims *claim.Capability) (*owner.Capability, error) {
	base.Gate = func() gate.Gate { return &sync.Mutex{} }
	return owner.New(owner.Dependencies{Root: base, Claim: grant, Claims: claims, Valid: envelope.ValidID, NewID: envelope.NewID})
}

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(transfer func(taskport.HandoffSlot) *handoff.Service, parts *root.Parts[map[string]envelope.Method]) invocation.Group {
	return bind.Handoff(transfer(taskport.HandoffSlot{Project: approvalpeer.Project(approval.New(parts.Route)), Read: parts.LendRead, Published: connector.Lent{Owner: parts.Owner, Unavailable: workspace.Unavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
}

// supportOver is the support report over the connector's log and the settings
// owner, built when the methods are listed: the settings owner is composed
// after the connector.
func (o *computerOwners) supportOver(log computerport.RetainedLog) func() *evidencerpc.Server {
	return func() *evidencerpc.Server {
		return evidencerpc.New(evidence.New(evidence.Dependencies{Log: log,
			Settings: o.settings, Files: evidencerepo.File{}, Timers: systemclock.System{}}))
	}
}
