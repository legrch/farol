package computerroot_test

import (
	"context"
	"sync"
	"testing"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
)

func TestSelfTestRegistryRetainsSingleOriginalOwner(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	store := &factoryJournal{chatMutationJournal: journal, durablePlanStore: &durablePlanStore{}}
	s.mutations().dependencies.Repository = store
	const id = "00000000-0000-4000-8000-000000000001"
	results := make(chan *selftestsvc.Execution, 12)
	errs := make(chan error, 12)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			out, err := s.selectSelfTest(context.Background(), connectorSlotHandle(t, s), "work", id, connectordesktop.PublicationFromWire(in.Publication))
			results <- out
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var original *selftestsvc.Execution
	for out := range results {
		if original == nil {
			original = out
		}
		if out != original {
			t.Fatal("new owner for same operation")
		}
	}
	if store.durablePlanStore.admits != 0 || journal.admits != 0 || native.calls != 0 {
		t.Fatal("selection caused effect")
	}
	if _, err := s.selectSelfTest(context.Background(), connectorSlotHandle(t, s), "other", id, connectordesktop.PublicationFromWire(in.Publication)); err == nil {
		t.Fatal("original rebound")
	}
}
