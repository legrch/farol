package continuity

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestAStoreWithoutAFenceRecordIsNotRead(t *testing.T) {
	var swept []session.Inventory
	records := &fences{}
	r := launch(Deps{
		Tasks:  stored{swept: &swept},
		Fences: records,
	})
	if fenceOf(r) != nil {
		t.Fatal("concluded before it ran")
	}
	for range 2 {
		got, err := r.Recover(context.Background(), capabilityport.RecoverContextParams{
			Tasks:  []string{"task"},
			Loaded: true,
		})
		if err != nil || got.Restored {
			t.Fatal(got, err)
		}
	}
	if len(swept) != 0 || records.listed != 1 || fenceOf(r).Status != session.FenceUntouched {
		t.Fatal(swept, records.listed, fenceOf(r))
	}
}
