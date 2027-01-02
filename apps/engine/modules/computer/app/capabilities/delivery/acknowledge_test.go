package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestDeliveryACKRefusals(t *testing.T) {
	t.Run("before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		if err := f.ack("receipt", pendingOf(retained(f.identity))); !errors.Is(err, errInvalid) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("replaced-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.savedOffer()
		if err != nil {
			t.Fatal(err)
		}
		f.store.snapshot.Pending = nil
		if err := f.ack(out.Receipt.ID, out.Receipt.Pending); !errors.Is(err, errConflict) {
			t.Fatal(err)
		}
	})
	t.Run("not-written", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.savedOffer()
		if err != nil {
			t.Fatal(err)
		}
		f.store.saveHook = func(context.Context, delivery.Change) (delivery.Saved, error) {
			return delivery.Saved{Written: document.NotWritten}, nil
		}
		if err := f.ack(out.Receipt.ID, out.Receipt.Pending); !errors.Is(err, errNotWritten) {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		saves := f.store.saves
		if err := f.ack(out.Receipt.ID, out.Receipt.Pending); !errors.Is(err, errNotWritten) || f.store.saves != saves {
			t.Fatal("refused ACK was retried", err)
		}
	})
}

func TestACKNeverClearsNewOrForeignPending(t *testing.T) {
	for _, mode := range []string{"new", "same-id-new-sha", "same-id-new-time", "absent", "cas-race"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := restore(t, s, "op")
			r := offered(t, s, o, p)
			switch mode {
			case "new":
				store.snapshot.Pending.OperationID = fixtureID("new")
			case "same-id-new-sha":
				store.snapshot.Pending.BeforeSHA256 = strings.Repeat("c", 64)
			case "same-id-new-time":
				store.snapshot.Pending.SubmittedAt = "2026-10-04T01:00:00Z"
			case "absent":
				store.snapshot.Pending = nil
			case "cas-race":
				store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
					store.snapshot.Revision++
					store.snapshot.Pending.OperationID = fixtureID("new")
					return store.commit(c), nil
				}
			}
			err := s.ack(context.Background(), r)
			if mode == "cas-race" {
				requireError(t, err, errNotWritten)
				requireError(t, s.ack(context.Background(), r), errNotWritten)
				if store.saves != 1 {
					t.Fatal("proven refusal retried")
				}
			} else {
				requireError(t, err, errConflict)
				if store.saves != 0 {
					t.Fatal("stale receipt saved")
				}
			}
			if mode != "absent" && store.snapshot.Pending == nil {
				t.Fatal("foreign pending cleared")
			}
		})
	}
}

func TestLostACKPermanentlyFencesDespiteLaterReadback(t *testing.T) {
	s, store, o := setup(t)
	p := restore(t, s, "op")
	r := offered(t, s, o, p)
	store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
		out := store.commit(c)
		return out, errors.New("ACK reply lost after commit")
	}
	requireError(t, s.ack(context.Background(), r), errFenced)
	if store.snapshot.Pending != nil {
		t.Fatal("fixture did not simulate effective clear")
	}
	// A later Load really looks cleared; no replay upgrades the unknown ACK.
	if _, err := store.LoadDelivery(context.Background()); err != nil {
		t.Fatal(err)
	}
	loads := store.loads
	requireError(t, s.ack(context.Background(), r), errFenced)
	requireError(t, s.freeze(context.Background()), errFenced)
	if store.loads != loads || store.saves != 1 {
		t.Fatal("lost ACK retried or reread to success")
	}
}

func TestWarningACKRefusesLostInvalidationWithoutAnotherSave(t *testing.T) {
	s, store, o := setup(t)
	p := restore(t, s, "op")
	o.out = p.Unknown()
	if _, err := s.observe(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	store.snapshot.VerificationInvalidated = false
	store.snapshot.Revision++
	saves := store.saves
	requireError(t, s.ack(context.Background(), r), errConflict)
	if store.saves != saves || store.snapshot.Pending == nil {
		t.Fatal("warning ACK erased pending without confirmed invalidation")
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	_, err = s.offer(context.Background(), p)
	requireError(t, err, errEffectUnsettled)
	if store.saves != saves {
		t.Fatal("retirement freeze allowed invalidation write")
	}
}

func TestAnEndedRequestNeitherObservesNorAcknowledges(t *testing.T) {
	const saved = "00000000-0000-4000-8000-0000000000ee"
	ctx := context.Background()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	owner, _, _, port := commands(t, "pending")
	port.snapshot.Pending = &delivery.Pending{
		Backend:            "go-owner-v2",
		OperationID:        saved,
		ProfileID:          profile,
		WorkspaceID:        folderA,
		RelativePath:       "notes/a.txt",
		ComputerGeneration: port.snapshot.Current.Generation,
		BeforeSHA256:       strings.Repeat("f", 64),
		SubmittedAt:        "2026-10-04T08:59:00.000Z",
	}
	port.out = &mutation.Outcome{
		OperationID:        saved,
		WorkspaceID:        folderA,
		ComputerGeneration: port.snapshot.Current.Generation,
		Phase:              "failed",
		Publication:        "durable",
		Failure: &mutation.Failure{
			Code:   "WORKSPACE_MUTATION_CONFLICT",
			Source: "operation-store",
		},
	}
	observe := func(c context.Context) connector.Outcome {
		result, err := owner.ObserveFolder(c, foldersvc.ObserveFolderCommand{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	acknowledge := func(c context.Context) connector.Outcome {
		result, err := owner.AcknowledgeFolder(c, foldersvc.AcknowledgeFolderCommand{OperationID: saved})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	answered(t, "observe ended", observe(ended), connector.RecordRefused, folder.CodeResultPending)
	answered(t, "observe", observe(ctx), connector.RecordDone, "WORKSPACE_MUTATION_CONFLICT")
	answered(t, "acknowledge ended", acknowledge(ended), connector.RecordRefused, folder.CodeResultPending)
	if port.snapshot.Pending == nil {
		t.Fatal("an ended request cleared the record")
	}
	answered(t, "acknowledge", acknowledge(ctx), connector.RecordDone, "")
}
