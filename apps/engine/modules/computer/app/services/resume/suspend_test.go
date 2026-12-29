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
	turned := w.service.enqueue(func(uint64) Outcome { w.service.current(); return Skipped })
	w.service.mu.unlock()
	<-entered
	if _, err := w.service.Suspend(deadline(t), SuspendCommand{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Wake(deadline(t), WakeCommand{}); err != nil {
		t.Fatal(err)
	}
	close(leave)
	<-turned.done
	w.idle()
	w.expect("cancel-wait wait")
	if w.pending() != 1 {
		t.Fatal(w.pending())
	}
}
