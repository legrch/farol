package owner

import (
	"testing"

	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Neither has anything behind it: a load or a save would panic.
type deliveryStore struct {
	repoport.DeliveryStore
}

func TestDeliveryNeedsAnOwnerAndItsRoot(t *testing.T) {
	if out, err := composed(t).Delivery(deliveryStore{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
	var absent *Capability
	rootless := composed(t)
	rootless.Deps = mutationcap.Deps{Writes: rootless.Writes}
	for name, o := range map[string]*Capability{
		"absent":   absent,
		"rootless": rootless,
	} {
		if out, err := o.Delivery(deliveryStore{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
			t.Error(name, out, err)
		}
	}
}
