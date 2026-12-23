package container

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
)

// The actual delivery app, desktop mapping, root composition and existing owner
// engine use controlled storage/native ports. These tests perform no disk/process/provider effects.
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
func composeDelivery(mutations *SettingsMutationIngress, store delivery.Store) (deliveryRoot, error) {
	owner, err := newSettingsDelivery(mutations, store)
	return deliveryRoot{owner, mutations}, err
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
	m.computer.known().Approval = a.approval.Clone()
	store := &deliveryStoreFixture{value: delivery.Snapshot{Revision: 8, Current: delivery.Identity{ProfileID: m.computer.peer.ProfileId, OwnerID: m.computer.ownerID, ComputerID: m.computer.computerID, Generation: 3}}}
	root, err := composeDelivery(m, store)
	if err != nil {
		t.Fatal(err)
	}
	return root, store, j, n, in
}
func TestSettingsDeliveryRootApplyThenExactACK(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	ctx := context.Background()
	store.beforeSave = func(c delivery.Change) {
		if c.Next != nil && (n.calls != 0 || j.admits != 0) {
			t.Fatal("effect preceded durable pending")
		}
	}
	out, err := s.apply(ctx, deliveryOperation, in)
	if err != nil || !offered(out) || out.Outcome.Phase != "completed" || out.Retention != delivery.Durable {
		t.Fatalf("apply %+v result=%+v err=%v native=%d engine=%+v", out, out.Outcome, err, n.calls, s.mutations.fixture().Records()[deliveryOperation])
	}
	if store.saves != 1 || store.value.Pending == nil || n.calls != 1 || j.admits != 1 || j.saves != 1 {
		t.Fatal("wrong effect/publication count")
	}
	if _, err = s.apply(ctx, deliveryOperation, in); err == nil || n.calls != 1 {
		t.Fatal("duplicate Apply")
	}
	observation, err := s.observe(ctx, out.Pending)
	if err != nil || !reflect.DeepEqual(out, observation) || n.calls != 1 {
		t.Fatal("result changed or executed again")
	}
	if err = s.acknowledge(ctx, "other", out.Pending); err == nil {
		t.Fatal("forged receipt")
	}
	crossed := out.Pending
	crossed.SubmittedAt = "2026-10-04T00:00:00Z"
	if err = s.acknowledge(ctx, out.ReceiptID, crossed); err == nil {
		t.Fatal("crossed pending")
	}
	for i := 0; i < 2; i++ {
		if err := s.acknowledge(ctx, out.ReceiptID, out.Pending); err != nil {
			t.Fatal("ack", err)
		}
	}
	if store.value.Pending != nil || store.saves != 2 || n.calls != 1 {
		t.Fatal("ACK replay saved or executed")
	}
	// The desktop forgets an operation once its ACK is confirmed; this owner
	// stays the fence for a replayed Apply, observation or ACK.
	if _, err = s.apply(ctx, deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) {
		t.Fatalf("Apply after ACK: %v", err)
	}
	replayed, err := s.observe(ctx, out.Pending)
	if err != nil || replayed.ReceiptID != out.ReceiptID {
		t.Fatalf("observation after ACK %+v %v", replayed, err)
	}
	if err := s.acknowledge(ctx, out.ReceiptID, out.Pending); err != nil {
		t.Fatalf("ack replay after observation %v", err)
	}
	if store.value.Pending != nil || store.saves != 2 || n.calls != 1 || j.admits != 1 {
		t.Fatal("replay after ACK saved or executed")
	}
	if err = s.freeze(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.mutations.freezeForRetirement(); err != nil {
		t.Fatal(err)
	}
}
func TestSettingsDeliveryRootRestoredOriginalGeneration(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	out, err := s.apply(context.Background(), deliveryOperation, in)
	if err != nil {
		t.Fatal(err)
	}
	store.value.Current.Generation = 4
	m, err := settingsMutationIngress(s.mutations.computer, *s.mutations.dependencies)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := composeDelivery(m, store)
	if err != nil {
		t.Fatal(err)
	}
	got, err := restarted.observe(context.Background(), out.Pending)
	if err != nil || !offered(got) || got.Outcome.ComputerGeneration != 3 || got.Outcome.Phase != "completed" || got.ReceiptID == out.ReceiptID {
		t.Fatalf("rejoin %+v %v", got, err)
	}
	if err = restarted.acknowledge(context.Background(), out.ReceiptID, out.Pending); err == nil {
		t.Fatal("previous lifetime receipt accepted")
	}
	if err = restarted.acknowledge(context.Background(), got.ReceiptID, got.Pending); err != nil {
		t.Fatal(err)
	}
	if n.calls != 1 || j.admits != 1 || j.saves != 1 || store.value.Pending != nil {
		t.Fatal("rejoin repeated effect")
	}
}
func TestSettingsDeliveryRootPublicationAndEffectUnknownStayFenced(t *testing.T) {
	for _, stage := range []string{"pending", "result", "ack"} {
		t.Run(stage, func(t *testing.T) {
			s, store, j, n, in := deliveryFixture(t)
			if stage == "pending" {
				store.saveFault = "after"
			}
			if stage == "result" {
				j.saveFault = "after"
			}
			out, err := s.apply(context.Background(), deliveryOperation, in)
			if stage == "pending" {
				if err == nil || out.ReceiptID != "" || n.calls != 0 {
					t.Fatal("lost pending dispatched")
				}
			} else {
				if err != nil || !offered(out) {
					t.Fatalf("apply %+v err=%v native=%d engine=%+v", out, err, n.calls, s.mutations.fixture().Records()[deliveryOperation])
				}
				if stage == "result" && (!store.value.VerificationInvalidated || out.Retention != delivery.MemoryOnly) {
					t.Fatal("unknown offered without invalidation")
				}
				if stage == "ack" {
					store.saveFault = "after"
				}
				err = s.acknowledge(context.Background(), out.ReceiptID, out.Pending)
				if stage == "ack" && err == nil {
					t.Fatal("lost ACK upgraded")
				}
			}
			store.saveFault = ""
			j.saveFault = ""
			calls, saves := n.calls, store.saves
			if _, err = s.apply(context.Background(), deliveryOperation, in); err == nil {
				t.Fatal("uncertain effect replayed")
			}
			if err = s.freeze(context.Background()); err == nil {
				t.Fatal("unknown retired")
			}
			if n.calls != calls || store.saves != saves {
				t.Fatal("fence repeated IO")
			}
		})
	}
}
func TestSettingsDeliveryRootRestoredMissingRecordNeverExecutes(t *testing.T) {
	s, store, _, n, in := deliveryFixture(t)
	pending := deliveryPendingFixture(store, in)
	store.value.Pending = &pending
	out, err := s.observe(context.Background(), pending)
	if err != nil || out.Outcome.Phase != "outcome_unknown" || !store.value.VerificationInvalidated || n.calls != 0 {
		t.Fatalf("missing record %+v %v", out, err)
	}
	if err = s.freeze(context.Background()); err == nil {
		t.Fatal("missing effect retired")
	}
}
func deliveryPendingFixture(store *deliveryStoreFixture, in wire.ComputerSettingsEditRequest) delivery.Pending {
	return delivery.Pending{Backend: "go-owner-v2", OperationID: deliveryOperation, ProfileID: store.value.Current.ProfileID, WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath, ComputerGeneration: 3, BeforeSHA256: in.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
}

func TestSettingsDeliveryRootRefusesIncompleteComposition(t *testing.T) {
	s, store, _, _, _ := deliveryFixture(t)
	for name, attempt := range map[string]struct {
		mutations *SettingsMutationIngress
		store     delivery.Store
	}{
		"mutations": {nil, store},
		"computer":  {&SettingsMutationIngress{Owner: &settingsdesktop.Owner{}}, store},
		"store":     {s.mutations, nil},
	} {
		if owner, err := newSettingsDelivery(attempt.mutations, attempt.store); owner != nil || !errors.Is(err, delivery.ErrInvalid) {
			t.Fatalf("%s: %v %v", name, owner, err)
		}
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
		if err := s.freeze(context.Background()); !errors.Is(err, delivery.ErrEffectUnsettled) {
			t.Fatal("unobserved pending retired", err)
		}
		if store.reads == 0 || store.saves != 0 || n.calls != 0 || j.admits != 0 {
			t.Fatal("reconciliation was not observation only", store.reads, store.saves, n.calls, j.admits)
		}
	})
	t.Run("completed-record", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		if _, err := s.apply(context.Background(), deliveryOperation, in); err != nil {
			t.Fatal(err)
		}
		m, err := settingsMutationIngress(s.mutations.computer, *s.mutations.dependencies)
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
		if j.loads == loads || n.calls != 1 || j.admits != 1 || j.saves != 1 || store.saves != 1 {
			t.Fatal("reconciliation repeated or skipped", j.loads, n.calls, j.admits, j.saves, store.saves)
		}
	})
	t.Run("apply", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		pending.OperationID = "00000000-0000-4000-8000-000000000006"
		store.value.Pending = &pending
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrEffectUnsettled) {
			t.Fatal("a second edit over an unsettled pending", err)
		}
		if store.saves != 0 || n.calls != 0 || j.admits != 0 {
			t.Fatal("retained pending permitted an edit")
		}
	})
}
