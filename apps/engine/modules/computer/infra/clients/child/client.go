//go:build darwin || linux

// Package child starts this binary as the engine of a host and speaks the
// desktop's wire to it over its standard streams, one request at a time.
package child

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// unstated is the profile ID of a greeting by a host that cannot know it: the
// engine opens the profile and its answer names it.
const unstated = "unstated"

// codeAnswer is the failure of an answer that is not what was asked for.
const codeAnswer = "RUN_ANSWER_INVALID"

// leftover is how long the streams of a process that left stay open, for a
// program it started and that still holds them.
const leftover = 500 * time.Millisecond

// Client starts engines of one build. Executable is the engine's binary, this
// process's own where it is empty.
type Client struct {
	BuildID    string
	Executable string
}

var _ clientport.EngineEntry = Client{}

// engine is one child process. Its requests are made one after another; a late
// answer to one that was given up is passed over.
type engine struct {
	buildID string
	command *exec.Cmd
	input   *os.File
	said    *diagnostics
	nonce   string
	// temp is TMPDIR of what the engine starts.
	temp string
	// sent counts the requests, told the facts.
	sent int
	told int
	// cut says that a frame was not written whole: none after it can be read.
	cut     bool
	context *wire.Context
	// frames are the engine's answers until closed, after which none is kept.
	frames chan []byte
	closed chan struct{}
	once   sync.Once
	exited chan struct{}
	exit   clientport.EngineExit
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
	e.exit = clientport.EngineExit{
		Code:    -1,
		Refusal: e.said.refusal(),
	}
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
func (e *engine) Exit() clientport.EngineExit { return e.exit }

// CloseInput ends the engine's input and drops what it still answers.
func (e *engine) CloseInput() {
	e.once.Do(func() {
		close(e.closed)
		_ = e.input.Close()
	})
}

// Kill ends exactly this process: once it was reaped, nothing is signalled.
func (e *engine) Kill() {
	_ = e.command.Process.Kill()
}
