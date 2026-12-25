package selftest

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestMutateFixtureNeedsARootAndASlot(t *testing.T) {
	rooted := func() Owner {
		return Owner{Service: &selftestsvc.Service{}, Authority: func(context.Context, domain.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, nil
		}}
	}
	absent := guardedSlot()
	absent.present = false
	for name, c := range map[string]Connector{
		"zero":     {},
		"no owner": {Slot: guardedSlot()},
		"no slot":  {Owner: rooted},
		"absent":   {Owner: rooted, Slot: absent},
	} {
		if out, err := c.MutateFixture(context.Background(), nil, "op", "call", false); out != nil || !invalidFailure(err) {
			t.Fatal(name, out, err)
		}
	}
}
