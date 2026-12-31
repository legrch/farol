package delivery

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestDeliveryApplyDispatchesOnceAndOffersOneReceipt(t *testing.T) {
	f := deliveryUnder(t)
	out, err := f.apply("one")
	if err != nil {
		t.Fatal(err)
	}
	pending := *f.store.snapshot.Pending
	want := &capability.FolderOffer{Receipt: capability.FolderReceipt{ID: "receipt-1", Pending: pendingOf(pending)},
		OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID, Phase: "completed", Retention: "durable",
		Written: &mutation.Receipt{RelativePath: "file.txt", Operation: "edit", Bytes: 12, Replacements: 1,
			BeforeSHA256: &pending.BeforeSHA256, AfterSHA256: strings.Repeat("b", 64)}}
	if !reflect.DeepEqual(out, want) || f.outcomes.executes != 1 || f.store.saves != 1 {
		t.Fatalf("%+v", out)
	}
	sent := request()
	if f.outcomes.request.Authority != published() || f.outcomes.request.WorkspaceID != sent.WorkspaceID || !reflect.DeepEqual(f.outcomes.request.Operation, sent.Operation) {
		t.Fatalf("dispatched %+v", f.outcomes.request)
	}
	if f.outcomes.selected != (mutation.SettingsSelection{OperationID: fixtureID("one"), ProfileID: f.identity.ProfileID, OwnerID: f.identity.OwnerID, ComputerID: f.identity.ComputerID, ComputerGeneration: 7}) {
		t.Fatalf("selected %+v", f.outcomes.selected)
	}
	observed, err := f.observe(pendingOf(pending))
	if err != nil || !reflect.DeepEqual(observed, want) || f.minted != 1 {
		t.Fatal("offer changed", observed, err)
	}
	crossed := pendingOf(pending)
	crossed.SubmittedAt = "2026-10-04T00:00:00Z"
	if err := f.ack("other", pendingOf(pending)); !errors.Is(err, errInvalid) {
		t.Fatal("forged receipt", err)
	}
	if err := f.ack("receipt-1", crossed); !errors.Is(err, errInvalid) {
		t.Fatal("crossed pending", err)
	}
	for range 2 {
		if err := f.ack("receipt-1", pendingOf(pending)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.apply("one"); !errors.Is(err, errConsumed) {
		t.Fatal("replayed Apply", err)
	}
	if f.store.saves != 2 || f.store.snapshot.Pending != nil || f.outcomes.executes != 1 || f.outcomes.observes != 0 {
		t.Fatal("replay saved or executed")
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
}

// Order of the Apply refusals: frozen, then the replayed or full publication
// map, then initialization; a publication is reserved before the owner of the attempts is
// asked, so its refusal cannot be repaired under the same operation identity.
func TestDeliveryApplyPublicationReplayRules(t *testing.T) {
	t.Run("replayed-before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		f.publications[fixtureID("one")] = published()
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range maxAttempts {
			f.publications[strconv.Itoa(i)] = identity.Publication{}
		}
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("unreadable-generation", func(t *testing.T) {
		f := deliveryUnder(t)
		f.publication.look = func(context.Context, uint64) (identity.Publication, error) {
			found := published()
			found.Generation = "x"
			return found, nil
		}
		if _, err := f.apply("one"); !errors.Is(err, errInvalid) || len(f.publications) != 0 {
			t.Fatal(err, len(f.publications))
		}
	})
	t.Run("refused-begin", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.snapshot.Current.Generation = 8
		if _, err := f.apply("one"); !errors.Is(err, errConflict) {
			t.Fatal(err)
		}
		f.store.snapshot.Current.Generation = 7
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.store.saves != 0 || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
	})
	t.Run("not-written-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		f.store.saveHook = func(context.Context, delivery.Change) (delivery.Saved, error) {
			return delivery.Saved{Written: document.NotWritten}, nil
		}
		if _, err := f.apply("one"); !errors.Is(err, errNotWritten) || f.outcomes.executes != 0 {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		if _, err := f.apply("one"); !errors.Is(err, errConsumed) || f.outcomes.executes != 0 {
			t.Fatal("refused Apply was repaired", err)
		}
		if err := f.freeze(); err != nil {
			t.Fatal("proven refusal blocked retirement", err)
		}
	})
}

// The edit an earlier engine lost: read as unknown, acknowledged and its folder
// checked again, it holds up neither the next edit nor retirement.
func TestDeliveryGoesOnAfterALostEdit(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	out, err := f.observe(pendingOf(pending))
	if err != nil || out.Phase != "outcome_unknown" {
		t.Fatal(out, err)
	}
	if err := f.ack(out.Receipt.ID, pendingOf(pending)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.apply("too soon"); !errors.Is(err, errEffectUnsettled) || f.outcomes.executes != 0 {
		t.Fatal("an edit before the folder's check:", err)
	}
	f.store.check(request().WorkspaceID)
	next, err := f.apply("next")
	if err != nil || next.Phase != "completed" || f.outcomes.executes != 1 ||
		f.outcomes.selected.OperationID != fixtureID("next") {
		t.Fatal(next, err)
	}
	if err := f.ack(next.Receipt.ID, next.Receipt.Pending); err != nil {
		t.Fatal(err)
	}
	if again, err := f.observe(pendingOf(pending)); err != nil || again.Phase != "outcome_unknown" {
		t.Fatal("the lost edit became known", again, err)
	}
	if err := f.freeze(); err != nil {
		t.Fatal(err)
	}
}

// A retained pending whose outcome nobody recorded refuses another edit from the
// first call on: it is observed, and nothing is saved or sent.
func TestDeliveryApplyOverARetainedPendingIsRefused(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	if _, err := f.apply("one"); !errors.Is(err, errEffectUnsettled) {
		t.Fatal("a second edit over an unsettled pending", err)
	}
	if f.outcomes.observes != 1 || f.outcomes.executes != 0 || f.store.saves != 0 {
		t.Fatal("retained pending permitted an edit", f.outcomes.observes, f.outcomes.executes, f.store.saves)
	}
}

func TestDeliveryReceiptBoundAndIdentity(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		f := deliveryUnder(t)
		for i := range maxAttempts {
			f.receipts[strconv.Itoa(i)] = &receipt{}
		}
		if _, err := f.apply("one"); !errors.Is(err, errCapacity) || f.store.snapshot.Pending == nil {
			t.Fatal(err)
		}
	})
	t.Run("crossed", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.receipts[out.Receipt.ID] = &receipt{}
		if _, err := f.observe(out.Receipt.Pending); !errors.Is(err, errInvalid) {
			t.Fatal(err)
		}
	})
	for name, refusal := range map[string]error{"unminted": errors.New("no entropy"), "empty": nil} {
		t.Run(name, func(t *testing.T) {
			f := deliveryUnder(t)
			f.mint = func() (string, error) { return "", refusal }
			if _, err := f.apply("one"); !errors.Is(err, errFenced) || len(f.receipts) != 0 {
				t.Fatal(err)
			}
		})
	}
	t.Run("collision", func(t *testing.T) {
		f := deliveryUnder(t)
		held := &receipt{}
		f.receipts["receipt-1"] = held
		if _, err := f.apply("one"); !errors.Is(err, errFenced) || f.receipts["receipt-1"] != held {
			t.Fatal(err)
		}
	})
}

// Concurrent edits are serialized by the delivery gate: one saves its pending
// edit, and the others find it.
func TestConcurrentBeginOnePending(t *testing.T) {
	f := deliveryUnder(t)
	f.dependencies.Gate = &sync.Mutex{}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan *capability.FolderOffer, 32)
	errs := make(chan error, 32)
	for i := range 32 {
		wg.Go(func() {
			out, err := f.apply(fmt.Sprintf("op-%d", i))
			results <- out
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	successes := 0
	for out := range results {
		if out != nil {
			successes++
		}
	}
	for err := range errs {
		if err != nil {
			requireError(t, err, errConflict)
		}
	}
	if successes != 1 || f.store.saves != 1 || f.store.snapshot.Pending == nil {
		t.Fatalf("successes=%d saves=%d pending=%v", successes, f.store.saves, f.store.snapshot.Pending)
	}
}

// One operation asked for concurrently is dispatched once.
func TestConcurrentApplyOfOneOperationDispatchesOnce(t *testing.T) {
	f := deliveryUnder(t)
	f.dependencies.Gate = &sync.Mutex{}
	var err error
	if f.Capability, err = New(f.dependencies); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() { _, err := f.apply("one"); errs <- err })
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		} else {
			requireError(t, err, errConsumed)
		}
	}
	if successes != 1 || f.outcomes.executes != 1 {
		t.Fatalf("successes=%d executes=%d", successes, f.outcomes.executes)
	}
}

func TestAnEditIsSentOnceOfferedAndAcknowledged(t *testing.T) {
	ctx := context.Background()
	e, port := edits(t)
	edit := capability.FolderEdit{OperationID: edited, Generation: 7, WorkspaceID: folderA, RelativePath: "a.txt",
		BeforeSHA256: strings.Repeat("a", 64), OldText: "old", NewText: "new"}
	offered, err := e.Apply(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	if offered.Phase != "completed" || offered.Retention != "durable" || offered.Written == nil || offered.Written.Bytes != 12 ||
		offered.Receipt.ID == "" || len(port.sent) != 1 || port.sent[0].Operation.Edits[0] != (mutation.TextEdit{OldText: "old", NewText: "new"}) {
		t.Fatalf("%+v", offered)
	}
	observed, err := e.Observe(ctx, offered.Receipt.Pending)
	if err != nil || observed.Receipt != offered.Receipt || len(port.sent) != 1 {
		t.Fatal(observed, err)
	}
	if err := e.Acknowledge(ctx, offered.Receipt); err != nil || port.snapshot.Pending != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, edit); err == nil || len(port.sent) != 1 {
		t.Fatal("the edit was sent again")
	}
}

func TestAnEditOfAnEndedRequestIsNotSent(t *testing.T) {
	for name, one := range map[string]struct {
		arrange func(cancel context.CancelFunc, e *Capability, p *pended)
		status  connector.RecordStatus
		code    string
		sent    int
	}{
		"before admission": {func(cancel context.CancelFunc, _ *Capability, _ *pended) { cancel() },
			connector.RecordRefused, folder.CodeMutationFailed, 0},
		"while the publication is sought": {func(cancel context.CancelFunc, e *Capability, _ *pended) { sought(e, cancel) },
			connector.RecordRefused, folder.CodeMutationFailed, 0},
		"a deadline on a stalled publication": {func(_ context.CancelFunc, e *Capability, _ *pended) { sought(e, func() {}) },
			connector.RecordRefused, folder.CodeMutationFailed, 0},
		"before the pending publication": {func(cancel context.CancelFunc, _ *Capability, p *pended) {
			p.loading = func(context.Context) { cancel() }
		}, connector.RecordRefused, folder.CodeMutationFailed, 0},
		"during the pending publication": {func(cancel context.CancelFunc, _ *Capability, p *pended) {
			p.saving = func(context.Context) { cancel() }
		}, connector.RecordUnknown, folder.CodeMutationUnknown, 0},
		"after dispatch": {func(cancel context.CancelFunc, _ *Capability, p *pended) {
			p.executing = func(context.Context) { cancel() }
		}, connector.RecordUnknown, folder.CodeMutationUnknown, 1},
	} {
		owner, hold, adapter, port := commands(t, "write")
		id := previewed(t, owner)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		one.arrange(cancel, adapter, port)
		answered(t, name, applied(t, ctx, owner, id), one.status, one.code)
		cancel()
		if len(port.sent) != one.sent || hold.released != 1 {
			t.Error(name, "sent", len(port.sent), "released", hold.released)
		}
		answered(t, name+" again", applied(t, context.Background(), owner, id), connector.RecordRefused, folder.CodePreviewNotFound)
		if len(port.sent) != one.sent {
			t.Error(name, "was sent again")
		}
	}
}

// A request that has already ended takes nothing of the delivery owner with it.
func TestAnEndedRequestLeavesTheDeliveryOwnerUsable(t *testing.T) {
	owner, _, _, port := commands(t, "write")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	id := previewed(t, owner)
	answered(t, "ended", applied(t, ended, owner, id), connector.RecordRefused, folder.CodeMutationFailed)
	id = previewed(t, owner)
	answered(t, "next", applied(t, context.Background(), owner, id), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

func TestAnEditOverAnUnreadRecordIsRefused(t *testing.T) {
	ctx := context.Background()
	owner, _, adapter, port := commands(t, "write")
	port.unread = errors.New("SYNTHETIC_UNREAD")
	revision := port.snapshot.Revision
	answered(t, "unread", applied(t, ctx, owner, previewed(t, owner)), connector.RecordRefused, folder.CodeMutationFailed)
	if _, err := adapter.Observe(ctx, delivery.Pending{}); !errors.Is(err, port.unread) || errors.Is(err, capability.EditUnsent) {
		t.Fatal("an observation proves nothing", err)
	}
	if len(port.sent) != 0 || port.snapshot.Revision != revision || port.snapshot.Pending != nil {
		t.Fatal("something was saved or sent", port.sent, port.snapshot.Pending)
	}
	port.unread = nil
	answered(t, "next", applied(t, ctx, owner, previewed(t, owner)), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}

// The owner reads its record once to begin and once more for each edit.
func TestAnEditWhoseLaterReadFailsIsRefused(t *testing.T) {
	ctx := context.Background()
	owner, _, _, port := commands(t, "write")
	reads := 0
	port.loading = func(context.Context) {
		if reads++; reads == 2 {
			port.unread = errors.New("SYNTHETIC_UNREAD")
		}
	}
	revision := port.snapshot.Revision
	answered(t, "unread", applied(t, ctx, owner, previewed(t, owner)), connector.RecordRefused, folder.CodeMutationFailed)
	if reads != 2 || len(port.sent) != 0 || port.snapshot.Revision != revision || port.snapshot.Pending != nil {
		t.Fatal("something was saved or sent", reads, port.sent, port.snapshot.Pending)
	}
	port.unread = nil
	answered(t, "next", applied(t, ctx, owner, previewed(t, owner)), connector.RecordDone, "")
	if len(port.sent) != 1 {
		t.Fatal(len(port.sent))
	}
}
