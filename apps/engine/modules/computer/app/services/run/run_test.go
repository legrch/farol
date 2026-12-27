package run

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/pkg/fake"
)

// scripted is an engine that does what a case says and records what it was
// asked. A nil request answers at once; one that hangs waits for its context.
type scripted struct {
	mu    sync.Mutex
	asked []string

	greet, flush, drain func(context.Context) error
	// leaves says whether the end of the input makes it leave, with exit.
	leaves bool
	exit   client.EngineExit

	exited chan struct{}
	once   sync.Once
}

func newScripted() *scripted { return &scripted{leaves: true, exited: make(chan struct{})} }

func hang(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (s *scripted) note(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, what)
}

func (s *scripted) said() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

func (s *scripted) request(ctx context.Context, what string, answer func(context.Context) error) error {
	s.note(what)
	if answer == nil {
		return nil
	}
	return answer(ctx)
}

func (s *scripted) Start(client.EngineLaunch) (client.Engine, error) { return s, nil }
func (s *scripted) Greet(ctx context.Context) (client.EngineIdentity, error) {
	return client.EngineIdentity{ProfileID: "p", BuildID: "b"}, s.request(ctx, "greet", s.greet)
}
func (s *scripted) Flush(ctx context.Context) error { return s.request(ctx, "flush", s.flush) }
func (s *scripted) Drain(ctx context.Context) error { return s.request(ctx, "drain", s.drain) }
func (s *scripted) CloseInput() {
	s.note("close")
	if s.leaves {
		s.leave()
	}
}
func (s *scripted) leave()                  { s.once.Do(func() { close(s.exited) }) }
func (s *scripted) Exited() <-chan struct{} { return s.exited }
func (s *scripted) Exit() client.EngineExit { return s.exit }
func (s *scripted) Kill() {
	s.note("kill")
	s.leave()
}

// fire fires the timers that are asked for, in turn, as each is asked for.
func fire(t *testing.T, timers *fake.Timers, indexes ...int) {
	t.Helper()
	go func() {
		for _, index := range indexes {
			for !timers.Fire(index, time.Time{}) {
				if t.Context().Err() != nil {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
	}()
}

func code(err error) string {
	var said *failure.Error
	if errors.As(err, &said) {
		return said.Code()
	}
	return ""
}

func start(t *testing.T, engine *scripted) (*Session, *fake.Timers) {
	t.Helper()
	timers := &fake.Timers{}
	started, err := New(Dependencies{Engines: engine, Timers: timers}).Start(context.Background(), StartCommand{})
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
		"the close is never answered": {edit: func(s *scripted) { s.drain = hang }, fired: []int{1}, steps: whole, err: CodeUnconfirmed},
		"the close is not drained":    {edit: func(s *scripted) { s.drain = refused }, steps: whole, err: CodeUnconfirmed},
		"the engine never leaves": {edit: func(s *scripted) { s.leaves = false }, fired: []int{2},
			steps: append(slices.Clone(whole), "kill"), err: CodeUnconfirmed},
		"another exit code": {edit: func(s *scripted) { s.exit.Code = 1 }, steps: whole, err: CodeUnconfirmed},
		"a signal":          {edit: func(s *scripted) { s.exit = client.EngineExit{Code: -1, Signalled: true} }, steps: whole, err: CodeUnconfirmed},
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
	session := &Session{engine: unkillable{engine}, timers: timers}
	fire(t, timers, 2, 3)
	if _, err := session.End(context.Background(), EndCommand{}); code(err) != CodeUnconfirmed {
		t.Fatal(err)
	}
	if got := timers.Durations(); got[len(got)-1] != time.Second {
		t.Fatal(got)
	}
}

type unkillable struct{ *scripted }

func (unkillable) Kill() {}

func TestAnEngineThatLeftByItselfIsAskedNothing(t *testing.T) {
	engine := newScripted()
	session, _ := start(t, engine)
	engine.leave()
	<-session.Over()
	if _, err := session.End(context.Background(), EndCommand{}); code(err) != CodeEnded || !slices.Equal(engine.said(), []string{"greet", "close"}) {
		t.Fatal(err, engine.said())
	}
}

func TestAStartThatIsRefusedGivesTheEnginesCode(t *testing.T) {
	answered := failure.New(failure.Refused, "PROFILE_PATH_REFUSED")
	for name, c := range map[string]struct {
		greet error
		left  string
		want  string
	}{
		"answered":             {greet: answered, left: "OTHER_CODE", want: "PROFILE_PATH_REFUSED"},
		"left behind":          {greet: errors.New("ended"), left: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", want: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"answered in words":    {greet: failure.New(failure.Refused, "incompatible backend identity"), want: CodeStartRefused},
		"a path is never said": {greet: errors.New("ended"), left: "/private/path", want: CodeEnded},
		"ended":                {greet: errors.New("ended"), want: CodeEnded},
	} {
		engine := newScripted()
		engine.greet = func(context.Context) error { return c.greet }
		engine.exit = client.EngineExit{Code: 1, Refusal: c.left}
		started, err := New(Dependencies{Engines: engine, Timers: &fake.Timers{}}).Start(context.Background(), StartCommand{})
		if started != nil || code(err) != c.want || !slices.Equal(engine.said(), []string{"greet", "close"}) {
			t.Error(name, err, engine.said())
		}
	}
}

// An engine that refuses and does not leave may still hold the profile, which
// is said in place of the refusal, whether the kill was seen to end it or not.
func TestARefusedStartThatDoesNotLeaveIsUnconfirmed(t *testing.T) {
	for name, fired := range map[string][]int{"killed": {0}, "never reaped": {0, 1}} {
		engine := newScripted()
		engine.leaves = false
		engine.greet = func(context.Context) error { return failure.New(failure.Refused, "PROFILE_PATH_REFUSED") }
		var entry client.EngineEntry = engine
		if len(fired) == 2 {
			entry = immortal{engine}
		}
		timers := &fake.Timers{}
		fire(t, timers, fired...)
		started, err := New(Dependencies{Engines: entry, Timers: timers}).Start(context.Background(), StartCommand{})
		if started != nil || code(err) != CodeUnconfirmed || len(timers.Durations()) != 2 {
			t.Error(name, started, err, timers.Durations())
		}
	}
}

// immortal starts an engine that survives its kill.
type immortal struct{ *scripted }

func (i immortal) Start(client.EngineLaunch) (client.Engine, error) {
	return unkillable{i.scripted}, nil
}

// A start that is given up closes the input and nothing else.
func TestAStartThatIsGivenUp(t *testing.T) {
	for name, c := range map[string]struct {
		leaves bool
		steps  []string
		want   string
	}{
		"the engine leaves":       {leaves: true, steps: []string{"greet", "close"}},
		"the engine never leaves": {steps: []string{"greet", "close", "kill"}, want: CodeUnconfirmed},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		engine := newScripted()
		engine.leaves = c.leaves
		engine.greet = func(ctx context.Context) error {
			cancel()
			return hang(ctx)
		}
		timers := &fake.Timers{}
		if !c.leaves {
			fire(t, timers, 0)
		}
		started, err := New(Dependencies{Engines: engine, Timers: timers}).Start(ctx, StartCommand{})
		if started != nil || code(err) != c.want || (err == nil) != (c.want == "") || !slices.Equal(engine.said(), c.steps) {
			t.Error(name, started, err, engine.said())
		}
	}
}

func TestAStartGivenUpBeforeItBeganStartsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	engine := newScripted()
	if started, err := New(Dependencies{Engines: engine}).Start(ctx, StartCommand{}); started != nil || err != nil || engine.said() != nil {
		t.Fatal(started, err, engine.said())
	}
}

type absent struct{}

func (absent) Start(client.EngineLaunch) (client.Engine, error) {
	return nil, errors.New("fork/exec /private/path")
}

func TestAnEngineThatCannotBeStarted(t *testing.T) {
	if _, err := New(Dependencies{Engines: absent{}}).Start(context.Background(), StartCommand{}); code(err) != CodeNotStarted || err.Error() != CodeNotStarted {
		t.Fatal(err)
	}
}
