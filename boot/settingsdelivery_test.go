package boot

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/transport/desktop"
)

// The actual delivery app, root mapping and existing owner engine use controlled
// storage/native ports. These tests perform no disk/process/provider effects.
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
func deliveryFixture(t *testing.T) (*SettingsDeliveryIngress, *deliveryStoreFixture, *chatMutationJournal, *chatMutationNative, wire.SettingsDeliveryApply) {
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
	root, err := NewSettingsDeliveryIngress(m, store)
	if err != nil {
		t.Fatal(err)
	}
	return root, store, j, n, wire.SettingsDeliveryApply{DeadlineMillis: strconv.FormatInt(time.Now().Add(10*time.Second).UnixMilli(), 10), Request: in}
}
func TestSettingsDeliveryRootApplyThenExactACK(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	store.beforeSave = func(c delivery.Change) {
		if c.Next != nil && (n.calls != 0 || j.admits != 0) {
			t.Fatal("effect preceded durable pending")
		}
	}
	out, err := s.apply(context.Background(), deliveryOperation, in)
	if err != nil || out == nil || out.State != "offered" || out.ReceiptId == nil || out.Result.Phase != "completed" || *out.Retention != "durable" {
		t.Fatalf("apply %+v result=%+v err=%v native=%d engine=%+v", out, out.Result, err, n.calls, s.mutations.fixture().Records()[deliveryOperation])
	}
	if store.saves != 1 || store.value.Pending == nil || n.calls != 1 || j.admits != 1 || j.saves != 1 {
		t.Fatal("wrong effect/publication count")
	}
	if _, err = s.apply(context.Background(), deliveryOperation, in); err == nil || n.calls != 1 {
		t.Fatal("duplicate Apply")
	}
	observation, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: out.Pending})
	if err != nil || !reflect.DeepEqual(out, observation) || n.calls != 1 {
		t.Fatal("result changed or executed again")
	}
	ack := wire.SettingsDeliveryACK{ReceiptId: *out.ReceiptId, Pending: out.Pending}
	bad := ack
	bad.ReceiptId = "other"
	if _, err = s.acknowledge(context.Background(), bad); err == nil {
		t.Fatal("forged receipt")
	}
	bad = ack
	bad.Pending.SubmittedAt = "2026-10-04T00:00:00Z"
	if _, err = s.acknowledge(context.Background(), bad); err == nil {
		t.Fatal("crossed pending")
	}
	for i := 0; i < 2; i++ {
		result, err := s.acknowledge(context.Background(), ack)
		if err != nil || !result.Acknowledged {
			t.Fatalf("ack %+v %v", result, err)
		}
	}
	if store.value.Pending != nil || store.saves != 2 || n.calls != 1 {
		t.Fatal("ACK replay saved or executed")
	}
	// The desktop bridge forgets an operation once its ACK is confirmed; this
	// ingress stays the fence for a replayed Apply, observation or ACK.
	if _, err = s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) {
		t.Fatalf("Apply after ACK: %v", err)
	}
	replayed, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: out.Pending})
	if err != nil || replayed.ReceiptId == nil || *replayed.ReceiptId != *out.ReceiptId {
		t.Fatalf("observation after ACK %+v %v", replayed, err)
	}
	if result, err := s.acknowledge(context.Background(), ack); err != nil || !result.Acknowledged {
		t.Fatalf("ack replay after observation %+v %v", result, err)
	}
	if store.value.Pending != nil || store.saves != 2 || n.calls != 1 || j.admits != 1 {
		t.Fatal("replay after ACK saved or executed")
	}
	if err = s.freezeForRetirement(context.Background()); err != nil {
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
	oldReceipt := *out.ReceiptId
	store.value.Current.Generation = 4
	m, err := settingsMutationIngress(s.mutations.computer, s.mutations.dependencies)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewSettingsDeliveryIngress(m, store)
	if err != nil {
		t.Fatal(err)
	}
	got, err := restarted.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: out.Pending})
	if err != nil || got.Result.ComputerGeneration != "3" || got.Result.Phase != "completed" || *got.ReceiptId == oldReceipt {
		t.Fatalf("rejoin %+v %v", got, err)
	}
	if _, err = restarted.acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: oldReceipt, Pending: out.Pending}); err == nil {
		t.Fatal("previous lifetime receipt accepted")
	}
	if _, err = restarted.acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: *got.ReceiptId, Pending: got.Pending}); err != nil {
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
				if err == nil || out != nil || n.calls != 0 {
					t.Fatal("lost pending dispatched")
				}
			} else {
				if err != nil || out == nil {
					t.Fatalf("apply %+v result=%+v err=%v native=%d engine=%+v", out, out.Result, err, n.calls, s.mutations.fixture().Records()[deliveryOperation])
				}
				if stage == "result" && (!store.value.VerificationInvalidated || *out.Retention != "memory_only") {
					t.Fatal("unknown offered without invalidation")
				}
				if stage == "ack" {
					store.saveFault = "after"
				}
				_, err = s.acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: *out.ReceiptId, Pending: out.Pending})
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
			if err = s.freezeForRetirement(context.Background()); err == nil {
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
	store.value.Pending = &delivery.Pending{Backend: "go-owner-v2", OperationID: deliveryOperation, ProfileID: store.value.Current.ProfileID, WorkspaceID: in.Request.WorkspaceId, RelativePath: in.Request.RelativePath, ComputerGeneration: 3, BeforeSHA256: in.Request.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
	original := *settingsdesktop.PendingToWire(store.value.Pending)
	out, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: original})
	if err != nil || out.Result.Phase != "outcome_unknown" || !store.value.VerificationInvalidated || n.calls != 0 {
		t.Fatalf("missing record %+v %v", out, err)
	}
	if err = s.freezeForRetirement(context.Background()); err == nil {
		t.Fatal("missing effect retired")
	}
}
func TestSettingsDeliveryRootFramedRoutesAndDeadline(t *testing.T) {
	s, store, _, n, in := deliveryFixture(t)
	p := taskWireTestConnectMethods(t, s.Methods(), s.mutations.computer.peer)
	raw, _ := json.Marshal(in)
	out := taskWireTestData[wire.SettingsDeliveryResult](t, p.call("computer.settings.delivery.apply", deliveryOperation, string(raw)), "SettingsDeliveryResult")
	observe := wire.SettingsDeliveryObserve{DeadlineMillis: in.DeadlineMillis, Pending: out.Pending}
	raw, _ = json.Marshal(observe)
	again := taskWireTestData[wire.SettingsDeliveryResult](t, p.call("computer.settings.delivery.observe", "observe", string(raw)), "SettingsDeliveryResult")
	if *again.ReceiptId != *out.ReceiptId {
		t.Fatal("offer identity changed")
	}
	ack := wire.SettingsDeliveryACK{DeadlineMillis: in.DeadlineMillis, ReceiptId: *out.ReceiptId, Pending: out.Pending}
	raw, _ = json.Marshal(ack)
	got := taskWireTestData[wire.SettingsDeliveryACKResult](t, p.call("computer.settings.delivery.ack", "ack", string(raw)), "SettingsDeliveryACKResult")
	if !got.Acknowledged || n.calls != 1 || store.saves != 2 {
		t.Fatalf("wrong framed effect counts n=%d saves=%d result=%+v", n.calls, store.saves, out.Result)
	}
	for _, deadline := range []string{"0", strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10), "9007199254740992"} {
		in.DeadlineMillis = deadline
		raw, _ = json.Marshal(in)
		response, err := s.Methods()["computer.settings.delivery.apply"].Handle(context.Background(), desktop.Request{OperationID: "new", Body: raw})
		if err == nil && response.Status == "ok" {
			t.Fatal("invalid deadline accepted")
		}
	}
	if store.saves != 2 || n.calls != 1 {
		t.Fatal("invalid deadline reached effect")
	}
}

func deliveryPendingFixture(store *deliveryStoreFixture, in wire.SettingsDeliveryApply) delivery.Pending {
	return delivery.Pending{Backend: "go-owner-v2", OperationID: deliveryOperation, ProfileID: store.value.Current.ProfileID, WorkspaceID: in.Request.WorkspaceId, RelativePath: in.Request.RelativePath, ComputerGeneration: 3, BeforeSHA256: in.Request.ExpectedSHA256, SubmittedAt: "2026-10-04T00:00:00.123456789Z"}
}

// deliveryLoadFault answers every Load with one failure.
type deliveryLoadFault struct {
	*deliveryStoreFixture
	err error
}

func (s deliveryLoadFault) Load(context.Context) (delivery.Snapshot, error) {
	s.reads++
	return delivery.Snapshot{}, s.err
}

func TestSettingsDeliveryRootRefusesIncompleteComposition(t *testing.T) {
	s, store, _, _, _ := deliveryFixture(t)
	for name, attempt := range map[string]struct {
		mutations *SettingsMutationIngress
		store     delivery.Store
	}{
		"mutations": {nil, store},
		"computer":  {&SettingsMutationIngress{}, store},
		"store":     {s.mutations, nil},
	} {
		if root, err := NewSettingsDeliveryIngress(attempt.mutations, attempt.store); root != nil || !errors.Is(err, delivery.ErrInvalid) {
			t.Fatalf("%s: %v %v", name, root, err)
		}
	}
	var absent *SettingsDeliveryIngress
	if err := absent.freezeForRetirement(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The first Load decides for this lifetime: nothing reloads, and a refused
// initialization reserves no publication.
func TestSettingsDeliveryRootInitializationFailureIsSticky(t *testing.T) {
	lost := errors.New("lost load")
	for name, attempt := range map[string]struct {
		change func(*SettingsDeliveryIngress, *deliveryStoreFixture, wire.SettingsDeliveryApply)
		want   error
	}{
		"load": {func(s *SettingsDeliveryIngress, f *deliveryStoreFixture, _ wire.SettingsDeliveryApply) {
			s.store = deliveryLoadFault{f, lost}
		}, lost},
		"profile": {func(_ *SettingsDeliveryIngress, f *deliveryStoreFixture, _ wire.SettingsDeliveryApply) {
			f.value.Current.ProfileID = "00000000-0000-4000-8000-000000000009"
		}, delivery.ErrFenced},
		"owner": {func(_ *SettingsDeliveryIngress, f *deliveryStoreFixture, _ wire.SettingsDeliveryApply) {
			f.value.Current.OwnerID = "other"
		}, delivery.ErrFenced},
		"computer": {func(_ *SettingsDeliveryIngress, f *deliveryStoreFixture, _ wire.SettingsDeliveryApply) {
			f.value.Current.ComputerID = "00000000-0000-4000-8000-000000000009"
		}, delivery.ErrFenced},
		"retained-pending": {func(_ *SettingsDeliveryIngress, f *deliveryStoreFixture, in wire.SettingsDeliveryApply) {
			pending := deliveryPendingFixture(f, in)
			pending.Backend = "legacy"
			f.value.Pending = &pending
		}, delivery.ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			s, store, j, n, in := deliveryFixture(t)
			attempt.change(s, store, in)
			if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, attempt.want) {
				t.Fatalf("first: %v", err)
			}
			reads := store.reads
			if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, attempt.want) {
				t.Fatalf("second: %v", err)
			}
			pending := deliveryPendingFixture(store, in)
			if _, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: *settingsdesktop.PendingToWire(&pending)}); !errors.Is(err, attempt.want) {
				t.Fatalf("observe: %v", err)
			}
			if err := s.freezeForRetirement(context.Background()); !errors.Is(err, attempt.want) {
				t.Fatalf("freeze: %v", err)
			}
			if store.reads != reads || store.saves != 0 || n.calls != 0 || j.admits != 0 {
				t.Fatal("initialization repeated IO")
			}
		})
	}
}

// Order of the Apply refusals: frozen, then the replayed or full publication
// map, then initialization; a publication is reserved before the application is
// asked, so its refusal cannot be repaired under the same operation identity.
func TestSettingsDeliveryRootApplyPublicationReplayRules(t *testing.T) {
	t.Run("replayed-before-initialization", func(t *testing.T) {
		s, store, _, _, in := deliveryFixture(t)
		s.publications[deliveryOperation] = in.Request.Publication
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) || store.reads != 0 {
			t.Fatal(err, store.reads)
		}
	})
	t.Run("full", func(t *testing.T) {
		s, store, _, _, in := deliveryFixture(t)
		for i := 0; i < delivery.MaxAttempts; i++ {
			s.publications[strconv.Itoa(i)] = in.Request.Publication
		}
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) || store.reads != 0 {
			t.Fatal(err, store.reads)
		}
	})
	t.Run("unreadable-generation", func(t *testing.T) {
		s, _, _, _, in := deliveryFixture(t)
		in.Request.Publication.Generation = "x"
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrInvalid) || len(s.publications) != 0 {
			t.Fatal(err, len(s.publications))
		}
	})
	t.Run("refused-begin", func(t *testing.T) {
		s, store, _, n, in := deliveryFixture(t)
		store.value.Current.Generation = 4
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConflict) {
			t.Fatal(err)
		}
		store.value.Current.Generation = 3
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) || store.saves != 0 || n.calls != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
	})
	t.Run("not-written-pending", func(t *testing.T) {
		s, store, _, n, in := deliveryFixture(t)
		store.saveFault = "before"
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrNotWritten) || n.calls != 0 {
			t.Fatal(err)
		}
		store.saveFault = ""
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrConsumed) || n.calls != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
		if err := s.freezeForRetirement(context.Background()); err != nil {
			t.Fatal("proven refusal blocked retirement", err)
		}
	})
}

func TestSettingsDeliveryRootFreezeRefusesEveryCall(t *testing.T) {
	s, store, _, n, in := deliveryFixture(t)
	out, err := s.apply(context.Background(), deliveryOperation, in)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.freezeForRetirement(context.Background()); err != nil {
		t.Fatal(err)
	}
	reads, saves := store.reads, store.saves
	if _, err = s.apply(context.Background(), "00000000-0000-4000-8000-000000000005", in); !errors.Is(err, delivery.ErrEffectUnsettled) {
		t.Fatal("apply", err)
	}
	if _, err = s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: out.Pending}); !errors.Is(err, delivery.ErrEffectUnsettled) {
		t.Fatal("observe", err)
	}
	// ACK answers invalid, not unsettled, once frozen.
	if _, err = s.acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: *out.ReceiptId, Pending: out.Pending}); !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal("ack", err)
	}
	if store.reads != reads || store.saves != saves || n.calls != 1 {
		t.Fatal("frozen ingress performed IO")
	}
}

func TestSettingsDeliveryRootACKRefusals(t *testing.T) {
	t.Run("before-initialization", func(t *testing.T) {
		s, store, _, _, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		if _, err := s.acknowledge(context.Background(), wire.SettingsDeliveryACK{ReceiptId: "receipt", Pending: *settingsdesktop.PendingToWire(&pending)}); !errors.Is(err, delivery.ErrInvalid) || store.reads != 0 {
			t.Fatal(err, store.reads)
		}
	})
	for name, attempt := range map[string]struct {
		change func(*deliveryStoreFixture, *wire.SettingsDeliveryACK)
		want   error
	}{
		"unreadable-pending": {func(_ *deliveryStoreFixture, a *wire.SettingsDeliveryACK) { a.Pending.ComputerGeneration = "x" }, delivery.ErrInvalid},
		"replaced-pending":   {func(f *deliveryStoreFixture, _ *wire.SettingsDeliveryACK) { f.value.Pending = nil }, delivery.ErrConflict},
		"not-written":        {func(f *deliveryStoreFixture, _ *wire.SettingsDeliveryACK) { f.saveFault = "before" }, delivery.ErrNotWritten},
	} {
		t.Run(name, func(t *testing.T) {
			s, store, _, _, in := deliveryFixture(t)
			out, err := s.apply(context.Background(), deliveryOperation, in)
			if err != nil {
				t.Fatal(err)
			}
			ack := wire.SettingsDeliveryACK{ReceiptId: *out.ReceiptId, Pending: out.Pending}
			attempt.change(store, &ack)
			if result, err := s.acknowledge(context.Background(), ack); result != nil || !errors.Is(err, attempt.want) {
				t.Fatal(result, err)
			}
			if name == "not-written" {
				store.saveFault = ""
				saves := store.saves
				if _, err := s.acknowledge(context.Background(), ack); !errors.Is(err, delivery.ErrNotWritten) || store.saves != saves {
					t.Fatal("refused ACK was retried", err)
				}
			}
		})
	}
}

// The real engine never projects a prepared result, so the pending state is
// pinned over a controlled outcome port.
type deliveryPreparedOutcomes struct{ pending delivery.Pending }

func (o deliveryPreparedOutcomes) Execute(context.Context, delivery.Selection, delivery.EditRequest) (*delivery.Response, error) {
	return nil, errors.New("never executed")
}
func (o deliveryPreparedOutcomes) Observe(context.Context, delivery.Selection, delivery.Observation) (*delivery.Response, error) {
	return &delivery.Response{OperationID: o.pending.OperationID, WorkspaceID: o.pending.WorkspaceID, ComputerGeneration: o.pending.ComputerGeneration, Phase: "prepared", Publication: "durable"}, nil
}

func TestSettingsDeliveryRootPreparedOutcomeIsPendingWithoutReceipt(t *testing.T) {
	s, store, _, n, in := deliveryFixture(t)
	pending := deliveryPendingFixture(store, in)
	store.value.Pending = &pending
	var err error
	s.service, err = delivery.New(store.value.Current, store, deliveryPreparedOutcomes{pending}, s.mutations.computer.clock, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	s.initialAttempted = true
	out, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: *settingsdesktop.PendingToWire(&pending)})
	want := &wire.SettingsDeliveryResult{State: "pending", Pending: *settingsdesktop.PendingToWire(&pending)}
	if err != nil || !reflect.DeepEqual(out, want) || len(s.receipts) != 0 || store.saves != 0 || n.calls != 0 {
		t.Fatalf("prepared %+v %v", out, err)
	}
}

func TestSettingsDeliveryRootReceiptBoundAndIdentity(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		s, store, _, _, in := deliveryFixture(t)
		for i := 0; i < delivery.MaxAttempts; i++ {
			s.receipts[strconv.Itoa(i)] = &delivery.Receipt{}
		}
		if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrCapacity) || store.value.Pending == nil {
			t.Fatal(err)
		}
	})
	t.Run("crossed", func(t *testing.T) {
		s, _, _, _, in := deliveryFixture(t)
		out, err := s.apply(context.Background(), deliveryOperation, in)
		if err != nil {
			t.Fatal(err)
		}
		s.receipts[*out.ReceiptId] = &delivery.Receipt{}
		if _, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: out.Pending}); !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal(err)
		}
	})
}

func TestSettingsDeliveryRootOutcomePortRefusesCrossedSelection(t *testing.T) {
	s, _, j, n, in := deliveryFixture(t)
	s.publications[deliveryOperation] = in.Request.Publication
	computer := s.mutations.computer
	port := settingsDeliveryOutcomes{s}
	exact := delivery.Selection{OperationID: deliveryOperation, ProfileID: computer.peer.ProfileId, OwnerID: computer.ownerID, ComputerID: computer.computerID, ComputerGeneration: 3}
	for name, change := range map[string]func(*delivery.Selection){
		"operation":  func(v *delivery.Selection) { v.OperationID = "unpublished" },
		"generation": func(v *delivery.Selection) { v.ComputerGeneration = 4 },
		"profile":    func(v *delivery.Selection) { v.ProfileID = "other" },
		"owner":      func(v *delivery.Selection) { v.OwnerID = "other" },
		"computer":   func(v *delivery.Selection) { v.ComputerID = "other" },
	} {
		crossed := exact
		change(&crossed)
		if _, err := port.Execute(context.Background(), crossed, delivery.EditRequest{}); !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal("execute", name, err)
		}
		// Observation needs no live publication or current generation.
		if name == "operation" || name == "generation" {
			continue
		}
		if _, err := port.Observe(context.Background(), crossed, delivery.Observation{}); !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal("observe", name, err)
		}
	}
	if n.calls != 0 || j.admits != 0 || j.loads != 0 {
		t.Fatal("crossed selection reached the engine")
	}
}

func TestSettingsDeliveryRootResponseMapping(t *testing.T) {
	lost := errors.New("lost")
	if _, err := settingsDeliveryResponse(nil, lost); err != lost {
		t.Fatal(err)
	}
	before := strings.Repeat("a", 64)
	completed := func() *wire.ComputerSettingsMutationResponse {
		hash := before
		return &wire.ComputerSettingsMutationResponse{OperationId: deliveryOperation, WorkspaceId: "work", ComputerGeneration: "3", Phase: "completed", Publication: "durable",
			Receipt: &wire.ComputerMutationReceipt{Operation: "edit", RelativePath: "note.md", Bytes: "7", Replacements: 2, BeforeSHA256: &hash, AfterSHA256: strings.Repeat("b", 64)}}
	}
	badGeneration, badBytes := completed(), completed()
	badGeneration.ComputerGeneration = "x"
	badBytes.Receipt.Bytes = "x"
	for _, value := range []*wire.ComputerSettingsMutationResponse{nil, badGeneration, badBytes} {
		if _, err := settingsDeliveryResponse(value, nil); !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal(value, err)
		}
	}
	source := completed()
	got, err := settingsDeliveryResponse(source, nil)
	*source.Receipt.BeforeSHA256 = "changed"
	want := &delivery.Response{OperationID: deliveryOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "completed", Publication: "durable",
		Receipt: &delivery.EffectReceipt{Operation: "edit", RelativePath: "note.md", Bytes: 7, Replacements: 2, BeforeSHA256: &before, AfterSHA256: strings.Repeat("b", 64)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("completed %+v %v", got, err)
	}
	pending := delivery.Pending{OperationID: deliveryOperation, WorkspaceID: "work", RelativePath: "note.md", ComputerGeneration: 3}
	round, err := settingsDeliveryResult(got, pending)
	if err != nil || !reflect.DeepEqual(round, completed()) {
		t.Fatalf("result %+v %v", round, err)
	}
	failed := &delivery.Response{OperationID: deliveryOperation, WorkspaceID: "work", ComputerGeneration: 3, Phase: "outcome_unknown", Publication: "memory_only", Failure: &delivery.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}}
	projected, err := settingsDeliveryResult(failed, pending)
	if err != nil || projected.Failure == nil || projected.Failure.Retry != "never" || projected.Failure.Code != failed.Failure.Code || projected.Failure.Source != failed.Failure.Source {
		t.Fatalf("failure %+v %v", projected, err)
	}
	back, err := settingsDeliveryResponse(projected, nil)
	if err != nil || !reflect.DeepEqual(back, failed) {
		t.Fatalf("failure back %+v %v", back, err)
	}
	if _, err := settingsDeliveryResult(nil, pending); !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSettingsDeliveryRootStatusesAndCodes(t *testing.T) {
	for err, want := range map[error]string{
		delivery.ErrInvalid:         "refused settings_delivery_invalid",
		delivery.ErrConflict:        "refused settings_delivery_conflict",
		delivery.ErrConsumed:        "refused settings_delivery_attempt_consumed",
		delivery.ErrNotWritten:      "refused settings_delivery_not_written",
		delivery.ErrCapacity:        "refused settings_delivery_retention_full",
		delivery.ErrFenced:          "unknown settings_delivery_publication_unknown",
		delivery.ErrNotReady:        "unknown settings_delivery_result_not_ready",
		delivery.ErrEffectUnsettled: "unknown settings_delivery_effect_unsettled",
		context.DeadlineExceeded:    "unknown settings_delivery_unavailable",
	} {
		for _, value := range []error{err, errors.Join(errors.New("cause"), err)} {
			out, failed := settingsDeliveryOutcome("SettingsDeliveryResult", nil, value)
			if failed != nil || out.Status+" "+out.Code != want || out.Data != nil {
				t.Fatalf("%v: %+v %v", value, out, failed)
			}
		}
	}
	out, err := settingsDeliveryOutcome("SettingsDeliveryResult", &wire.SettingsDeliveryResult{State: "other"}, nil)
	if err != nil || out.Status != "unknown" || out.Code != "settings_delivery_result_invalid" || out.Data != nil {
		t.Fatalf("invalid result %+v %v", out, err)
	}
}

func TestSettingsDeliveryRootCallDeadline(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	at := func(d time.Duration) string { return strconv.FormatInt(time.Now().Add(d).UnixMilli(), 10) }
	for name, attempt := range map[string]struct {
		ctx      context.Context
		deadline string
	}{
		"nil-context":   {nil, at(time.Second)},
		"ended-context": {ended, at(time.Second)},
		"not-decimal":   {context.Background(), "soon"},
		"inexact":       {context.Background(), "9007199254740992"},
		"past":          {context.Background(), at(-time.Millisecond)},
		"too-far":       {context.Background(), at(16 * time.Second)},
	} {
		if call, stop, err := settingsDeliveryContext(attempt.ctx, attempt.deadline); call != nil || stop != nil || !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal(name, err)
		}
	}
	deadline := at(14 * time.Second)
	call, stop, err := settingsDeliveryContext(context.Background(), deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if until, ok := call.Deadline(); !ok || strconv.FormatInt(until.UnixMilli(), 10) != deadline {
		t.Fatal("deadline changed", until)
	}
}

func TestSettingsDeliveryRootMethodsRefuseBeforeAnyEffect(t *testing.T) {
	s, store, j, n, in := deliveryFixture(t)
	methods := s.Methods()
	pending := deliveryPendingFixture(store, in)
	soon := in.DeadlineMillis
	bodies := map[string]func(deadline string) any{
		"computer.settings.delivery.apply": func(d string) any { return wire.SettingsDeliveryApply{DeadlineMillis: d, Request: in.Request} },
		"computer.settings.delivery.observe": func(d string) any {
			return wire.SettingsDeliveryObserve{DeadlineMillis: d, Pending: *settingsdesktop.PendingToWire(&pending)}
		},
		"computer.settings.delivery.ack": func(d string) any {
			return wire.SettingsDeliveryACK{DeadlineMillis: d, ReceiptId: "00000000000000000000000000000001", Pending: *settingsdesktop.PendingToWire(&pending)}
		},
	}
	if len(methods) != len(bodies) {
		t.Fatal("method set", len(methods))
	}
	call := func(method, operation string, body []byte) string {
		t.Helper()
		out, err := methods[method].Handle(context.Background(), desktop.Request{OperationID: operation, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return out.Status + " " + out.Code
	}
	for method, body := range bodies {
		if !methods[method].Concurrent {
			t.Fatal("serialized", method)
		}
		valid, _ := json.Marshal(body(soon))
		expired, _ := json.Marshal(body("1"))
		oversized := append(append([]byte{}, valid...), []byte(strings.Repeat(" ", 512*1024))...)
		duplicate := append([]byte(`{"deadlineMillis":"1",`), valid[1:]...)
		for name, got := range map[string]string{
			"operation": call(method, "", valid),
			"oversized": call(method, "call", oversized),
			"duplicate": call(method, "call", duplicate),
			"shape":     call(method, "call", []byte(`{}`)),
			"deadline":  call(method, "call", expired),
		} {
			if got != "refused invalid_ingress_request" {
				t.Fatal(method, name, got)
			}
		}
	}
	if store.reads != 0 || store.saves != 0 || n.calls != 0 || j.admits != 0 || len(s.publications) != 0 {
		t.Fatal("refused request reached the application")
	}
	// An application refusal keeps its own code through the route.
	ack, _ := json.Marshal(bodies["computer.settings.delivery.ack"](soon))
	if got := call("computer.settings.delivery.ack", "call", ack); got != "refused settings_delivery_invalid" {
		t.Fatal(got)
	}
}

// A lifetime that only retires still owes the retained pending one exact
// observation: without it a fresh owner could prove nothing and would retire.
func TestSettingsDeliveryRootRetirementObservesRetainedPending(t *testing.T) {
	t.Run("missing-record", func(t *testing.T) {
		s, store, j, n, in := deliveryFixture(t)
		pending := deliveryPendingFixture(store, in)
		store.value.Pending = &pending
		if err := s.freezeForRetirement(context.Background()); !errors.Is(err, delivery.ErrEffectUnsettled) {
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
		m, err := settingsMutationIngress(s.mutations.computer, s.mutations.dependencies)
		if err != nil {
			t.Fatal(err)
		}
		restarted, err := NewSettingsDeliveryIngress(m, store)
		if err != nil {
			t.Fatal(err)
		}
		loads := j.loads
		if err := restarted.freezeForRetirement(context.Background()); err != nil {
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

// Freezing is permanent even when the owner never initialized.
func TestSettingsDeliveryRootFailedFreezeStaysFrozen(t *testing.T) {
	s, store, _, n, in := deliveryFixture(t)
	lost := errors.New("lost load")
	s.store = deliveryLoadFault{store, lost}
	if err := s.freezeForRetirement(context.Background()); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if _, err := s.apply(context.Background(), deliveryOperation, in); !errors.Is(err, delivery.ErrEffectUnsettled) {
		t.Fatal("apply after failed freeze", err)
	}
	pending := deliveryPendingFixture(store, in)
	if _, err := s.observe(context.Background(), wire.SettingsDeliveryObserve{Pending: *settingsdesktop.PendingToWire(&pending)}); !errors.Is(err, delivery.ErrEffectUnsettled) {
		t.Fatal("observe after failed freeze", err)
	}
	if err := s.freezeForRetirement(context.Background()); !errors.Is(err, lost) {
		t.Fatal("failure was not sticky", err)
	}
	if store.reads != 1 || n.calls != 0 {
		t.Fatal("frozen ingress performed IO")
	}
}

// deliveryDeadlines records the deadline each storage read runs under.
type deliveryDeadlines struct {
	*deliveryStoreFixture
	seen *[]time.Time
}

func (s deliveryDeadlines) Load(ctx context.Context) (delivery.Snapshot, error) {
	until, _ := ctx.Deadline()
	*s.seen = append(*s.seen, until)
	return s.deliveryStoreFixture.Load(ctx)
}

func TestSettingsDeliveryRootRoutesRunUnderTheAdvertisedDeadline(t *testing.T) {
	s, store, _, _, in := deliveryFixture(t)
	var seen []time.Time
	s.store = deliveryDeadlines{store, &seen}
	call := func(method string, body any) *desktop.Outcome {
		t.Helper()
		raw, _ := json.Marshal(body)
		out, err := s.Methods()[method].Handle(context.Background(), desktop.Request{OperationID: deliveryOperation, Body: raw})
		if err != nil || out.Status != "ok" {
			t.Fatalf("%s %+v %v", method, out, err)
		}
		return out
	}
	until := time.Now().Add(9 * time.Second).UnixMilli()
	deadline := strconv.FormatInt(until, 10)
	var applied wire.SettingsDeliveryResult
	if err := json.Unmarshal(call("computer.settings.delivery.apply", wire.SettingsDeliveryApply{DeadlineMillis: deadline, Request: in.Request}).Data, &applied); err != nil {
		t.Fatal(err)
	}
	call("computer.settings.delivery.observe", wire.SettingsDeliveryObserve{DeadlineMillis: deadline, Pending: applied.Pending})
	call("computer.settings.delivery.ack", wire.SettingsDeliveryACK{DeadlineMillis: deadline, ReceiptId: *applied.ReceiptId, Pending: applied.Pending})
	if len(seen) == 0 {
		t.Fatal("no storage read")
	}
	for _, got := range seen {
		if got.UnixMilli() != until {
			t.Fatal("storage ran outside the advertised deadline", got)
		}
	}
}
