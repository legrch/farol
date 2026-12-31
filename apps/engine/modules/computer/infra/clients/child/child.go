//go:build darwin || linux

// Package child starts this binary as the engine of a host and speaks the
// desktop's wire to it over its standard streams, one request at a time.
package child

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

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

// Client starts engines of one build. Executable is the engine's binary, this
// process's own where it is empty.
type Client struct {
	BuildID    string
	Executable string
}

var _ client.EngineEntry = Client{}

// Start starts the engine as the desktop starts one: a fresh session. It has a
// process group of its own, so that a terminal's signal reaches only the host,
// and its input is a pipe whose only other end is the host's, so that a killed
// host ends it.
func (e Client) Start(launch client.EngineLaunch) (client.Engine, error) {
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
	child := &engine{buildID: e.BuildID, command: command, input: write, said: said, nonce: profile.NewID(), temp: filepath.Clean(os.TempDir()),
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
	// temp is TMPDIR of what the engine starts.
	temp string
	// sent counts the requests, told the facts.
	sent, told int
	// cut says that a frame was not written whole: none after it can be read.
	cut     bool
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
func (e *engine) Kill() {
	_ = e.command.Process.Kill()
}
