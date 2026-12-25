package fence

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// A call that only reads gives way to whoever takes the fence alone, and is told
// who.
func TestATakerEndsTheCallsThatOnlyRead(t *testing.T) {
	for name, taker := range map[string]struct {
		take func(*Service) error
		why  error
	}{
		"drain": {func(s *Service) error {
			drained, err := s.Drain(ctx, DrainCommand{})
			if err != nil {
				return err
			}
			return drained.Lock.Release()
		}, domain.ErrDraining},
		"raise": {func(s *Service) error { return raise(s, "1", "t") }, domain.ErrActive},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := fixture(t)
			ended := make(chan error, 1)
			held, err := s.Acquire(ctx, AcquireCommand{GiveWay: func(why error) { ended <- why }})
			if err != nil {
				t.Fatal(err)
			}
			told := make(chan error, 1)
			go func() {
				why := <-ended
				told <- errors.Join(why, held.Lock.Release())
			}()
			if err := taker.take(s); err != nil {
				t.Fatal("the read held the taker off:", err)
			}
			if why := <-told; !errors.Is(why, taker.why) {
				t.Fatal("told", why)
			}
		})
	}
}

// reading asks for the admission of a read and says when it was given.
func reading(t *testing.T, s *Service) <-chan struct{} {
	t.Helper()
	admitted := make(chan struct{})
	go func() {
		defer close(admitted)
		held, err := s.Acquire(ctx, AcquireCommand{GiveWay: func(error) {}})
		if err != nil {
			t.Error(err)
			return
		}
		if err := held.Lock.Release(); err != nil {
			t.Error(err)
		}
	}()
	return admitted
}

func TestAReadWaitsWhileTheFenceIsTakenAndNoLongerThanTheTaker(t *testing.T) {
	s, _, _ := fixture(t)
	open := s.clear(ctx, domain.ErrDraining)
	admitted := reading(t, s)
	select {
	case <-admitted:
		t.Fatal("a read was admitted past a taker")
	case <-time.After(50 * time.Millisecond):
	}
	open()
	select {
	case <-admitted:
	case <-time.After(time.Second):
		t.Fatal("a read was not admitted once the taker was done")
	}

	// A taker that never finishes keeps a read out only until its deadline.
	taker, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	s.clear(taker, domain.ErrDraining)
	<-reading(t, s)
	if took := time.Since(began); took < 200*time.Millisecond || took > time.Second {
		t.Fatal("admitted after", took)
	}
}

// A read that does not go leaves the taker refused as before.
func TestATakerDoesNotWaitForAReadThatStays(t *testing.T) {
	s, _, _ := fixture(t)
	s.yield = 50 * time.Millisecond
	held, err := s.Acquire(ctx, AcquireCommand{GiveWay: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drain(ctx, DrainCommand{}); !errors.Is(err, domain.ErrBusy) {
		t.Fatal(err)
	}
	if err := held.Lock.Release(); err != nil {
		t.Fatal(err)
	}
}
