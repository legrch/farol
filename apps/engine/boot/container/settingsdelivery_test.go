package container

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

const deliveryOperation = "00000000-0000-4000-8000-000000000003"

type deliveryStoreFixture struct {
	value        delivery.Snapshot
	reads, saves int
	saveFault    string
	beforeSave   func(delivery.Change)
}

func copyDeliverySnapshot(v delivery.Snapshot) delivery.Snapshot {
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v
}

func (s *deliveryStoreFixture) Load(context.Context) (delivery.Snapshot, error) {
	s.reads++
	return copyDeliverySnapshot(s.value), nil
}

func (s *deliveryStoreFixture) CompareAndSet(_ context.Context, c delivery.Change) (delivery.SaveResult, error) {
	s.saves++
	if s.beforeSave != nil {
		s.beforeSave(c)
	}
	if !reflect.DeepEqual(s.value, c.Expected) || s.saveFault == "before" {
		return delivery.SaveResult{Publication: delivery.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	s.value = copyDeliverySnapshot(s.value)
	if s.saveFault == "after" {
		return delivery.SaveResult{Publication: delivery.PublicationUnknown}, errors.New("lost publication")
	}
	copy := copyDeliverySnapshot(s.value)
	return delivery.SaveResult{Publication: delivery.Committed, Readback: &copy}, nil
}

// deliveryRoot is the composed delivery owner over its mutation owner. The
// folder commands reach it in process: it has no wire route of its own.
type deliveryRoot struct {
	owner     *delivery.Delivery
	mutations *SettingsMutationIngress
}

func (s deliveryRoot) apply(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (delivery.Offer, error) {
	edits := make([]delivery.TextEdit, len(in.Edits))
	for i, edit := range in.Edits {
		edits[i] = delivery.TextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	out, err := s.owner.Apply(ctx, delivery.ApplyCommand{OperationID: operation, WorkspaceID: in.WorkspaceId,
		Publication: connectordesktop.PublicationFromWire(in.Publication),
		Operation:   delivery.Edit{RelativePath: in.RelativePath, ExpectedSHA256: in.ExpectedSHA256, Edits: edits}})
	if err != nil {
		return delivery.Offer{}, err
	}
	return out.Offer, nil
}

func (s deliveryRoot) observe(ctx context.Context, pending delivery.Pending) (delivery.Offer, error) {
	out, err := s.owner.Observe(ctx, delivery.ObserveCommand{Pending: pending})
	if err != nil {
		return delivery.Offer{}, err
	}
	return out.Offer, nil
}

func (s deliveryRoot) acknowledge(ctx context.Context, receipt string, pending delivery.Pending) error {
	_, err := s.owner.Acknowledge(ctx, delivery.AcknowledgeCommand{ReceiptID: receipt, Pending: pending})
	return err
}

func (s deliveryRoot) freeze(ctx context.Context) error {
	_, err := s.owner.FreezeForRetirement(ctx, delivery.FreezeForRetirementCommand{})
	return err
}

// offered is an offer that carries an outcome and the ID to acknowledge it.
func offered(o delivery.Offer) bool { return o.Outcome != nil && o.ReceiptID != "" }

// deliveryLoadFault answers every Load with one failure.
type deliveryLoadFault struct {
	*deliveryStoreFixture
	err error
}

func (s deliveryLoadFault) Load(context.Context) (delivery.Snapshot, error) {
	s.reads++
	return delivery.Snapshot{}, s.err
}

// withDeliveryStore recomposes a runtime's still unused delivery owner over a
// controlled store: the fixtures have no desktop Settings responder.
func withDeliveryStore(t *testing.T, runtime *nativeRuntime, store delivery.Store) {
	t.Helper()
	owner, err := newSettingsDelivery(viewMutations(runtime.mutations), store)
	if err != nil {
		t.Fatal(err)
	}
	runtime.settingsDelivery = owner
}
