package settings

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// The next state starts an approval left unpublished and does not wait for it: what
// comes of that is a later state.
func TestTheNextStateStartsWhatIsOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		s.unserved()
		reached, release := make(chan struct{}), make(chan struct{})
		w.on = map[string]func(){"withdraw": func() { close(reached); <-release }}
		first, err := s.Next(t.Context(), NextQuery{})
		if err != nil || first.Document == nil || first.Quiet || first.Unsettled || first.Served.Kind != settings.ServedNone {
			t.Fatal("the next state waited for the publication", first, err)
		}
		<-reached
		close(release)
		waiting, done := context.WithTimeout(t.Context(), time.Minute)
		defer done()
		later, err := s.Next(waiting, NextQuery{After: first.Sequence})
		if err != nil || later.Sequence <= first.Sequence {
			t.Fatal("no later state", later, err)
		}
		synctest.Wait()
		if order := w.order(); order != "withdraw publish" {
			t.Fatal(order)
		}
	})
}
