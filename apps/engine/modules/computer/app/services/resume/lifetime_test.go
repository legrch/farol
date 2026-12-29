package resume

import (
	"strings"
	"testing"
	"time"
)

// The wait may end as the sleep is being told: what expired over a sleep is not
// taken.
func TestAWaitExpiredOverASleepIsNotTaken(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	w.idle()
	w.set(func() { w.taken["slot"] = false })
	w.mu.Lock()
	before := len(w.waits)
	armed := w.waits[before-1]
	w.mu.Unlock()
	// A sleep the goroutine was not woken for.
	w.service.mu.lock()
	w.service.suspensions++
	w.service.mu.unlock()
	select {
	case armed.fire <- time.Time{}:
	case <-time.After(time.Second):
	}
	// Taking what the wait gave is no run, so Idle does not wait for it.
	until(t, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.waits) > before
	})
	w.idle()
	if events := w.events(); strings.Contains(events, "verify") || !strings.HasSuffix(events, "wait") {
		t.Fatal(events)
	}
}
