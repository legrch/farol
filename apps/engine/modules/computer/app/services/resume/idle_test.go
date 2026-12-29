package resume

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestSleepHoldsRunsUntilWake(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return w.pending() == 0 })
	w.set(func() { w.taken["slot"] = false })
	if _, err := w.service.Answered(deadline(t), AnsweredCommand{}); err != nil {
		t.Fatal(err)
	}
	asleep, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := w.service.Idle(asleep, IdleQuery{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a run during sleep: %v", err)
	}
	w.expect("cancel-wait")
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	w.idle()
	if events := w.events(); !strings.Contains(events, "verify:other/own") || !strings.HasSuffix(events, "start") {
		t.Fatal(events)
	}
}

func TestRunsHappenOneAtATimeInOrder(t *testing.T) {
	w := compose(t, older(ready()))
	var under, most int
	var order []string
	w.verify = func(_ context.Context, check capability.ResumeVerification) capability.ResumeAnswer {
		w.set(func() { under++; most = max(most, under); order = append(order, check.WorkspaceID) })
		time.Sleep(5 * time.Millisecond)
		w.set(func() { under-- })
		return w.passes(check)
	}
	var group sync.WaitGroup
	group.Go(func() { w.launch() })
	for range 3 {
		group.Go(func() {
			if _, err := w.service.Answered(context.Background(), AnsweredCommand{}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	w.idle()
	if most != 1 || !slices.Equal(order, []string{"other", "written"}) {
		t.Fatalf("%d %v", most, order)
	}
}
