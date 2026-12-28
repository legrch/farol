package update

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestOpenMakesTheOneUpdater(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		ports := rules.Ports{Notice: true}
		open := s.open(t.Context(), ports)
		service, err := s.Opened()
		if err != nil || len(open) != 0 {
			t.Fatal("answered before initialize ended", err)
		}
		// The same ports again answer what there is, without waiting.
		again := <-s.open(t.Context(), ports)
		if again.err != nil || !again.standing.Initializing || again.standing.Ports != ports || again.standing.Pending != 1 {
			t.Error(again)
		}
		if other := <-s.open(t.Context(), rules.Ports{}); !errors.Is(other.err, ErrPortsMismatch) {
			t.Error("other ports", other)
		}
		if same, _ := s.Opened(); same != service || s.named != 1 {
			t.Error("another updater")
		}
		s.answer(s.take(rules.RecoverRetained), rules.Restored{})
		if first := <-open; first.err != nil || first.standing.Initializing || first.standing.View.Phase != rules.Idle {
			t.Error(first)
		}
	})
}

// Giving up on open stops nothing, not even when it was given up from the start.
func TestAnOpenThatIsGivenUpGoesOn(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		waiting, leave := context.WithTimeout(t.Context(), time.Second)
		defer leave()
		open := s.open(waiting, rules.Ports{})
		time.Sleep(time.Second)
		if gone := <-open; !errors.Is(gone.err, context.DeadlineExceeded) {
			t.Fatal(gone)
		}
		s.answer(s.take(rules.RecoverRetained), rules.Restored{})
		synctest.Wait()
		if standing, err := s.Status(t.Context(), StatusQuery{}); err != nil || standing.Initializing || !standing.HandoffSafe {
			t.Error(standing, err)
		}
	})
}

// An updater without a name of its own would take an offer of an earlier one.
func TestAnUpdaterWithoutANameIsNotMade(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		s.unnamed = errors.New("no entropy")
		if refused := <-s.open(t.Context(), rules.Ports{}); !errors.Is(refused.err, ErrUnavailable) {
			t.Fatal(refused)
		}
		s.unnamed = nil
		s.opened(rules.Ports{})
	})
}
