package work

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/pkg/clock"
)

// command and result are those of an owner.
type command struct{ name string }

type result struct{ of string }

func done(_ context.Context, c command) (*result, error) { return &result{c.name}, nil }

// fetch is the command of a download, with the calls that tell how far it is.
type fetch struct {
	received  func(int64)
	verifying func()
}

// downloading is a download that does what do says.
func downloading(do func(context.Context, fetch) error) Task {
	return Download(func(ctx context.Context, c fetch) (*result, error) { return &result{"download"}, do(ctx, c) },
		func(received func(int64), verifying func()) fetch { return fetch{received, verifying} })
}

// sweeping is a sweep that does what do says.
func sweeping(do func(context.Context) error) Task {
	return Sweep(func(ctx context.Context, c command) (*result, error) { return &result{c.name}, do(ctx) }, command{"sweep"})
}

func service() *Service {
	made := 0
	return New(Dependencies{Gate: new(sync.Mutex), Timers: clock.System{}, NewID: func() (string, error) { made++; return "w" + strconv.Itoa(made), nil }})
}

// bench is a service that a test asks for what must succeed.
type bench struct {
	*Service
	t *testing.T
}

func benchOf(t *testing.T) bench { return bench{service(), t} }

func (b bench) start(task Task) string {
	b.t.Helper()
	begun, err := b.Begin(b.t.Context(), BeginCommand{Work: task})
	if err != nil {
		b.t.Fatal(err)
	}
	return begun.Work
}

func (b bench) next(id string) *WaitResult {
	b.t.Helper()
	at, err := b.Wait(b.t.Context(), WaitQuery{Work: id})
	if err != nil {
		b.t.Fatal(err)
	}
	return at
}

// end follows one work to its end.
func (b bench) end(id string) *WaitResult {
	b.t.Helper()
	for {
		if at := b.next(id); at.State != Running {
			return at
		}
	}
}

func (b bench) failed(at *WaitResult, code delivery.Code, unknown bool) {
	b.t.Helper()
	if at.State != Failed || at.Result != nil || at.Failure == nil || at.Failure.Code != code || at.Failure.Unknown != unknown {
		b.t.Errorf("%+v %+v, want %s, unknown %v", at, at.Failure, code, unknown)
	}
}

func TestANewServiceIsBoundedAndIdle(t *testing.T) {
	s := service()
	if s.every != progressEvery || s.bound != closeBound || s.last != nil || s.aside != nil {
		t.Errorf("%+v", s)
	}
	if _, err := s.Wait(t.Context(), WaitQuery{}); !errors.Is(err, ErrOtherWork) {
		t.Error(err)
	}
}
