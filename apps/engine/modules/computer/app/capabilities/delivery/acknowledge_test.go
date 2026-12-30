package delivery

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

func TestDeliveryACKRefusals(t *testing.T) {
	t.Run("before-initialization", func(t *testing.T) {
		f := deliveryUnder(t)
		if err := f.ack("receipt", retained(f.identity)); !errors.Is(err, errInvalid) || f.store.loads != 0 {
			t.Fatal(err, f.store.loads)
		}
	})
	t.Run("replaced-pending", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.store.snapshot.Pending = nil
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, errConflict) {
			t.Fatal(err)
		}
	})
	t.Run("not-written", func(t *testing.T) {
		f := deliveryUnder(t)
		out, err := f.apply("one")
		if err != nil {
			t.Fatal(err)
		}
		f.store.saveHook = func(context.Context, delivery.Change) (SaveResult, error) {
			return SaveResult{Publication: delivery.NotWritten}, nil
		}
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, errNotWritten) {
			t.Fatal(err)
		}
		f.store.saveHook = nil
		saves := f.store.saves
		if err := f.ack(out.Offer.ReceiptID, out.Offer.Pending); !errors.Is(err, errNotWritten) || f.store.saves != saves {
			t.Fatal("refused ACK was retried", err)
		}
	})
}
