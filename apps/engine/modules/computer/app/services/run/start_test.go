package run

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/pkg/fake"
)

func newScripted() *scripted {
	return &scripted{
		leaves: true,
		exited: make(chan struct{}),
	}
}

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

func (s *scripted) Start(clientport.EngineLaunch) (clientport.Engine, error) { return s, nil }

func (s *scripted) Greet(ctx context.Context) (clientport.EngineIdentity, error) {
	return clientport.EngineIdentity{
		ProfileID: "p",
		BuildID:   "b",
	}, s.request(ctx, "greet", s.greet)
}

func (s *scripted) Prepare(ctx context.Context) error { return s.request(ctx, "prepare", s.prepare) }

func (s *scripted) Tell(ctx context.Context, facts clientport.HostFacts) error {
	s.told = append(s.told, facts)
	return s.request(ctx, "tell", s.tell)
}

func (s *scripted) Connect(ctx context.Context) error { return s.request(ctx, "connect", s.connect) }

func (s *scripted) Disconnect(ctx context.Context, until time.Time) error {
	s.until = until
	return s.request(ctx, "disconnect", s.disconnect)
}

func (s *scripted) Flush(ctx context.Context) error { return s.request(ctx, "flush", s.flush) }

func (s *scripted) Drain(ctx context.Context) error { return s.request(ctx, "drain", s.drain) }

func (s *scripted) Exited() <-chan struct{} { return s.exited }

func (s *scripted) Exit() clientport.EngineExit { return s.exit }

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

func (l *launches) Start(launch clientport.EngineLaunch) (clientport.Engine, error) {
	l.said = append(l.said, launch)
	return l.scripted, nil
}

// programs names every client but one.
type programs struct{}

func (programs) Named(path string) (*tunnel.Executable, error) {
	if path == "/unsafe" {
		return nil, failure.New(failure.Refused, "TUNNEL_CLIENT_EXECUTABLE_UNSAFE")
	}
	return &tunnel.Executable{
		Path:   "/canonical" + path,
		SHA256: "digest",
	}, nil
}

var began = time.Unix(1_000, 0)

func connecting(engine *scripted) (*Service, *fake.Timers) {
	timers := &fake.Timers{}
	return New(Deps{
		Engines:  engine,
		Programs: programs{},
		Timers:   timers,
		Now:      func() time.Time { return began },
	}), timers
}

var (
	connected = []string{"greet", "prepare", "tell", "connect"}
	quit      = []string{"tell", "disconnect", "flush", "drain", "close"}
)

func TestAConnectorIsStartedAndStoppedWithItsHost(t *testing.T) {
	for given, executable := range map[string]*tunnel.Executable{
		"":        nil,
		"/client": {Path: "/canonical/client", SHA256: "digest"},
	} {
		engine := newScripted()
		service, timers := connecting(engine)
		started, err := For(service, nil).StartEngine(context.Background(), StartEngineCommand{
			Home:    "/home",
			Connect: true,
			Tunnel:  given,
		})
		if err != nil || !slices.Equal(engine.said(), connected) || len(timers.Durations()) != 0 {
			t.Fatal(err, engine.said(), timers.Durations())
		}
		if err := started.Session.EndEngine(context.Background()); err != nil || !slices.Equal(engine.said(), slices.Concat(connected, quit)) {
			t.Fatal(err, engine.said())
		}
		facts := clientport.HostFacts{
			Home:   "/home",
			Tunnel: executable,
		}
		if len(engine.told) != 2 || !reflect.DeepEqual(engine.told[0], facts) || !engine.told[1].Quitting || !engine.until.Equal(began.Add(8*time.Second)) {
			t.Fatal(engine.told, engine.until)
		}
		if engine.told[1].Quitting = false; !reflect.DeepEqual(engine.told[1], facts) {
			t.Fatal(engine.told[1])
		}
	}
}

// An engine that serves without the connector it was started for is ended in
// order, and the code is that of the start.
func TestAStartWithoutItsConnectorFails(t *testing.T) {
	for name, c := range map[string]struct {
		edit  func(*scripted)
		steps []string
		want  string
	}{
		"refused": {func(s *scripted) {
			s.connect = func(context.Context) error { return failure.New(failure.Refused, "CONNECTOR_START_FAILED") }
		}, slices.Concat(connected, quit), "CONNECTOR_START_FAILED"},
		"the facts are not taken": {func(s *scripted) {
			s.tell = func(context.Context) error { return failure.New(failure.Unknown, "RUN_ANSWER_INVALID") }
		}, slices.Concat([]string{"greet", "prepare", "tell"}, quit), "RUN_ANSWER_INVALID"},
		"nothing was asked for yet": {func(s *scripted) {
			s.prepare = func(context.Context) error { return failure.New(failure.Unknown, "RUN_ANSWER_INVALID") }
		}, []string{"greet", "prepare", "flush", "drain", "close"}, "RUN_ANSWER_INVALID"},
		"its stop is not confirmed": {func(s *scripted) {
			s.connect = func(context.Context) error { return failure.New(failure.Unknown, "CONNECTOR_START_FAILED") }
			s.disconnect = func(context.Context) error { return failure.New(failure.Unknown, "CONNECTOR_STOP_UNCONFIRMED") }
		}, slices.Concat(connected, quit), CodeUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			engine := newScripted()
			c.edit(engine)
			service, _ := connecting(engine)
			started, err := For(service, nil).StartEngine(context.Background(), StartEngineCommand{Connect: true})
			if started != nil || code(err) != c.want || !slices.Equal(engine.said(), c.steps) {
				t.Fatal(started, err, engine.said())
			}
		})
	}
	engine := newScripted()
	service, _ := connecting(engine)
	if _, err := For(service, nil).StartEngine(context.Background(), StartEngineCommand{
		Connect: true,
		Tunnel:  "/unsafe",
	}); code(err) != "TUNNEL_CLIENT_EXECUTABLE_UNSAFE" || len(engine.said()) != 0 {
		t.Fatal(err, engine.said())
	}
}

// An engine that dies while its connector is started is asked nothing more: it
// is reported as one that left by itself, with the code it left behind.
func TestAnEngineThatDiesDuringTheConnectorsStart(t *testing.T) {
	silent := func(context.Context) error { return clientport.ErrEngineSilent }
	for step, edit := range map[string]func(*scripted){
		"prepare": func(s *scripted) { s.prepare = silent },
		"tell":    func(s *scripted) { s.tell = silent },
		"connect": func(s *scripted) { s.connect = silent },
	} {
		for want, exit := range map[string]clientport.EngineExit{
			codeEnded:       {Code: 2},
			"STORE_LOST":    {Code: 1, Refusal: "STORE_LOST"},
			CodeUnconfirmed: {},
		} {
			engine := newScripted()
			edit(engine)
			engine.exit = exit
			service, timers := connecting(engine)
			steps := append(slices.Clone(connected[:slices.Index(connected, step)+1]), "close")
			// One that holds on to its life is killed.
			if want == CodeUnconfirmed {
				engine.leaves, steps = false, append(steps, "kill")
				fire(t, timers, 0)
			}
			started, err := For(service, nil).StartEngine(context.Background(), StartEngineCommand{Connect: true})
			if started != nil || code(err) != want || !slices.Equal(engine.said(), steps) {
				t.Error(step, want, started, err, engine.said())
			}
		}
	}
}

// A signal that comes while an engine is ended does not undo why it is ended.
func TestASignalAfterARefusedStartKeepsItsCode(t *testing.T) {
	engine := newScripted()
	ctx, ask := context.WithCancel(context.Background())
	engine.connect = func(context.Context) error { return failure.New(failure.Refused, "CONNECTOR_START_FAILED") }
	engine.disconnect = func(context.Context) error { ask(); return nil }
	service, _ := connecting(engine)
	started, err := For(service, nil).StartEngine(ctx, StartEngineCommand{Connect: true})
	if started != nil || code(err) != "CONNECTOR_START_FAILED" || !slices.Equal(engine.said(), slices.Concat(connected, quit)) {
		t.Fatal(started, err, engine.said())
	}
}

// The signal ends the wait for a start; the stop ends the start itself.
func TestASignalDuringTheConnectorsStartStopsIt(t *testing.T) {
	for stop, want := range map[error]string{
		nil:                               "",
		failure.New(failure.Unknown, "X"): CodeUnconfirmed,
	} {
		engine := newScripted()
		ctx, ask := context.WithCancel(context.Background())
		engine.connect = func(ctx context.Context) error { ask(); return hang(ctx) }
		engine.disconnect = func(context.Context) error { return stop }
		service, _ := connecting(engine)
		started, err := For(service, nil).StartEngine(ctx, StartEngineCommand{Connect: true})
		if started != nil || code(err) != want || (err == nil) != (want == "") || !slices.Equal(engine.said(), slices.Concat(connected, quit)) {
			t.Fatal(started, err, engine.said())
		}
	}
}

func TestAStartThatIsRefusedGivesTheEnginesCode(t *testing.T) {
	answered := failure.New(failure.Refused, "PROFILE_PATH_REFUSED")
	for name, c := range map[string]struct {
		greet error
		left  string
		want  string
	}{
		"answered": {greet: answered, left: "OTHER_CODE", want: "PROFILE_PATH_REFUSED"},
		"left behind": {
			greet: errors.New("ended"),
			left:  "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
			want:  "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		},
		"answered in words": {
			greet: failure.New(failure.Refused, "incompatible backend identity"),
			want:  codeStartRefused,
		},
		"a path is never said": {greet: errors.New("ended"), left: "/private/path", want: codeEnded},
		"ended":                {greet: errors.New("ended"), want: codeEnded},
	} {
		engine := newScripted()
		engine.greet = func(context.Context) error { return c.greet }
		engine.exit = clientport.EngineExit{
			Code:    1,
			Refusal: c.left,
		}
		started, err := For(New(Deps{
			Engines: engine,
			Timers:  &fake.Timers{},
		}), nil).StartEngine(context.Background(), StartEngineCommand{})
		if started != nil || code(err) != c.want || !slices.Equal(engine.said(), []string{"greet", "close"}) {
			t.Error(name, err, engine.said())
		}
	}
}

// An engine that refuses and does not leave may still hold the profile, which
// is said in place of the refusal, whether the kill was seen to end it or not.
func TestARefusedStartThatDoesNotLeaveIsUnconfirmed(t *testing.T) {
	for name, fired := range map[string][]int{
		"killed":       {0},
		"never reaped": {0, 1},
	} {
		engine := newScripted()
		engine.leaves = false
		engine.greet = func(context.Context) error { return failure.New(failure.Refused, "PROFILE_PATH_REFUSED") }
		var entry clientport.EngineEntry = engine
		if len(fired) == 2 {
			entry = immortal{engine}
		}
		timers := &fake.Timers{}
		fire(t, timers, fired...)
		started, err := For(New(Deps{
			Engines: entry,
			Timers:  timers,
		}), nil).StartEngine(context.Background(), StartEngineCommand{})
		if started != nil || code(err) != CodeUnconfirmed || len(timers.Durations()) != 2 {
			t.Error(name, started, err, timers.Durations())
		}
	}
}

// immortal starts an engine that survives its kill.
type immortal struct {
	*scripted
}

func (i immortal) Start(clientport.EngineLaunch) (clientport.Engine, error) {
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
		started, err := For(New(Deps{
			Engines: engine,
			Timers:  timers,
		}), nil).StartEngine(ctx, StartEngineCommand{})
		if started != nil || code(err) != c.want || (err == nil) != (c.want == "") || !slices.Equal(engine.said(), c.steps) {
			t.Error(name, started, err, engine.said())
		}
	}
}

func TestAStartGivenUpBeforeItBeganStartsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	engine := newScripted()
	if started, err := For(New(Deps{Engines: engine}), nil).StartEngine(ctx, StartEngineCommand{}); started != nil || err != nil || engine.said() != nil {
		t.Fatal(started, err, engine.said())
	}
}

type absent struct{}

func (absent) Start(clientport.EngineLaunch) (clientport.Engine, error) {
	return nil, errors.New("fork/exec /private/path")
}

func TestAnEngineThatCannotBeStarted(t *testing.T) {
	if _, err := For(New(Deps{Engines: absent{}}), nil).StartEngine(context.Background(), StartEngineCommand{}); code(err) != codeNotStarted || err.Error() != codeNotStarted {
		t.Fatal(err)
	}
}

func TestStartKeepsTheHandshakeOutcome(t *testing.T) {
	for reason, kind := range map[string]failure.Kind{
		"FRESH_SESSION_CLAIM_BUSY": failure.Refused,
		"ENGINE_UNAVAILABLE":       failure.Unavailable,
		"STARTUP_UNCONFIRMED":      failure.Unknown,
		"PROFILE_CLEANUP_UNKNOWN":  failure.Unknown,
	} {
		engine := newScripted()
		engine.greet = func(context.Context) error { return failure.New(kind, reason) }
		service, _ := connecting(engine)
		started, err := For(service, nil).StartEngine(context.Background(), StartEngineCommand{})
		var result *failure.Error
		if started != nil || !errors.As(err, &result) || result.Kind() != kind || result.Code() != reason || failure.Of(err) != kind {
			t.Error(reason, err, failure.Of(err))
		}
	}
}
