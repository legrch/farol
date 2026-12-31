package settings

import (
	"testing"
	"testing/synctest"
)

// A retiring owner is waited for no longer.
func TestARetiringOwnerSaysSoAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, verified(t))
		answered := make(chan *Awaited, 1)
		go func() {
			shown := s.Next(t.Context(), 1<<60, false)
			answered <- shown
		}()
		synctest.Wait()
		if len(answered) != 0 {
			t.Fatal("answered without a later state")
		}
		s.Quiesce(t.Context())
		if shown := <-answered; !shown.Quiet || shown.Document != nil {
			t.Fatalf("%+v", shown)
		}
	})
}
