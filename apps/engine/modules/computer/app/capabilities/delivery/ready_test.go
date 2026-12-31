package delivery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

func TestAnUncomposedOwnerTakesNoEdit(t *testing.T) {
	ctx := context.Background()
	var e *Capability
	_, applied := e.Apply(ctx, capability.FolderEdit{})
	_, observed := e.Observe(ctx, delivery.Pending{})
	if e.Ready(ctx) == nil || applied == nil || observed == nil || e.Acknowledge(ctx, capability.FolderReceipt{}) == nil {
		t.Fatal("an absent owner was used")
	}
}
