package audit

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAnUnconfirmedStopIsNotWrittenAgain(t *testing.T) {
	store := &memory{lose: true}
	s := New(Deps{
		Repository: store,
		Clock:      &clock{start},
		Limits:     audit.Kept,
		Generation: "generation",
		Gate:       &sync.Mutex{},
	})
	ctx := context.Background()
	for range 2 {
		if recorded, err := s.Stop(ctx); err != nil || recorded {
			t.Fatal(recorded, err)
		}
	}
	store.lose = false
	if recorded, err := s.Stopped(ctx, false); err != nil || !recorded {
		t.Fatal(recorded, err)
	}
	if store.appends != 2 || store.entries[1].Outcome != "unknown" {
		t.Fatalf("%d %+v", store.appends, store.entries)
	}
}
