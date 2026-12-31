package computerroot_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The actual delivery app, desktop mapping, root composition and existing owner
// engine use controlled storage/native ports. These tests perform no disk/process/provider effects.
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

func (s *deliveryStoreFixture) CompareAndSet(_ context.Context, c deliverydomain.Change) (deliverydomain.Saved, error) {
	s.saves++
	if s.beforeSave != nil {
		s.beforeSave(c)
	}
	if !reflect.DeepEqual(s.value, c.Expected) || s.saveFault == "before" {
		return deliverydomain.Saved{Publication: deliverydomain.NotWritten}, nil
	}
	s.value.Revision++
	s.value.Pending = c.Next
	s.value.VerificationInvalidated = s.value.VerificationInvalidated || c.InvalidateVerification
	s.value = copyDeliverySnapshot(s.value)
	if s.saveFault == "after" {
		return deliverydomain.Saved{Publication: deliverydomain.Unknown}, errors.New("lost publication")
	}
	copy := copyDeliverySnapshot(s.value)
	return deliverydomain.Saved{Publication: deliverydomain.Committed, Readback: &copy}, nil
}

// deliveryRoot is the composed delivery owner over its mutation owner. The
// folder commands reach it in process: it has no wire route of its own.
type deliveryRoot struct {
	owner     *delivery.Capability
	mutations *SettingsMutationIngress
}

// apply asks the delivery for one edit at the generation of the request's
// publication, which the delivery reads itself.
func (s deliveryRoot) apply(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (capability.FolderOffer, error) {
	generation, err := strconv.ParseUint(in.Publication.Generation, 10, 64)
	if err != nil {
		return capability.FolderOffer{}, err
	}
	return offerOf(s.owner.Apply(ctx, capability.FolderEdit{OperationID: operation, Generation: generation, WorkspaceID: in.WorkspaceId,
		RelativePath: in.RelativePath, BeforeSHA256: in.ExpectedSHA256, OldText: in.Edits[0].OldText, NewText: in.Edits[0].NewText}))
}

func (s deliveryRoot) observe(ctx context.Context, pending folder.Pending) (capability.FolderOffer, error) {
	return offerOf(s.owner.Observe(ctx, pending))
}

func (s deliveryRoot) acknowledge(ctx context.Context, receipt string, pending folder.Pending) error {
	return s.owner.Acknowledge(ctx, capability.FolderReceipt{ID: receipt, Pending: pending})
}

// offerOf is the offer of a call, the zero one of a refused one.
func offerOf(offer *capability.FolderOffer, err error) (capability.FolderOffer, error) {
	if err != nil {
		return capability.FolderOffer{}, err
	}
	return *offer, nil
}

// pendingOf is a stored pending edit as the folder commands name it.
func pendingOf(p deliverydomain.Pending) folder.Pending {
	return folder.Pending{Backend: p.Backend, OperationID: p.OperationID, ProfileID: p.ProfileID, WorkspaceID: p.WorkspaceID,
		RelativePath: p.RelativePath, BeforeSHA256: p.BeforeSHA256, SubmittedAt: p.SubmittedAt, ComputerGeneration: p.ComputerGeneration}
}

func (s deliveryRoot) freeze(ctx context.Context) error { return s.owner.FreezeForRetirement(ctx) }

func composeDelivery(mutations *SettingsMutationIngress, store repo.DeliveryStore) (deliveryRoot, error) {
	owner, err := newSettingsDelivery(mutations, store, mutations.computer.root)
	return deliveryRoot{owner, mutations}, err
}

// offered is an offer that carries an outcome and the ID to acknowledge it.
func offered(o capability.FolderOffer) bool { return o.Phase != "" && o.Receipt.ID != "" }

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
	store := &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 8, Current: deliverydomain.Identity{ProfileID: m.computer.peer.ProfileId, OwnerID: m.computer.ownerID, ComputerID: m.computer.computerID, Generation: 3}}}
	root, err := composeDelivery(m, store)
	if err != nil {
		t.Fatal(err)
	}
	return root, store, j, n, in
}

func TestSettingsDeliveryRootApplyThenExactACK(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	ctx := context.Background()
	store.beforeSave = func(c deliverydomain.Change) {
		if c.Next != nil && (n.calls != 0 || j.admits != 0) {
			t.Fatal("effect preceded durable pending")
		}
	}
	out, err := s.apply(ctx, deliveryOperation, in)
	if err != nil || !offered(out) || out.Phase != "completed" || out.Retention != "durable" {
		t.Fatalf("apply %+v result=%+v err=%v native=%d engine=%+v", out, out.Written, err, n.calls, deliveryRecord(s.mutations))
	}
	if store.saves != 1 || store.value.Pending == nil || n.calls != 1 || j.admits != 1 || j.saves != 1 {
		t.Fatal("wrong effect/publication count")
	}
	if _, err = s.apply(ctx, deliveryOperation, in); err == nil || n.calls != 1 {
		t.Fatal("duplicate Apply")
	}
	observation, err := s.observe(ctx, out.Receipt.Pending)
	if err != nil || !reflect.DeepEqual(out, observation) || n.calls != 1 {
		t.Fatal("result changed or executed again")
	}
	if err = s.acknowledge(ctx, "other", out.Receipt.Pending); err == nil {
		t.Fatal("forged receipt")
	}
	crossed := out.Receipt.Pending
	crossed.SubmittedAt = "2026-10-04T00:00:00Z"
	if err = s.acknowledge(ctx, out.Receipt.ID, crossed); err == nil {
		t.Fatal("crossed pending")
	}
	for i := 0; i < 2; i++ {
		if err := s.acknowledge(ctx, out.Receipt.ID, out.Receipt.Pending); err != nil {
			t.Fatal("ack", err)
		}
	}
	if store.value.Pending != nil || store.saves != 2 || n.calls != 1 {
		t.Fatal("ACK replay saved or executed")
	}
	// The desktop forgets an operation once its ACK is confirmed; this owner
	// stays the fence for a replayed Apply, observation or ACK.
	if _, err = s.apply(ctx, deliveryOperation, in); err == nil || err.Error() != "settings_delivery_attempt_consumed" {
		t.Fatalf("Apply after ACK: %v", err)
	}
	replayed, err := s.observe(ctx, out.Receipt.Pending)
	if err != nil || replayed.Receipt.ID != out.Receipt.ID {
		t.Fatalf("observation after ACK %+v %v", replayed, err)
	}
	if err := s.acknowledge(ctx, out.Receipt.ID, out.Receipt.Pending); err != nil {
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
				if err == nil || out.Receipt.ID != "" || n.calls != 0 {
					t.Fatal("lost pending dispatched")
				}
			} else {
				if err != nil || !offered(out) {
					t.Fatalf("apply %+v err=%v native=%d engine=%+v", out, err, n.calls, deliveryRecord(s.mutations))
				}
				if stage == "result" && (!store.value.VerificationInvalidated || out.Retention != "memory_only") {
					t.Fatal("unknown offered without invalidation")
				}
				if stage == "ack" {
					store.saveFault = "after"
				}
				err = s.acknowledge(context.Background(), out.Receipt.ID, out.Receipt.Pending)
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
	out, err := s.observe(context.Background(), pendingOf(pending))
	if err != nil || out.Phase != "outcome_unknown" || !store.value.VerificationInvalidated || n.calls != 0 {
		t.Fatalf("missing record %+v %v", out, err)
	}
	if err = s.freeze(context.Background()); err == nil {
		t.Fatal("missing effect retired")
	}
}

// deliveryRecord is what the ledger shows of the delivery's edit.
func deliveryRecord(s *SettingsMutationIngress) ledgerOperation {
	record, _ := ledgerRecord(s, deliveryOperation)
	return record
}

func deliveryPendingFixture(store *deliveryStoreFixture, in wire.ComputerSettingsEditRequest) deliverydomain.Pending {
	return deliverydomain.Pending{Backend: "go-owner-v2", OperationID: deliveryOperation, ProfileID: store.value.Current.ProfileID, WorkspaceID: in.WorkspaceId, RelativePath: in.RelativePath, ComputerGeneration: 3, BeforeSHA256: in.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
}

func TestSettingsDeliveryRootRefusesIncompleteComposition(t *testing.T) {
	s, store, j, n, _ := deliveryFixture(t)
	rootless := withLedger(&SettingsMutationIngress{})
	*rootless.held = mutationcap.Dependencies{}
	for name, attempt := range map[string]struct {
		mutations   *SettingsMutationIngress
		store       repo.DeliveryStore
		publication capability.FolderPublication
	}{
		"mutations":   {nil, store, s.mutations.computer.root},
		"computer":    {rootless, store, s.mutations.computer.root},
		"store":       {s.mutations, nil, s.mutations.computer.root},
		"publication": {s.mutations, store, nil},
	} {
		if owner, err := newSettingsDelivery(attempt.mutations, attempt.store, attempt.publication); owner != nil || err == nil || err.Error() != "settings_delivery_invalid" {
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
		if _, err := s.apply(context.Background(), deliveryOperation, in); err != nil {
			t.Fatal(err)
		}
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
		if j.loads == loads || n.calls != 1 || j.admits != 1 || j.saves != 1 || store.saves != 1 {
			t.Fatal("reconciliation repeated or skipped", j.loads, n.calls, j.admits, j.saves, store.saves)
		}
	})
	t.Run("apply", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		pending.OperationID = "00000000-0000-4000-8000-000000000006"
		store.value.Pending = &pending
		if _, err := s.apply(context.Background(), deliveryOperation, in); err == nil || err.Error() != "settings_delivery_effect_unsettled" {
			t.Fatal("a second edit over an unsettled pending", err)
		}
		if store.saves != 0 || n.calls != 0 || j.admits != 0 {
			t.Fatal("retained pending permitted an edit")
		}
	})
}
