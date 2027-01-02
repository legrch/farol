package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	runsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/pkg/clock"
)

// engine is one that serves, or refuses the handshake, and records its launch.
type engine struct {
	launches []clientport.EngineLaunch
	refusal  error
	// told are the facts, unconnected how the connector's start fails.
	told        []clientport.HostFacts
	unconnected error
	// gone: it leaves as soon as it has served.
	gone   bool
	closed int
	// greeted is called as it answers the handshake.
	greeted func()
	exited  chan struct{}
	once    sync.Once
}

// leave ends the process, once.
func (e *engine) leave() { e.once.Do(func() { close(e.exited) }) }

func (e *engine) Start(launch clientport.EngineLaunch) (clientport.Engine, error) {
	e.launches = append(e.launches, launch)
	e.exited = make(chan struct{})
	return e, nil
}
func (e *engine) Greet(context.Context) (clientport.EngineIdentity, error) {
	if e.gone {
		e.leave()
	}
	if e.greeted != nil {
		e.greeted()
	}
	return clientport.EngineIdentity{
		ProfileID: "p",
		BuildID:   "b",
	}, e.refusal
}
func (e *engine) Prepare(context.Context) error { return nil }
func (e *engine) Tell(_ context.Context, facts clientport.HostFacts) error {
	e.told = append(e.told, facts)
	return nil
}
func (e *engine) Connect(context.Context) error               { return e.unconnected }
func (e *engine) Disconnect(context.Context, time.Time) error { return nil }
func (e *engine) Flush(context.Context) error                 { return nil }
func (e *engine) Drain(context.Context) error                 { return nil }
func (e *engine) CloseInput() {
	e.closed++
	e.leave()
}
func (e *engine) Exited() <-chan struct{}     { return e.exited }
func (e *engine) Exit() clientport.EngineExit { return clientport.EngineExit{} }
func (e *engine) Kill()                       {}

// output is a stdout that takes the line, or a reader that is gone.
type output struct {
	bytes.Buffer
	gone bool
	// wrote is called after a write that was taken.
	wrote func()
}

func (o *output) Write(data []byte) (int, error) {
	if o.gone {
		return 0, errors.New("broken pipe")
	}
	if o.wrote != nil {
		defer o.wrote()
	}
	return o.Buffer.Write(data)
}
func (*output) Close() error { panic("stdout was closed") }

func execute(e *engine, out *output, args ...string) (int, string) {
	service := runsvc.New(runsvc.Deps{
		Engines:  e,
		Programs: programs{},
		Timers:   clock.System{},
		Now:      time.Now,
	})
	command := New(func(diagnostics clientport.Diagnostics) runsvc.Host { return runsvc.For(service, diagnostics) })
	var diagnostics bytes.Buffer
	code := command.Run(args, nil, out, &diagnostics)
	return code, diagnostics.String()
}

type programs struct{}

func (programs) Named(path string) (*tunnel.Executable, error) {
	return &tunnel.Executable{Path: path}, nil
}

func TestTheConnectorIsStartedWhereAsked(t *testing.T) {
	for want, args := range map[string][]string{
		"none":    nil,
		"saved":   {"--connect"},
		"/client": {"--connect", "--tunnel-client=/client"},
	} {
		e := &engine{}
		out := &output{wrote: func() { e.leave() }}
		execute(e, out, append([]string{"--state-directory=/s", "--home=/h"}, args...)...)
		got := "none"
		if len(e.told) > 0 {
			got = "saved"
			if named := e.told[0].Tunnel; named != nil {
				got = named.Path
			}
		}
		if got != want || out.Len() == 0 {
			t.Error(want, got, out.String())
		}
	}
}

func TestAConnectorThatDoesNotStartLeavesNoHost(t *testing.T) {
	e, out := &engine{unconnected: failure.New(failure.Refused, "CONNECTOR_START_FAILED")}, &output{}
	code, diagnostics := execute(e, out, "--state-directory=/s", "--home=/h", "--connect")
	if code != 1 || diagnostics != "farol run: CONNECTOR_START_FAILED\n" || out.Len() != 0 || e.closed != 1 {
		t.Fatal(code, diagnostics, out.String(), e.closed)
	}
}

// The engine's diagnostics are the command's own.
func TestTheEngineWritesItsDiagnosticsToTheRun(t *testing.T) {
	e := &engine{}
	out := &output{wrote: func() {
		_, _ = e.launches[0].Diagnostics.Write([]byte("from the engine\n"))
		e.leave()
	}}
	_, diagnostics := execute(e, out, "--state-directory=/s", "--home=/h")
	if diagnostics != "from the engine\nfarol run: RUN_ENGINE_ENDED\n" {
		t.Fatal(diagnostics)
	}
}

func TestTheCommandIsRun(t *testing.T) {
	if command := New(nil); command.Name != "run" {
		t.Fatal(command.Name)
	}
}

func TestArgumentsThatAreNotTaken(t *testing.T) {
	const line = "farol run: RUN_ARGUMENTS_INVALID\n"
	for name, args := range map[string][]string{
		"nothing":              nil,
		"no state":             {"--home=/h"},
		"empty state":          {"--state-directory="},
		"relative state":       {"--state-directory=state"},
		"unclean state":        {"--state-directory=/s/../s"},
		"repeated state":       {"--state-directory=/s", "--state-directory=/s"},
		"relative home":        {"--state-directory=/s", "--home=h"},
		"empty home":           {"--state-directory=/s", "--home="},
		"repeated home":        {"--state-directory=/s", "--home=/h", "--home=/h"},
		"an owner":             {"--state-directory=/s", "--owner=o"},
		"client alone":         {"--state-directory=/s", "--tunnel-client=/c"},
		"relative client":      {"--state-directory=/s", "--connect", "--tunnel-client=c"},
		"empty client":         {"--state-directory=/s", "--connect", "--tunnel-client="},
		"repeated client":      {"--state-directory=/s", "--connect", "--tunnel-client=/c", "--tunnel-client=/c"},
		"repeated connect":     {"--state-directory=/s", "--connect", "--connect"},
		"contradicted connect": {"--state-directory=/s", "--connect", "--connect=false"},
		"undecided connect":    {"--state-directory=/s", "--connect=perhaps"},
		"client not connected": {"--state-directory=/s", "--connect=false", "--tunnel-client=/c"},
		"positional":           {"--state-directory=/s", "/private/value"},
		"unknown":              {"--/private/value"},
		"help":                 {"--help"},
	} {
		e, out := &engine{}, &output{}
		if code, diagnostics := execute(e, out, args...); code != 2 || diagnostics != line || out.Len() != 0 || e.launches != nil {
			t.Error(name, code, diagnostics, out.String())
		}
	}
}

func TestHomeIsTheUsersWhereNotGiven(t *testing.T) {
	t.Setenv("HOME", "/users/own")
	for want, args := range map[string][]string{
		"/users/own": {"--state-directory", "/s"},
		"/h":         {"--state-directory=/s", "--home=/h"},
	} {
		e := &engine{gone: true}
		execute(e, &output{}, args...)
		if len(e.launches) != 1 || e.launches[0].StateDirectory != "/s" || e.launches[0].Home != want {
			t.Fatal(want, e.launches)
		}
	}
}

func TestOneLineSaysItServesAndAnEngineThatLeavesIsAFailure(t *testing.T) {
	e := &engine{}
	out := &output{wrote: func() { e.leave() }}
	code, diagnostics := execute(e, out, "--state-directory=/s", "--home=/h")
	if code != 1 || diagnostics != "farol run: RUN_ENGINE_ENDED\n" || out.String() != `{"schema":1,"status":"serving","profileId":"p","buildId":"b"}`+"\n" {
		t.Fatal(code, diagnostics, out.String())
	}
}

func TestARefusedStartSaysTheCodeAndNothingElse(t *testing.T) {
	out := &output{}
	code, diagnostics := execute(&engine{refusal: failure.New(failure.Refused, "PROFILE_PATH_REFUSED")}, out, "--state-directory=/s", "--home=/h")
	if code != 1 || diagnostics != "farol run: PROFILE_PATH_REFUSED\n" || out.Len() != 0 {
		t.Fatal(code, diagnostics, out.String())
	}
}

// A reader that is gone cannot be told that the engine serves, so the engine is
// ended at once.
func TestAnUnwrittenLineEndsTheEngine(t *testing.T) {
	e := &engine{}
	code, diagnostics := execute(e, &output{gone: true}, "--state-directory=/s", "--home=/h")
	if code != 1 || diagnostics != "farol run: RUN_OUTPUT_UNWRITTEN\n" || e.closed != 1 {
		t.Fatal(code, diagnostics, e.closed)
	}
}

// stuck is a stdout whose reader takes nothing.
type stuck struct {
	released chan struct{}
}

func (s stuck) Write([]byte) (int, error) { <-s.released; return 0, errors.New("released") }

func TestAStuckReaderHoldsBackNoEnd(t *testing.T) {
	out := stuck{make(chan struct{})}
	defer close(out.released)
	fail := func(code int, word string) int { t.Log(word); return code }
	service := func(e *engine) runsvc.Host {
		return runsvc.For(runsvc.New(runsvc.Deps{
			Engines: e,
			Timers:  clock.System{},
		}), nil)
	}
	if code := host(service(&engine{gone: true}), runsvc.StartEngineCommand{}, context.Background(), out, fail); code != 1 {
		t.Fatal("an engine that left:", code)
	}
	signalled, ask := context.WithCancel(context.Background())
	e := &engine{greeted: func() { time.AfterFunc(50*time.Millisecond, ask) }}
	if code := host(service(e), runsvc.StartEngineCommand{}, signalled, out, fail); code != 0 || e.closed != 1 {
		t.Fatal("a signal:", code, e.closed)
	}
}

// A signal asks once.
func TestOncePassesOneSignalOn(t *testing.T) {
	asked := make(chan struct{}, 2)
	stop := once(syscall.SIGUSR1, func() { asked <- struct{}{} })
	defer stop()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	<-asked
}
