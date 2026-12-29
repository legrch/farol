package settings

import (
	"testing"
	"testing/synctest"
)

// A retiring owner is waited for no longer.
func TestARetiringOwnerSaysSoAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, verified(t))
		answered := make(chan *NextResult, 1)
		go func() {
			shown, _ := s.Next(t.Context(), NextQuery{After: 1 << 60})
			answered <- shown
		}()
		synctest.Wait()
		if len(answered) != 0 {
			t.Fatal("answered without a later state")
		}
		if _, err := s.Quiesce(t.Context(), QuiesceCommand{}); err != nil {
			t.Fatal(err)
		}
		if shown := <-answered; !shown.Quiet || shown.Document != nil {
			t.Fatalf("%+v", shown)
		}
	})
}
