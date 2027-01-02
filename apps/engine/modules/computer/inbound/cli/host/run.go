// Package host is the command that hosts an engine without a desktop. It owns
// the flags, the signals, the one line of output and the exit codes; the run
// service owns the steps and their limits.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/legrch/netgex/command"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	runsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/run"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
)

// Name is the exact first argument that selects the command.
const Name = "run"

// The codes of the command's own failures: arguments it does not take, and a
// reader of stdout that was gone before the line that says the engine serves.
const (
	codeArguments = "RUN_ARGUMENTS_INVALID"
	codeUnwritten = "RUN_OUTPUT_UNWRITTEN"
)

// serving is the one line of stdout, written once the engine serves and the
// connector it was asked for runs.
type serving struct {
	Schema    int    `json:"schema"`
	Status    string `json:"status"`
	ProfileID string `json:"profileId"`
	BuildID   string `json:"buildId"`
}

// New returns the command. It exits 0 after an orderly end, 1 after a refused
// start, an engine that ended by itself or an end that is not confirmed, and 2
// for arguments it does not take. A failure is one fixed code on the
// diagnostics, never a path or a value.
func New(bind func(clientport.Diagnostics) runsvc.Host) command.Command {
	return command.Command{
		Name: Name,
		Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			// A reader that is gone fails a write; it does not end the host before
			// it has ended its engine.
			defer pipe.BrokenPipeIsAnError()()
			fail := func(code int, word string) int {
				fmt.Fprintf(diagnostics, "farol run: %s\n", word)
				return code
			}
			start, ok := arguments(args)
			if !ok {
				return fail(2, codeArguments)
			}
			// Each signal asks for the end once; again it ends the host, and the
			// engine leaves as its input ends.
			signalled, ask := context.WithCancel(context.Background())
			defer ask()
			defer once(syscall.SIGINT, ask)()
			defer once(syscall.SIGTERM, ask)()
			return host(bind(diagnostics), start, signalled, out, fail)
		},
	}
}

// host runs one engine until signalled ends or the engine leaves.
func host(engines runsvc.Host, start runsvc.StartEngineCommand, signalled context.Context, out io.Writer, fail func(int, string) int) int {
	started, err := engines.StartEngine(signalled, start)
	if err != nil {
		return fail(1, word(err))
	}
	if started == nil {
		return 0
	}
	var unwritten bool
	if signalled.Err() == nil {
		line, unspelled := json.Marshal(serving{
			Schema:    1,
			Status:    "serving",
			ProfileID: started.ProfileID,
			BuildID:   started.BuildID,
		})
		// A reader that takes nothing blocks the write for good. It must not hold
		// back the end, so the write is left to the process's own.
		written := make(chan error, 1)
		go func() {
			_, err := out.Write(append(line, '\n'))
			written <- errors.Join(unspelled, err)
		}()
		for waiting := true; waiting; {
			select {
			case err := <-written:
				// Nobody can be told that it serves, so it does not stay.
				unwritten, waiting, written = err != nil, err == nil, nil
			case <-signalled.Done():
				waiting = false
			case <-started.Session.Over():
				waiting = false
			}
		}
	}
	if err := started.Session.EndEngine(context.Background()); err != nil {
		return fail(1, word(err))
	}
	if unwritten {
		return fail(1, codeUnwritten)
	}
	return 0
}

// word is the code of a failure of the service, which always carries one.
func word(err error) string {
	var said *failure.Error
	if errors.As(err, &said) {
		return said.Code()
	}
	return runsvc.CodeUnconfirmed
}

// arguments are --state-directory, an absolute clean path, --home, the user's
// home directory where it is not given, --connect and, only with that,
// --tunnel-client. Each is given at most once.
func arguments(args []string) (runsvc.StartEngineCommand, bool) {
	var state, home, tunnel given
	var connect asked
	flags := flag.NewFlagSet(Name, flag.ContinueOnError)
	// The flag package's messages repeat what was given.
	flags.SetOutput(io.Discard)
	flags.Var(&state, "state-directory", "private state directory, which exists")
	flags.Var(&home, "home", "HOME of the engine; the user's own where not given")
	flags.Var(&connect, "connect", "start the connector the profile has saved")
	flags.Var(&tunnel, "tunnel-client", "tunnel client to run, saved in place of the profile's own")
	if flags.Parse(args) != nil || flags.NArg() != 0 || state.count != 1 || home.count > 1 || connect.count > 1 || tunnel.count > 1 {
		return runsvc.StartEngineCommand{}, false
	}
	if home.count == 0 {
		directory, err := os.UserHomeDir()
		if err != nil {
			return runsvc.StartEngineCommand{}, false
		}
		home.value = directory
	}
	if !profile.ValidPath(state.value) || !profile.ValidPath(home.value) ||
		tunnel.count == 1 && (!connect.value || !profile.ValidPath(tunnel.value)) {
		return runsvc.StartEngineCommand{}, false
	}
	return runsvc.StartEngineCommand{
		StateDirectory: state.value,
		Home:           home.value,
		Connect:        connect.value,
		Tunnel:         tunnel.value,
	}, true
}

// given is a flag that knows how often it was given.
type given struct {
	value string
	count int
}

func (o *given) String() string { return o.value }

func (o *given) Set(value string) error {
	o.value, o.count = value, o.count+1
	return nil
}

// asked is a flag without a value that knows how often it was given.
type asked struct {
	value bool
	count int
}

func (o *asked) String() string {
	return strconv.FormatBool(o.value)
}

func (o *asked) Set(value string) (err error) {
	o.count++
	o.value, err = strconv.ParseBool(value)
	return err
}

func (*asked) IsBoolFlag() bool { return true }

// once passes one signal on and then restores what the signal did before.
func once(wanted os.Signal, ask func()) (stop func()) {
	got, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(got, wanted)
	go func() {
		select {
		case <-got:
			signal.Stop(got)
			ask()
		case <-done:
		}
	}()
	return func() {
		signal.Stop(got)
		close(done)
	}
}
