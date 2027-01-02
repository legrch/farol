package audit

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestTheCoreRecordsItsStopOnce(t *testing.T) {
	store := &memory{}
	s := New(Deps{
		Repository: store,
		Clock:      &clock{start},
		Limits:     audit.Kept,
		Generation: "generation",
		Gate:       &sync.Mutex{},
	})
	ctx := context.Background()
	if recorded, err := s.Stopped(ctx, true); err != nil || recorded || store.appends != 0 {
		t.Fatal("an end without a start", recorded, err)
	}
	for n, want := range []bool{true, false} {
		recorded, err := s.Stop(ctx)
		if err != nil || recorded != want {
			t.Fatal(n, recorded, err)
		}
	}
	for n, want := range []bool{true, false} {
		recorded, err := s.Stopped(ctx, true)
		if err != nil || recorded != want {
			t.Fatal(n, recorded, err)
		}
	}
	if len(store.entries) != 2 || store.entries[0].Lifecycle.ID != store.entries[1].Lifecycle.ID ||
		store.entries[0].Lifecycle.Phase != "started" || store.entries[1].Outcome != "done" || store.entries[0].ID == store.entries[1].ID {
		t.Fatalf("%+v", store.entries)
	}
}
