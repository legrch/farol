package audit

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestTheCoreRecordsItsStopOnce(t *testing.T) {
	store := &memory{}
	s := New(Dependencies{Repository: store, Clock: &clock{start}, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{}})
	ctx := context.Background()
	if result, err := s.Stopped(ctx, StoppedCommand{Confirmed: true}); err != nil || result.Recorded || store.appends != 0 {
		t.Fatal("an end without a start", result, err)
	}
	for n, want := range []bool{true, false} {
		result, err := s.Stop(ctx, StopCommand{})
		if err != nil || result.Recorded != want {
			t.Fatal(n, result, err)
		}
	}
	for n, want := range []bool{true, false} {
		result, err := s.Stopped(ctx, StoppedCommand{Confirmed: true})
		if err != nil || result.Recorded != want {
			t.Fatal(n, result, err)
		}
	}
	if len(store.entries) != 2 || store.entries[0].Lifecycle.ID != store.entries[1].Lifecycle.ID ||
		store.entries[0].Lifecycle.Phase != "started" || store.entries[1].Outcome != "done" || store.entries[0].ID == store.entries[1].ID {
		t.Fatalf("%+v", store.entries)
	}
}
