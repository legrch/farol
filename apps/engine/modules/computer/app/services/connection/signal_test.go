package connection

import (
	"context"
	"testing"
	"time"

	connectiondomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func TestTheHostsEventsReachBothOwnersAndOneCheckMoreIsOwed(t *testing.T) {
	ctx := context.Background()
	w := &world{}
	s := serve(t, w)
	for _, event := range []Event{sleep, wake, network, Sample, Sample} {
		if _, err := s.Signal(ctx, SignalCommand{Event: event}); err != nil {
			t.Fatal(err)
		}
	}
	expect(t, w, "suspended", "suspend", "resumed", "wake")
	s.mu.lock()
	checks := s.checks
	s.mu.unlock()
	if checks != 2 {
		t.Fatal(checks)
	}
	// Both end, and the timer then asks for the next.
	w.reports <- nil
	w.reports <- nil
	for {
		select {
		case w.times <- time.Time{}:
		case w.reports <- []connectiondomain.Report{{Code: "x"}}:
			return
		}
	}
}

// The words are the host's: each is written out here, so that a private constant
// spelled otherwise is seen. Each has its own service, so that no later event can
// stand in for a missing effect.
func TestEachWordOfTheHostHasItsOwnEffect(t *testing.T) {
	for word, want := range map[string]struct {
		calls  []string
		checks int
	}{
		"sleep":   {[]string{"suspended", "suspend"}, 0},
		"wake":    {[]string{"resumed", "wake"}, 1},
		"network": {nil, 1},
	} {
		t.Run(word, func(t *testing.T) {
			w := &world{}
			s := serve(t, w)
			if _, err := s.Signal(context.Background(), SignalCommand{Event: Event(word)}); err != nil {
				t.Fatal(err)
			}
			expect(t, w, want.calls...)
			// The check is under way until Close: nothing answers it.
			if checks := s.begunChecks(); checks != want.checks {
				t.Fatal("checks", checks)
			}
		})
	}
}

func TestTheLastRecoveriesAreKeptInTheirOrder(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	many := make([]connectiondomain.Report, maxReports+2)
	for i := range many {
		many[i].Code = string(rune('a' + i))
	}
	if _, err := s.Signal(context.Background(), SignalCommand{Event: network}); err != nil {
		t.Fatal(err)
	}
	w.reports <- many
	var got *WatchResult
	for after := uint64(0); got == nil || len(got.Reports) == 0; after = got.Sequence {
		got = watch(t, s, after)
	}
	if len(got.Reports) != maxReports || got.Reports[0].Sequence != 3 || got.Reports[0].Code != "c" || got.Reports[maxReports-1].Sequence != maxReports+2 {
		t.Fatal(got.Reports)
	}
}
