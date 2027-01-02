package delivery

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

func TestEditsOfALaunchWithoutAMutationOwnerAreUnavailable(t *testing.T) {
	edits := Edits(nil)
	offer, err := edits.Observe(context.Background(), delivery.Pending{})
	if offer != nil || err != absent {
		t.Fatal("observed without an owner", offer, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	offer, err = edits.Observe(ended, delivery.Pending{})
	if offer != nil || !errors.Is(err, capabilityport.EditUnsent) || !errors.Is(err, context.Canceled) {
		t.Fatal("an ended request is not proven unsent", offer, err)
	}
	for _, ctx := range []context.Context{context.Background(), ended} {
		if err := edits.Acknowledge(ctx, capabilityport.FolderReceipt{}); err != absent {
			t.Fatal("acknowledged without an owner", err)
		}
	}
	composed := &Capability{}
	if Edits(composed) != capabilityport.FolderEdits(composed) {
		t.Fatal("the composed delivery is not asked")
	}
}
