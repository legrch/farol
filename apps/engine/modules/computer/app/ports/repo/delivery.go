package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Deliveries is a narrow mechanical CAS over the existing single
// configuration writer. It must preserve every unrelated value, and reject an
// expected-value mismatch before writing. document.Committed requires exact
// readback in the same call; error, lost reply or unproved refusal is
// document.Unknown, never document.NotWritten. Legacy/unrepresentable pending must
// be a Load error, never projected as nil. InvalidateVerification mechanically
// applies the exact one-way projection; Next=nil clears pending only and
// preserves the existing invalidation. Ports run under the delivery owner's gate
// and must not reenter it.
type Deliveries interface {
	LoadDelivery(context.Context) (delivery.Snapshot, error)
	SaveDelivery(context.Context, delivery.Change) (delivery.Saved, error)
}
