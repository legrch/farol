package boot

import (
	"context"
	"sync"

	computerport "github.com/legrch/farol/modules/computer/app/port"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/transport/desktop"
)

// newSettingsDelivery composes pending edit delivery over the sole mutation
// owner. NativeRuntime exposes this route instead of the raw owner edit methods.
func newSettingsDelivery(mutations *SettingsMutationIngress, store delivery.Store) (*delivery.Delivery, error) {
	if mutations == nil || mutations.computer == nil {
		return nil, delivery.ErrInvalid
	}
	computer := mutations.computer
	var clock computerport.Clock = computer.clock
	if clock == nil {
		clock = accessrepo.Clock{}
	}
	return delivery.NewDelivery(delivery.DeliveryDependencies{
		Identity: delivery.Identity{ProfileID: computer.peer.ProfileId, OwnerID: computer.ownerID, ComputerID: computer.computerID},
		Gate:     new(sync.Mutex), ServiceGate: new(sync.Mutex),
		Store: store, Outcomes: settingsOutcomes{mutations}, Clock: clock, NewID: desktop.NewID})
}

// settingsOutcomes reaches the existing owner engine and retained reader for
// pending edit delivery.
type settingsOutcomes struct{ mutations *SettingsMutationIngress }

func (o settingsOutcomes) Execute(ctx context.Context, selected delivery.Selection, request delivery.EditRequest) (*delivery.Response, error) {
	return settingsdesktop.ResponseFromWire(o.mutations.edit(ctx, selected.OperationID, settingsdesktop.EditToWire(request)))
}
func (o settingsOutcomes) Observe(ctx context.Context, selected delivery.Selection, request delivery.Observation) (*delivery.Response, error) {
	return settingsdesktop.ResponseFromWire(o.mutations.observe(ctx, settingsdesktop.ReadToWire(selected, request)))
}
