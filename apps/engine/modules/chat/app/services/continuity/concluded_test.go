package continuity

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func fenceOf(r *Service) *session.Fence {
	concluded, _ := r.Concluded(context.Background(), ConcludedQuery{})
	return concluded.Fence
}

func TestAStoreWithoutAFenceRecordIsNotRead(t *testing.T) {
	store, records := &restorer{}, &fences{}
	r := New(HoldFences(records), store)
	if fenceOf(r) != nil {
		t.Fatal("concluded before it ran")
	}
	for range 2 {
		got, err := r.Run(context.Background(), RunCommand{Tasks: []string{"task"}, Loaded: true})
		if err != nil || got.Restored || got.Code != "" {
			t.Fatal(got, err)
		}
	}
	if len(store.restored) != 0 || records.listed != 1 || fenceOf(r).Status != session.FenceUntouched {
		t.Fatal(store.restored, records.listed, fenceOf(r))
	}
}
