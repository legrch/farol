package run

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/fake"
)

// scripted is an engine that does what a case says and records what it was
// asked. A nil request answers at once; one that hangs waits for its context.
type scripted struct {
	mu    sync.Mutex
	asked []string

	greet      func(context.Context) error
	flush      func(context.Context) error
	drain      func(context.Context) error
	prepare    func(context.Context) error
	tell       func(context.Context) error
	connect    func(context.Context) error
	disconnect func(context.Context) error
	// told are the facts it was given, until the limit of its last stop.
	told  []clientport.HostFacts
	until time.Time
	// leaves says whether the end of the input makes it leave, with exit.
	leaves bool
	exit   clientport.EngineExit

	exited chan struct{}
	once   sync.Once
}

func (s *scripted) CloseInput() {
	s.note("close")
	if s.leaves {
		s.leave()
	}
}

func (s *scripted) leave() { s.once.Do(func() { close(s.exited) }) }

func (s *scripted) Kill() {
	s.note("kill")
	s.leave()
}

func start(t *testing.T, engine *scripted) (*Session, *fake.Timers) {
	t.Helper()
	timers := &fake.Timers{}
	started, err := For(New(Deps{
		Engines: engine,
		Timers:  timers,
	}), nil).Start(context.Background(), StartCommand{})
	if err != nil || started == nil || started.ProfileID != "p" || started.BuildID != "b" {
		t.Fatal(started, err)
	}
	// A start has no time limit of its own.
	if len(timers.Durations()) != 0 {
		t.Fatal(timers.Durations())
	}
	return started.Session, timers
}

var whole = []string{"greet", "flush", "drain", "close"}

func TestAnOrderlyEndAsksEachOnceInOrder(t *testing.T) {
	engine := newScripted()
	session, timers := start(t, engine)
	if _, err := session.End(context.Background(), EndCommand{}); err != nil || !slices.Equal(engine.said(), whole) {
		t.Fatal(err, engine.said())
	}
	if want := []time.Duration{time.Second, 16 * time.Second, 5 * time.Second}; !slices.Equal(timers.Durations(), want) {
		t.Fatal(timers.Durations())
	}
}

// Every end but a confirmed close and a clean exit by itself is unconfirmed.
func TestAnEndThatIsNotConfirmed(t *testing.T) {
	refused := func(context.Context) error { return errors.New("not drained") }
	for name, c := range map[string]struct {
		edit  func(*scripted)
		fired []int
		steps []string
		err   string
	}{
		"the flush is never answered": {edit: func(s *scripted) { s.flush = hang }, fired: []int{0}, steps: whole},
		"the close is never answered": {
			edit:  func(s *scripted) { s.drain = hang },
			fired: []int{1},
			steps: whole,
			err:   CodeUnconfirmed,
		},
		"the close is not drained": {edit: func(s *scripted) { s.drain = refused }, steps: whole, err: CodeUnconfirmed},
		"the engine never leaves": {
			edit:  func(s *scripted) { s.leaves = false },
			fired: []int{2},
			steps: append(slices.Clone(whole), "kill"),
			err:   CodeUnconfirmed,
		},
		"another exit code": {edit: func(s *scripted) { s.exit.Code = 1 }, steps: whole, err: CodeUnconfirmed},
		"a signal": {
			edit: func(s *scripted) {
				s.exit = clientport.EngineExit{
					Code:      -1,
					Signalled: true,
				}
			},
			steps: whole,
			err:   CodeUnconfirmed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			engine := newScripted()
			c.edit(engine)
			session, timers := start(t, engine)
			fire(t, timers, c.fired...)
			_, err := session.End(context.Background(), EndCommand{})
			if code(err) != c.err || (err == nil) != (c.err == "") || !slices.Equal(engine.said(), c.steps) {
				t.Fatal(err, engine.said())
			}
		})
	}
}

// A process that survives even the kill is not waited for past its limit.
func TestAnEngineThatIsNeverReapedIsGivenUp(t *testing.T) {
	engine := newScripted()
	engine.leaves = false
	timers := &fake.Timers{}
	session := &Session{
		engine: unkillable{engine},
		timers: timers,
	}
	fire(t, timers, 2, 3)
	if _, err := session.End(context.Background(), EndCommand{}); code(err) != CodeUnconfirmed {
		t.Fatal(err)
	}
	if got := timers.Durations(); got[len(got)-1] != time.Second {
		t.Fatal(got)
	}
}

type unkillable struct {
	*scripted
}

func (unkillable) Kill() {}

// Neither a stop that is not answered nor one that is not confirmed holds back
// the rest of the end, and neither is an orderly one.
func TestAConnectorThatIsNotConfirmedStopped(t *testing.T) {
	refused := func(context.Context) error { return failure.New(failure.Unknown, "CONNECTOR_STOP_UNCONFIRMED") }
	for name, c := range map[string]struct {
		edit  func(*scripted)
		fired []int
		want  string
	}{
		"not confirmed":          {func(s *scripted) { s.disconnect = refused }, nil, CodeUnconfirmed},
		"never answered":         {func(s *scripted) { s.disconnect = hang }, []int{1}, CodeUnconfirmed},
		"the facts not answered": {func(s *scripted) { s.tell = hang }, []int{0}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			engine := newScripted()
			service, timers := connecting(engine)
			started, err := For(service, nil).Start(context.Background(), StartCommand{Connect: true})
			if err != nil {
				t.Fatal(err)
			}
			c.edit(engine)
			fire(t, timers, c.fired...)
			_, err = started.Session.End(context.Background(), EndCommand{})
			if code(err) != c.want || (err == nil) != (c.want == "") || !slices.Equal(engine.said(), slices.Concat(connected, quit)) {
				t.Fatal(err, engine.said())
			}
			if want := []time.Duration{time.Second, 10 * time.Second, time.Second, 16 * time.Second, 5 * time.Second}; !slices.Equal(timers.Durations(), want) {
				t.Fatal(timers.Durations())
			}
		})
	}
}

func TestAnEngineThatLeftByItselfIsAskedNothing(t *testing.T) {
	engine := newScripted()
	session, _ := start(t, engine)
	engine.leave()
	<-session.Over()
	if _, err := session.End(context.Background(), EndCommand{}); code(err) != codeEnded || !slices.Equal(engine.said(), []string{"greet", "close"}) {
		t.Fatal(err, engine.said())
	}
}
