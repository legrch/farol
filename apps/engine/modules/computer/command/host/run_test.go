package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	"github.com/legrch/farol/pkg/clock"
)

// engine is one that serves, or refuses the handshake, and records its launch.
type engine struct {
	launches []client.EngineLaunch
	refusal  error
	// gone: it leaves as soon as it has served.
	gone   bool
	closed int
	exited chan struct{}
}

func (e *engine) Start(launch client.EngineLaunch) (client.Engine, error) {
	e.launches = append(e.launches, launch)
	e.exited = make(chan struct{})
	return e, nil
}
func (e *engine) Greet(context.Context) (client.EngineIdentity, error) {
	if e.gone {
		close(e.exited)
	}
	return client.EngineIdentity{ProfileID: "p", BuildID: "b"}, e.refusal
}
func (e *engine) Flush(context.Context) error { return nil }
func (e *engine) Drain(context.Context) error { return nil }
func (e *engine) CloseInput() {
	if e.closed++; !e.gone {
		close(e.exited)
	}
}
func (e *engine) Exited() <-chan struct{} { return e.exited }
func (e *engine) Exit() client.EngineExit { return client.EngineExit{} }
func (e *engine) Kill()                   {}

// output is a stdout that takes the line, or a reader that is gone.
type output struct {
	bytes.Buffer
	gone bool
}

func (o *output) Write(data []byte) (int, error) {
	if o.gone {
		return 0, errors.New("broken pipe")
	}
	return o.Buffer.Write(data)
}
func (*output) Close() error { panic("stdout was closed") }

func execute(e *engine, out *output, args ...string) (int, string) {
	command := New(run.New(run.Dependencies{Engines: e, Timers: clock.System{}}))
	var diagnostics bytes.Buffer
	code := command.Run(args, nil, out, &diagnostics)
	return code, diagnostics.String()
}

func TestTheCommandIsRun(t *testing.T) {
	if command := New(nil); command.Name != "run" {
		t.Fatal(command.Name)
	}
}

func TestArgumentsThatAreNotTaken(t *testing.T) {
	const line = "farol run: RUN_ARGUMENTS_INVALID\n"
	for name, args := range map[string][]string{
		"nothing":        nil,
		"no state":       {"--home=/h"},
		"empty state":    {"--state-directory="},
		"relative state": {"--state-directory=state"},
		"unclean state":  {"--state-directory=/s/../s"},
		"repeated state": {"--state-directory=/s", "--state-directory=/s"},
		"relative home":  {"--state-directory=/s", "--home=h"},
		"empty home":     {"--state-directory=/s", "--home="},
		"repeated home":  {"--state-directory=/s", "--home=/h", "--home=/h"},
		"an owner":       {"--state-directory=/s", "--owner=o"},
		"positional":     {"--state-directory=/s", "/private/value"},
		"unknown":        {"--/private/value"},
		"help":           {"--help"},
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
	out := &output{}
	code, diagnostics := execute(&engine{gone: true}, out, "--state-directory=/s", "--home=/h")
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
