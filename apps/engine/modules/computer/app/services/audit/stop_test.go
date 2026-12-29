package audit

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestAnUnconfirmedStopIsNotWrittenAgain(t *testing.T) {
	store := &memory{lose: true}
	s := New(Dependencies{Repository: store, Clock: &clock{start}, Limits: audit.Kept, Generation: "generation", Gate: &sync.Mutex{}})
	ctx := context.Background()
	for range 2 {
		if result, err := s.Stop(ctx, StopCommand{}); err != nil || result.Recorded {
			t.Fatal(result, err)
		}
	}
	store.lose = false
	if result, err := s.Stopped(ctx, StoppedCommand{}); err != nil || !result.Recorded {
		t.Fatal(result, err)
	}
	if store.appends != 2 || store.entries[1].Outcome != "unknown" {
		t.Fatalf("%d %+v", store.appends, store.entries)
	}
}
