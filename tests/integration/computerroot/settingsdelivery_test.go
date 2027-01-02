package computerroot_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The actual delivery app, desktop mapping, root composition and existing owner
// engine use controlled storage/native ports. These tests perform no disk/process/provider effects.
const deliveryOperation = "00000000-0000-4000-8000-000000000003"

type deliveryStoreFixture struct {
	value      delivery.Snapshot
	reads      int
	saves      int
	saveFault  string
	beforeSave func(delivery.Change)
}

func copyDeliverySnapshot(v delivery.Snapshot) delivery.Snapshot {
	if v.Pending != nil {
		p := *v.Pending
		v.Pending = &p
	}
	return v
}

func (s *deliveryStoreFixture) LoadDelivery(context.Context) (delivery.Snapshot, error) {
	s.reads++
	return copyDeliverySnapshot(s.value), nil
}

func (s *deliveryStoreFixture) SaveDelivery(_ context.Context, c delivery.Change) (delivery.Saved, error) {
	s.saves++
	if s.beforeSave != nil {
		s.beforeSave(c)
	}
	if !reflect.DeepEqual(s.value, c.Expected) || s.saveFault == "before" {
		return delivery.Saved{Written: document.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	s.value = copyDeliverySnapshot(s.value)
	if s.saveFault == "after" {
		return delivery.Saved{Written: document.Unknown}, errors.New("lost publication")
	}
	copy := copyDeliverySnapshot(s.value)
	return delivery.Saved{
		Written:  document.Committed,
		Readback: &copy,
	}, nil
}

// deliveryRoot is the composed delivery owner over its mutation owner. The
// folder commands reach it in process: it has no wire route of its own.
type deliveryRoot struct {
	owner     *deliverycap.Capability
	mutations *SettingsMutationIngress
}

func (s deliveryRoot) observe(ctx context.Context, pending delivery.Pending) (capabilityport.FolderOffer, error) {
	return offerOf(s.owner.Observe(ctx, pending))
}

func (s deliveryRoot) acknowledge(ctx context.Context, receipt string, pending delivery.Pending) error {
	return s.owner.Acknowledge(ctx, capabilityport.FolderReceipt{
		ID:      receipt,
		Pending: pending,
	})
}

// offerOf is the offer of a call, the zero one of a refused one.
func offerOf(offer *capabilityport.FolderOffer, err error) (capabilityport.FolderOffer, error) {
	if err != nil {
		return capabilityport.FolderOffer{}, err
	}
	return *offer, nil
}

// pendingOf is a stored pending edit as the folder commands name it.
func pendingOf(p delivery.Pending) delivery.Pending {
	return delivery.Pending{
		Backend:            p.Backend,
		OperationID:        p.OperationID,
		ProfileID:          p.ProfileID,
		WorkspaceID:        p.WorkspaceID,
		RelativePath:       p.RelativePath,
		BeforeSHA256:       p.BeforeSHA256,
		SubmittedAt:        p.SubmittedAt,
		ComputerGeneration: p.ComputerGeneration,
	}
}

func (s deliveryRoot) freeze(ctx context.Context) error { return s.owner.FreezeForRetirement(ctx) }

func composeDelivery(mutations *SettingsMutationIngress, store repoport.Deliveries) (deliveryRoot, error) {
	owner, err := newSettingsDelivery(mutations, store)
	return deliveryRoot{owner, mutations}, err
}

// offered is an offer that carries an outcome and the ID to acknowledge it.
func offered(o capabilityport.FolderOffer) bool { return o.Phase != "" && o.Receipt.ID != "" }

func deliveryFixture(t *testing.T) (deliveryRoot, *deliveryStoreFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerSettingsEditRequest) {
	t.Helper()
	m, a, j, n, in := settingsEditFixture(t)
	m.computer.peer.ProfileId = "00000000-0000-4000-8000-000000000001"
	m.computer.computerID = "00000000-0000-4000-8000-000000000002"
	in.WorkspaceId = "00000000-0000-4000-8000-000000000004"
	a.approval.ComputerID = m.computer.computerID
	a.approval.Workspaces[0].WorkspaceID = in.WorkspaceId
	m.computer.clock.(*computerClockFixture).now = time.Now().Truncate(time.Millisecond)
	a.approval.ExpiresAt = m.computer.clock.Now().Add(time.Hour)
	in.Publication = m.computer.approve(a.approval)
	store := &deliveryStoreFixture{value: delivery.Snapshot{
		Revision: 8,
		Current: delivery.Identity{
			ProfileID:  m.computer.peer.ProfileId,
			OwnerID:    m.computer.ownerID,
			ComputerID: m.computer.computerID,
			Generation: 3,
		},
	}}
	root, err := composeDelivery(m, store)
	if err != nil {
		t.Fatal(err)
	}
	return root, store, j, n, in
}

func TestSettingsDeliveryRootRestoredOriginalGeneration(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	pending := deliveryPendingFixture(store, in)
	store.value.Pending = &pending
	binding := mutation.Binding{
		Identity: mutation.Identity{
			Scope:       mutation.ScopeOwnerSettings,
			OperationID: pending.OperationID,
			OwnerID:     store.value.Current.OwnerID,
			ProfileID:   pending.ProfileID,
			ComputerID:  store.value.Current.ComputerID,
		},
		WorkspaceID:        pending.WorkspaceID,
		RelativePath:       pending.RelativePath,
		ComputerGeneration: pending.ComputerGeneration,
		RequestDigest:      strings.Repeat("c", 64),
	}
	beforeHash := pending.BeforeSHA256
	record, err := mutation.Rehydrate(binding, mutation.Completed, &mutation.Receipt{
		Operation:    mutation.EditKind,
		RelativePath: binding.RelativePath,
		Bytes:        17,
		Replacements: 1,
		BeforeSHA256: &beforeHash,
		AfterSHA256:  strings.Repeat("b", 64),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	j.records = map[mutation.Identity]mutation.State{binding.Identity: *record}
	out, err := s.observe(context.Background(), pending)
	if err != nil {
		t.Fatal(err)
	}
	store.value.Current.Generation = 4
	m, err := settingsMutations(s.mutations.computer, *s.mutations.dependencies)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := composeDelivery(m, store)
	if err != nil {
		t.Fatal(err)
	}
	got, err := restarted.observe(context.Background(), out.Receipt.Pending)
	if err != nil || !offered(got) || got.Receipt.Pending.ComputerGeneration != 3 || got.Phase != "completed" || got.Receipt.ID == out.Receipt.ID {
		t.Fatalf("rejoin %+v %v", got, err)
	}
	if err = restarted.acknowledge(context.Background(), out.Receipt.ID, out.Receipt.Pending); err == nil {
		t.Fatal("previous lifetime receipt accepted")
	}
	if err = restarted.acknowledge(context.Background(), got.Receipt.ID, got.Receipt.Pending); err != nil {
		t.Fatal(err)
	}
	if n.calls != 0 || j.admits != 0 || j.saves != 0 || store.value.Pending != nil {
		t.Fatal("rejoin repeated effect")
	}
}

func deliveryPendingFixture(store *deliveryStoreFixture, in wire.ComputerSettingsEditRequest) delivery.Pending {
	return delivery.Pending{
		Backend:            "go-owner-v2",
		OperationID:        deliveryOperation,
		ProfileID:          store.value.Current.ProfileID,
		WorkspaceID:        in.WorkspaceId,
		RelativePath:       in.RelativePath,
		ComputerGeneration: 3,
		BeforeSHA256:       in.ExpectedSHA256,
		SubmittedAt:        "2026-10-04T00:00:00.123456789Z",
	}
}

func TestSettingsDeliveryRootRefusesIncompleteComposition(t *testing.T) {
	s, store, j, n, _ := deliveryFixture(t)
	rootless := withLedger(&SettingsMutationIngress{})
	*rootless.held = mutationcap.Deps{}
	for name, attempt := range map[string]struct {
		mutations *SettingsMutationIngress
		store     repoport.Deliveries
	}{
		"mutations": {nil, store},
		"computer":  {rootless, store},
		"store":     {s.mutations, nil},
	} {
		if owner, err := newSettingsDelivery(attempt.mutations, attempt.store); owner != nil || err == nil || err.Error() != "settings_delivery_invalid" {
			t.Fatalf("%s: %v %v", name, owner, err)
		}
	}
	if store.reads != 0 || store.saves != 0 || n.calls != 0 || j.admits != 0 {
		t.Fatal("a refused composition had an effect", store.reads, store.saves, n.calls, j.admits)
	}
	// Retirement of a runtime that composed no delivery owes nothing.
	if err := (deliveryRoot{}).freeze(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A lifetime that only retires still owes the retained pending one exact
// observation: without it a fresh owner could prove nothing and would retire.
func TestSettingsDeliveryRootRetirementObservesRetainedPending(t *testing.T) {
	t.Run("missing-record", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		store.value.Pending = &pending
		if err := s.freeze(context.Background()); err == nil || err.Error() != "settings_delivery_effect_unsettled" {
			t.Fatal("unobserved pending retired", err)
		}
		if store.reads == 0 || store.saves != 0 || n.calls != 0 || j.admits != 0 {
			t.Fatal("reconciliation was not observation only", store.reads, store.saves, n.calls, j.admits)
		}
	})
	t.Run("completed-record", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		store.value.Pending = &pending
		binding := mutation.Binding{
			Identity: mutation.Identity{
				Scope:       mutation.ScopeOwnerSettings,
				OperationID: pending.OperationID,
				OwnerID:     store.value.Current.OwnerID,
				ProfileID:   pending.ProfileID,
				ComputerID:  store.value.Current.ComputerID,
			},
			WorkspaceID:        pending.WorkspaceID,
			RelativePath:       pending.RelativePath,
			ComputerGeneration: pending.ComputerGeneration,
			RequestDigest:      strings.Repeat("c", 64),
		}
		beforeHash := pending.BeforeSHA256
		record, err := mutation.Rehydrate(binding, mutation.Completed, &mutation.Receipt{
			Operation:    mutation.EditKind,
			RelativePath: binding.RelativePath,
			Bytes:        17,
			Replacements: 1,
			BeforeSHA256: &beforeHash,
			AfterSHA256:  strings.Repeat("b", 64),
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		j.records = map[mutation.Identity]mutation.State{binding.Identity: *record}

		m, err := settingsMutations(s.mutations.computer, *s.mutations.dependencies)
		if err != nil {
			t.Fatal(err)
		}
		restarted, err := composeDelivery(m, store)
		if err != nil {
			t.Fatal(err)
		}
		loads := j.loads
		if err := restarted.freeze(context.Background()); err != nil {
			t.Fatal(err)
		}
		if j.loads == loads || n.calls != 0 || j.admits != 0 || j.saves != 0 || store.saves != 0 {
			t.Fatal("reconciliation repeated or skipped", j.loads, n.calls, j.admits, j.saves, store.saves)
		}
	})

}
