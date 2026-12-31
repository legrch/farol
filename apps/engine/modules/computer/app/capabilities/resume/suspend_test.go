package resume

import "testing"

// Suspend and Wake can both come before the goroutine looks: the wait of before
// the sleep still begins again in full.
func TestASleepThatWasNotSeenArmsTheWaitAgain(t *testing.T) {
	w := compose(t, marked(ready()))
	w.taken["slot"] = true
	w.launch()
	w.events()
	entered, leave := make(chan struct{}), make(chan struct{})
	w.reading = func() {
		w.reading = nil
		close(entered)
		<-leave
	}
	w.service.mu.lock()
	turned := w.service.enqueue(func(uint64) outcome { w.service.current(); return skipped })
	w.service.mu.unlock()
	<-entered
	w.service.Suspend()
	w.service.Wake()
	close(leave)
	<-turned.done
	w.idle()
	w.expect("cancel-wait wait")
	if w.pending() != 1 {
		t.Fatal(w.pending())
	}
}
