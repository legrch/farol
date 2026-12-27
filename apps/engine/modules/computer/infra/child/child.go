//go:build darwin || linux

// Package child starts this binary as the engine of a host and speaks the
// desktop's wire to it over its standard streams, one request at a time.
package child

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/profile"
)

// owner is who a profile's sessions belong to. A profile has one owner,
// whoever hosts it, so this is the desktop's.
const owner = "owner-desktop"

// unstated is the profile ID of a greeting by a host that cannot know it: the
// engine opens the profile and its answer names it.
const unstated = "unstated"

// codeAnswer is the failure of an answer that is not what was asked for.
const codeAnswer = "RUN_ANSWER_INVALID"

// leftover is how long the streams of a process that left stay open, for a
// program it started and that still holds them.
const leftover = 500 * time.Millisecond

var errEnded = errors.New("the engine's answers ended")

// Entry starts engines of one build. Executable is the engine's binary, this
// process's own where it is empty.
type Entry struct {
	BuildID    string
	Executable string
}

var _ client.EngineEntry = Entry{}

// Start starts the engine as the desktop starts one: a fresh session. It has a
// process group of its own, so that a terminal's signal reaches only the host,
// and its input is a pipe whose only other end is the host's, so that a killed
// host ends it.
func (e Entry) Start(launch client.EngineLaunch) (client.Engine, error) {
	executable := e.Executable
	if executable == "" {
		var err error
		if executable, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	input, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	read, output, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, input.Close(), write.Close())
	}
	said := &diagnostics{out: launch.Diagnostics}
	command := exec.Command(executable, "serve", "--startup-mode=fresh",
		"--host-lifetime="+profile.NewID(), "--child-launch="+profile.NewID(),
		"--state-directory="+launch.StateDirectory, "--owner="+owner, "--home="+launch.Home)
	command.Env = environment(os.Environ())
	command.Stdin, command.Stdout, command.Stderr = input, output, said
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = leftover
	err = command.Start()
	// The child has its own copies of these ends, or there is no child.
	_, _ = input.Close(), output.Close()
	if err != nil {
		return nil, errors.Join(err, write.Close(), read.Close())
	}
	child := &engine{buildID: e.BuildID, command: command, input: write, said: said, nonce: profile.NewID(),
		frames: make(chan []byte), closed: make(chan struct{}), exited: make(chan struct{})}
	go child.receive(read)
	go child.wait(read)
	return child, nil
}

// environment is the host's own for its engine. The engine asks GitHub itself
// and trusts only the machine's authorities, so it is told of no others, as the
// desktop does.
func environment(own []string) []string {
	return slices.DeleteFunc(slices.Clone(own), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "SSL_CERT_FILE" || name == "SSL_CERT_DIR"
	})
}

// engine is one child process. Its requests are made one after another; a late
// answer to one that was given up is passed over.
type engine struct {
	buildID string
	command *exec.Cmd
	input   *os.File
	said    *diagnostics
	nonce   string
	sent    int
	context *wire.Context
	// frames are the engine's answers until closed, after which none is kept.
	frames chan []byte
	closed chan struct{}
	once   sync.Once
	exited chan struct{}
	exit   client.EngineExit
}

func (e *engine) receive(read *os.File) {
	defer close(e.frames)
	defer read.Close()
	for {
		frame, err := ipc.ReadFrame(read)
		if err != nil {
			return
		}
		select {
		case e.frames <- frame:
		case <-e.closed:
		}
	}
}

func (e *engine) wait(read *os.File) {
	// The state says how it left; the error adds nothing to that.
	_ = e.command.Wait()
	state := e.command.ProcessState
	e.exit = client.EngineExit{Code: -1, Refusal: e.said.refusal()}
	if state != nil {
		e.exit.Code = state.ExitCode()
		status, ok := state.Sys().(syscall.WaitStatus)
		e.exit.Signalled = ok && status.Signaled()
	}
	// A program it started may hold its stdout; the reader still ends. A reader
	// that ended has closed the file, and then there is nothing to bound.
	_ = read.SetReadDeadline(time.Now().Add(leftover))
	close(e.exited)
}

// Exited is closed once the process was reaped.
func (e *engine) Exited() <-chan struct{} { return e.exited }

// Exit is how the process left, once Exited is closed.
func (e *engine) Exit() client.EngineExit { return e.exit }

// CloseInput ends the engine's input and drops what it still answers.
func (e *engine) CloseInput() {
	e.once.Do(func() {
		close(e.closed)
		_ = e.input.Close()
	})
}

// Kill ends exactly this process: once it was reaped, nothing is signalled.
func (e *engine) Kill() { _ = e.command.Process.Kill() }

// Greet makes the handshake of this build.
func (e *engine) Greet(ctx context.Context) (client.EngineIdentity, error) {
	none := client.EngineIdentity{}
	response, err := e.call(ctx, "core.handshake", "", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: e.buildID, ProfileId: unstated})
	if err != nil {
		return none, err
	}
	if response.Error != nil {
		return none, failure.New(failure.Refused, response.Error.Message)
	}
	var identity wire.Identity
	if response.Result == nil || response.Result.Status != "ok" || wire.Validate("Identity", response.Result.Data) != nil ||
		json.Unmarshal(response.Result.Data, &identity) != nil || identity.BuildId != e.buildID ||
		identity.ProtocolMajor != wire.ProtocolMajor || identity.ProtocolMinor != wire.ProtocolMinor ||
		response.Result.Context != (wire.Context{ProfileId: identity.ProfileId, BackendGeneration: identity.BackendGeneration}) {
		return none, failure.New(failure.Refused, codeAnswer)
	}
	e.context = &response.Result.Context
	return client.EngineIdentity{ProfileID: identity.ProfileId, BuildID: identity.BuildId}, nil
}

// Flush is the closing flush of the operations log. The host records nothing of
// its own there, so it sends no counts.
func (e *engine) Flush(ctx context.Context) error {
	closing := true
	// The log names a writer by the time it began and a random ID.
	writer := pad(time.Now().UnixMilli()) + "-" + e.nonce
	_, err := e.done(ctx, "operation.log.flush", "", wire.OperationLogFlushRequest{Writer: writer, Closing: &closing})
	return err
}

// Drain closes the fresh session.
func (e *engine) Drain(ctx context.Context) error {
	data, err := e.done(ctx, "core.fresh.close", profile.NewID(), wire.CoreFreshClose{})
	if err != nil {
		return err
	}
	var answer wire.CoreFreshClosed
	if wire.Validate("CoreFreshClosed", data) != nil || json.Unmarshal(data, &answer) != nil || !answer.Drained {
		return failure.New(failure.Unknown, codeAnswer)
	}
	return nil
}

// done is the data of a request that the engine carried out.
func (e *engine) done(ctx context.Context, method, operation string, body any) ([]byte, error) {
	response, err := e.call(ctx, method, operation, body)
	if err != nil {
		return nil, err
	}
	if response.Result == nil || response.Result.Status != "ok" {
		return nil, failure.New(failure.Unknown, codeAnswer)
	}
	return response.Result.Data, nil
}

// call sends one request and waits for the answer that carries its ID.
func (e *engine) call(ctx context.Context, method, operation string, body any) (wire.Response, error) {
	var none wire.Response
	raw, err := json.Marshal(body)
	if err != nil {
		return none, err
	}
	e.sent++
	id := "desktop-call:" + e.nonce + ":" + strconv.Itoa(e.sent)
	request := wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: e.context, Body: raw}}
	if operation != "" {
		request.Params.OperationId = &operation
	}
	data, err := json.Marshal(request)
	if err != nil {
		return none, err
	}
	// An engine that already refused and left still has its answer to be read.
	written := ipc.WriteFrame(e.input, data)
	for {
		select {
		case frame, open := <-e.frames:
			if !open {
				return none, errors.Join(errEnded, written)
			}
			var response wire.Response
			if ipc.ValidateJSON(frame) != nil || wire.Validate("Response", frame) != nil || json.Unmarshal(frame, &response) != nil {
				return none, failure.New(failure.Unknown, codeAnswer)
			}
			if response.Id == nil || *response.Id != id {
				continue
			}
			if response.Result != nil && !e.answers(*response.Result, id, operation) {
				return none, failure.New(failure.Unknown, codeAnswer)
			}
			return response, nil
		case <-ctx.Done():
			return none, ctx.Err()
		}
	}
}

// answers reports whether an outcome is that of this request to this backend, as
// the desktop judges it. Another one proves nothing of what was asked.
func (e *engine) answers(outcome wire.Outcome, id, operation string) bool {
	given := ""
	if outcome.OperationId != nil {
		given = *outcome.OperationId
	}
	return outcome.RequestId == id && given == operation && (e.context == nil || outcome.Context == *e.context)
}

// pad is a time in milliseconds in the 13 digits a writer's name begins with.
func pad(millis int64) string {
	text := strconv.FormatInt(millis, 10)
	return strings.Repeat("0", max(0, 13-len(text))) + text
}

// refused is the line serve leaves on its standard error where it will not
// serve, whose last word is the code.
var refused = regexp.MustCompile(`^farol backend: (?:.*: )?([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+|[a-z]+(?:_[a-z]+)+)(?: \([a-z-]+\))?$`)

// lineBound is how much of one line is kept to find a refusal in it.
const lineBound = 1024

// diagnostics passes the engine's standard error on as it comes and keeps the
// code of a refusal. A reader that is gone must not end the engine's writes, so
// every write is taken.
type diagnostics struct {
	out  io.Writer
	mu   sync.Mutex
	line []byte
	code string
}

func (d *diagnostics) Write(data []byte) (int, error) {
	if d.out != nil {
		_, _ = d.out.Write(data)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for rest := data; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte{'\n'})
		d.line = append(d.line, part[:min(len(part), lineBound-len(d.line))]...)
		if whole {
			// A line that fills the bound was cut, and its end is not its code.
			if found := refused.FindSubmatch(d.line); found != nil && len(d.line) < lineBound {
				d.code = string(found[1])
			}
			d.line = d.line[:0]
		}
		rest = after
	}
	return len(data), nil
}

func (d *diagnostics) refusal() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.code
}
