package owner

import (
	"testing"

	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Neither has anything behind it: a load or a save would panic.
type deliveryStore struct{ computerrepo.DeliveryStore }

type publication struct {
	computercapability.FolderPublication
}

func TestDeliveryNeedsAnOwnerAndItsRoot(t *testing.T) {
	if out, err := composed(t).Delivery(deliveryStore{}, publication{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
	var absent *Capability
	rootless := composed(t)
	rootless.Dependencies = mutationcap.Dependencies{Writes: rootless.Writes}
	for name, o := range map[string]*Capability{"absent": absent, "rootless": rootless} {
		if out, err := o.Delivery(deliveryStore{}, publication{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
			t.Error(name, out, err)
		}
	}
}
