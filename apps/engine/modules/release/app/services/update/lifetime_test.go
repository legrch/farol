package update

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	system "github.com/legrch/farol/pkg/clock"
)

// stand is a lifetime whose desktop is the test. Its time is simulated.
type stand struct {
	*Lifetime
	t *testing.T
	// named counts the updaters that asked for a name, and unnamed fails them.
	named   int
	unnamed error
}

// alive runs one test with a lifetime of its own and ends that as the engine
// does, which must leave no goroutine behind.
func alive(t *testing.T, run func(*testing.T, *stand)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := &stand{t: t}
		s.Lifetime = NewLifetime(Dependencies{
			Clock: &wall{}, Timers: system.System{}, Gate: &sync.Mutex{}, Keeper: &keeper{},
			NewID: func() (string, error) { s.named++; return "updater-" + strconv.Itoa(s.named), s.unnamed },
		})
		defer func() {
			_, _ = s.Shutdown(context.Background(), ShutdownCommand{})
			synctest.Wait()
		}()
		run(t, s)
	})
}

type wall struct{}

func (*wall) Milliseconds() (int64, bool) { return time.Now().UnixMilli(), true }

// opening is an open that waits, with what it answered.
type opening struct {
	standing *Standing
	err      error
}

func (s *stand) open(ctx context.Context, ports rules.Ports) <-chan opening {
	out := make(chan opening, 1)
	go func() {
		standing, err := s.Open(ctx, OpenCommand{Ports: ports})
		out <- opening{standing, err}
	}()
	synctest.Wait()
	return out
}

// take is the oldest effect, which must be of this kind.
func (s *stand) take(kind rules.EffectKind) rules.Effect {
	s.t.Helper()
	next, err := s.Next(s.t.Context(), NextCommand{})
	if err != nil || next.Effect.Kind != kind {
		s.t.Fatal(kind, next, err)
	}
	return next.Effect
}

func (s *stand) answer(effect rules.Effect, answer rules.Answer) {
	s.t.Helper()
	service, err := s.Opened()
	if err != nil {
		s.t.Fatal(err)
	}
	answered, err := service.Answer(s.t.Context(), AnswerCommand{Effect: effect.ID, Kind: effect.Kind, Answer: answer})
	if err != nil || answered.Rejection != rules.Applied {
		s.t.Fatal(answered, err)
	}
}

// opened is an updater that initialized and found nothing retained.
func (s *stand) opened(ports rules.Ports) *Service {
	s.t.Helper()
	open := s.open(s.t.Context(), ports)
	s.answer(s.take(rules.RecoverRetained), rules.Restored{})
	if answered := <-open; answered.err != nil || answered.standing.Initializing {
		s.t.Fatal(answered)
	}
	service, err := s.Opened()
	if err != nil {
		s.t.Fatal(err)
	}
	return service
}

func gaveUp(ctx context.Context) context.Context {
	gone, leave := context.WithCancel(ctx)
	leave()
	return gone
}

func TestNothingIsThereBeforeAnOpen(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		service, err := s.Opened()
		if service != nil || !errors.Is(err, ErrNotOpen) || s.named != 0 {
			t.Error(service, err, s.named)
		}
		if _, err := s.Status(t.Context(), StatusQuery{}); !errors.Is(err, ErrNotOpen) {
			t.Error(err)
		}
		if _, err := s.Next(gaveUp(t.Context()), NextCommand{}); !errors.Is(err, ErrNotOpen) {
			t.Error(err)
		}
	})
}
