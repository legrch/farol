package connection

import (
	"context"
	"testing"
	"testing/synctest"
)

// A look that stalls while a Stop ends cannot number the old state after the new.
func TestALaterNumberIsOfALaterState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{}
		s := serve(t, w)
		release, stalled := make(chan struct{}), false
		w.set(func() {
			w.state.Running = true
			w.viewing = func() {
				if !stalled {
					stalled = true
					<-release
				}
			}
		})
		old, late := make(chan *WatchResult, 1), make(chan *WatchResult, 1)
		look := func(out chan<- *WatchResult) {
			got, _ := s.Watch(context.Background(), WatchQuery{})
			out <- got
		}
		go look(old)
		synctest.Wait()
		w.set(func() { w.state.Running = false })
		go look(late)
		synctest.Wait()
		close(release)
		before, after := <-old, <-late
		if !before.Running || after.Running || before.Sequence >= after.Sequence {
			t.Fatal(before, after)
		}
		if now := watch(t, s, 0); now.Running || now.Sequence != after.Sequence {
			t.Fatal(now)
		}
	})
}
