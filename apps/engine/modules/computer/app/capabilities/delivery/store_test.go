package delivery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestInvalidationBeforeOfferingReceiptAndACKPreservesIt(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.err = errors.New("execution response lost")
	if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	before := p.Binding()
	store.snapshot.Current.Generation++ // Older original binding still deliverable.
	calls := 0
	store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
		calls++
		if calls == 1 && (!c.InvalidateVerification || !c.Next.Same(&before) || !c.Expected.Pending.Same(&before)) {
			t.Fatal("unknown receipt did not request exact one-way invalidation")
		}
		if calls == 2 && (c.InvalidateVerification || c.Next != nil || !c.Expected.VerificationInvalidated) {
			t.Fatal("ACK changed invalidation policy or lost pending precondition")
		}
		return store.commit(c), nil
	}
	r, err := s.offer(context.Background(), before)
	if err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated || r.Binding() != before || r.Outcome().ComputerGeneration != 7 {
		t.Fatal("receipt issued without durable invalidation/original binding")
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated || store.snapshot.Pending != nil || store.unrelated != "preserved" {
		t.Fatal("ACK widened verification or changed unrelated configuration")
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	if calls != 2 {
		t.Fatal("invalidation or ACK repeated")
	}
}

// An invalidation that takes Shell away moves the approval generation by one.
// Any other move, and any move on a save that invalidates nothing, is not the
// writer's answer to this change.
func TestOnlyAnInvalidationMayMoveTheGenerationByOne(t *testing.T) {
	for name, move := range map[string]struct {
		invalidation, ack uint64
		offered, cleared  bool
	}{
		"moved with the invalidation": {invalidation: 1, offered: true, cleared: true},
		"moved two on":                {invalidation: 2},
		"moved on the clear":          {invalidation: 1, ack: 1, offered: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = p.Binding().Unknown()
			if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
				t.Fatal(err)
			}
			store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
				if c.InvalidateVerification {
					store.snapshot.Current.Generation += move.invalidation
					c.Expected.Current.Generation += move.invalidation
				} else {
					store.snapshot.Current.Generation += move.ack
					c.Expected.Current.Generation += move.ack
				}
				return store.commit(c), nil
			}
			r, err := s.offer(context.Background(), p.Binding())
			if (err == nil && r != nil) != move.offered || s.publicationFence == move.offered {
				t.Fatal("offer", r, err, s.publicationFence)
			}
			if !move.offered {
				return
			}
			if err = s.ack(context.Background(), r); (err == nil) != move.cleared {
				t.Fatal("ack", err)
			}
		})
	}
}

func TestInvalidationRefusalAmbiguityAndCancellationOfferNoReceipt(t *testing.T) {
	for _, mode := range []string{"not-written", "unknown-before", "lost-after", "wrong-readback", "cancel-before", "cancel-after", "foreign-pending"} {
		t.Run(mode, func(t *testing.T) {
			s, store, o := setup(t)
			p := begin(t, s, "op")
			o.out = p.Binding().Unknown()
			if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store.saveHook = func(_ context.Context, c delivery.Change) (delivery.Saved, error) {
				if !c.InvalidateVerification {
					t.Fatal("unknown execution did not request invalidation")
				}
				switch mode {
				case "not-written":
					return delivery.Saved{Written: document.NotWritten}, nil
				case "unknown-before":
					return delivery.Saved{Written: document.Unknown}, nil
				case "lost-after":
					out := store.commit(c)
					return out, errors.New("invalidation readback lost")
				case "wrong-readback":
					out := store.commit(c)
					out.Readback.VerificationInvalidated = false
					return out, nil
				case "cancel-after":
					out := store.commit(c)
					cancel()
					return out, nil
				default:
					t.Fatal("unexpected save")
					return delivery.Saved{}, nil
				}
			}
			if mode == "cancel-before" {
				cancel()
			}
			if mode == "foreign-pending" {
				store.snapshot.Pending.OperationID = fixtureID("new")
			}
			r, err := s.offer(ctx, p.Binding())
			if r != nil || err == nil {
				t.Fatal("uncertain/refused invalidation offered a receipt")
			}
			switch mode {
			case "not-written":
				requireError(t, err, errNotWritten)
				if s.publicationFence {
					t.Fatal("proven invalidation refusal fenced publication")
				}
			case "cancel-before":
				requireError(t, err, context.Canceled)
				if store.saves != 1 {
					t.Fatal("cancelled invalidation saved")
				}
			case "foreign-pending":
				requireError(t, err, errConflict)
				if store.saves != 1 {
					t.Fatal("foreign pending invalidated")
				}
			default:
				requireError(t, err, errFenced)
				saves := store.saves
				_, err = s.offer(context.Background(), p.Binding())
				requireError(t, err, errFenced)
				requireError(t, s.freeze(context.Background()), errFenced)
				if store.saves != saves {
					t.Fatal("unknown invalidation was retried")
				}
			}
		})
	}
}

func TestAlreadyInvalidatedWarningDoesNotSaveAgain(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	store.snapshot.VerificationInvalidated = true
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 || r.Retention() != memoryOnly {
		t.Fatal("already confirmed invalidation saved again")
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !store.snapshot.VerificationInvalidated {
		t.Fatal("ACK cleared invalidation")
	}
}

// A passed check speaks for its own folder alone: beside an uncertain edit in one
// folder, the check of another lets an edit into that other, but none into the
// first, and no retirement passes for a clean one.
func TestTheCheckOfAnotherFolderSettlesNothingOfThisOne(t *testing.T) {
	s, store, o := setup(t)
	p := begin(t, s, "op")
	o.out = p.Binding().Unknown()
	if _, err := s.execute(context.Background(), p, reserved(p)); err != nil {
		t.Fatal(err)
	}
	r, err := s.offer(context.Background(), p.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	store.check(fixtureID("elsewhere"))
	_, err = s.begin(context.Background(), selected(s, "same folder"), request())
	requireError(t, err, errEffectUnsettled)
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	s.retired = false // The next look is another run of the same.
	elsewhere := request()
	elsewhere.WorkspaceID = fixtureID("elsewhere")
	other, err := s.begin(context.Background(), selected(s, "other folder"), elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ack(context.Background(), offered(t, s, o, other)); err != nil {
		t.Fatal(err)
	}
	requireError(t, s.freeze(context.Background()), errEffectUnsettled)
	s.retired = false
	store.check(p.Binding().WorkspaceID)
	if err = s.freeze(context.Background()); err != nil {
		t.Fatal(err)
	}
}
