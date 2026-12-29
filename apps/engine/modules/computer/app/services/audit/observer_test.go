package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

type ends struct {
	fact  audit.Fact
	found bool
	reads int
	then  func()
}

func (e *ends) ProcessEnd(context.Context, audit.Reference) (audit.Fact, bool) {
	e.reads++
	if e.then != nil {
		e.then()
	}
	return e.fact, e.found
}

func observe(t *testing.T, s *Service, ctx context.Context) string {
	t.Helper()
	result, err := s.Observe(ctx, ObserveCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Recorded
}

// A damaged line can hold the end only of a process started before it.
func TestADamagedLineDoesNotStopTheEndsOfLaterStarts(t *testing.T) {
	s, store, _ := composed(t)
	s.Ends = &ends{fact: ended(), found: true}
	appended(t, s, startedEntry(t, 1))
	store.corrupt = 1
	store.undamaged = map[string]bool{store.entries[0].ID: true}
	if got := observe(t, s, context.Background()); got != "recorded" || len(store.entries) != 2 {
		t.Fatal(got, len(store.entries))
	}
}
