package container

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/mapping"
)

const deliveryOperation = "00000000-0000-4000-8000-000000000003"

type deliveryStoreFixture struct {
	value        deliverydomain.Snapshot
	reads, saves int
	saveFault    string
	beforeSave   func(deliverydomain.Change)
}

func copyDeliverySnapshot(v deliverydomain.Snapshot) deliverydomain.Snapshot {
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v
}

func (s *deliveryStoreFixture) Load(context.Context) (deliverydomain.Snapshot, error) {
	s.reads++
	return copyDeliverySnapshot(s.value), nil
}

func (s *deliveryStoreFixture) CompareAndSet(_ context.Context, c deliverydomain.Change) (delivery.SaveResult, error) {
	s.saves++
	if s.beforeSave != nil {
		s.beforeSave(c)
	}
	if !reflect.DeepEqual(s.value, c.Expected) || s.saveFault == "before" {
		return delivery.SaveResult{Publication: deliverydomain.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	s.value = copyDeliverySnapshot(s.value)
	if s.saveFault == "after" {
		return delivery.SaveResult{Publication: deliverydomain.Unknown}, errors.New("lost publication")
	}
	copy := copyDeliverySnapshot(s.value)
	return delivery.SaveResult{Publication: deliverydomain.Committed, Readback: &copy}, nil
}

// deliveryRoot is the composed delivery owner over its mutation owner. The
// folder commands reach it in process: it has no wire route of its own.
type deliveryRoot struct {
	owner     *delivery.Capability
	mutations *SettingsMutationIngress
}

func (s deliveryRoot) apply(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (delivery.Offer, error) {
	edits := make([]state.TextEdit, len(in.Edits))
	for i, edit := range in.Edits {
		edits[i] = state.TextEdit{OldText: edit.OldText, NewText: edit.NewText}
	}
	out, err := s.owner.Apply(ctx, delivery.ApplyCommand{OperationID: operation, WorkspaceID: in.WorkspaceId,
		Publication: mapping.PublicationFromWire(in.Publication),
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

func (s deliveryLoadFault) Load(context.Context) (deliverydomain.Snapshot, error) {
	s.reads++
	return deliverydomain.Snapshot{}, s.err
}

// withDeliveryStore recomposes a runtime's still unused delivery owner over a
// controlled store: the fixtures have no desktop Settings responder.
func withDeliveryStore(t *testing.T, runtime *container, store delivery.Store) {
	t.Helper()
	owner, err := newSettingsDelivery(viewMutations(runtime.computer().mutations), store)
	if err != nil {
		t.Fatal(err)
	}
	runtime.computer().settingsDelivery = owner
}
