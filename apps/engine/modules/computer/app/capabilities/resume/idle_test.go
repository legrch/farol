package resume

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestSleepHoldsRunsUntilWake(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	w.service.Suspend()
	until(t, func() bool { return w.pending() == 0 })
	w.set(func() { w.taken["slot"] = false })
	w.service.Answered()
	asleep, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := w.service.Idle(asleep); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a run during sleep: %v", err)
	}
	w.expect("cancel-wait")
	w.service.Wake()
	w.idle()
	if events := w.events(); !strings.Contains(events, "verify:other/own") || !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
}

func TestRunsHappenOneAtATimeInOrder(t *testing.T) {
	w := compose(t, older(ready()))
	var under, most int
	var order []string
	w.verify = func(_ context.Context, check capabilityport.ResumeVerification) capabilityport.ResumeAnswer {
		w.set(func() { under++; most = max(most, under); order = append(order, check.WorkspaceID) })
		time.Sleep(5 * time.Millisecond)
		w.set(func() { under-- })
		return w.passes(check)
	}
	var group sync.WaitGroup
	group.Go(func() { w.launch() })
	for range 3 {
		group.Go(func() {
			w.service.Answered()
		})
	}
	group.Wait()
	w.idle()
	if most != 1 || !slices.Equal(order, []string{"other", "written"}) {
		t.Fatalf("%d %v", most, order)
	}
}
