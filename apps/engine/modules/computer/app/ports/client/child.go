package client

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ErrEngineSilent is the failure of a request to an engine that answers nothing
// more: its answers ended, or its input cannot be written.
var ErrEngineSilent = errors.New("the engine answers nothing more")

// EngineLaunch is what the host of an engine says about the start it asks for.
// Diagnostics takes what the engine writes on its standard error.
type EngineLaunch struct {
	StateDirectory string
	Home           string
	Diagnostics    Diagnostics
}

// Diagnostics takes diagnostic bytes as they come.
type Diagnostics interface {
	Write([]byte) (int, error)
}

// EngineIdentity is what a serving engine says it is.
type EngineIdentity struct {
	ProfileID string
	BuildID   string
}

// HostFacts is what an engine is told of the host it serves under.
type HostFacts struct {
	Home string
	// Tunnel is the tunnel client of this host, which the engine checks and saves
	// where it is not the saved one. Nil leaves the saved one.
	Tunnel   *tunnel.Executable
	Quitting bool
}

// TunnelPrograms names a tunnel client that the owner picked by its path.
type TunnelPrograms interface {
	// Named is its canonical path and digest. It runs nothing.
	Named(path string) (*tunnel.Executable, error)
}

// EngineExit is how an engine's process left. Refusal is the code the engine
// gave for why it would not serve, empty where it gave none.
type EngineExit struct {
	Code      int
	Signalled bool
	Refusal   string
}

// EngineEntry starts an engine as a child of its host.
type EngineEntry interface {
	Start(EngineLaunch) (Engine, error)
}

// Engine is one engine process that its host speaks to, one request at a time.
// A request is sent once. It waits for its answer until the engine gives it,
// the engine's answers end or ctx ends.
type Engine interface {
	// Greet makes the handshake. A refused one fails with the engine's code.
	Greet(context.Context) (EngineIdentity, error)
	// Prepare asks for what a connector start needs of a new session: the tasks
	// read, their contexts recovered, the saved settings served and what they say
	// of the key compared with its file.
	Prepare(context.Context) error
	// Tell gives the engine the facts of its host, which open its admission, or
	// close it for good where the host is quitting.
	Tell(context.Context, HostFacts) error
	// Connect withdraws the check of each approved folder that is gone and then
	// starts the connector as its owner's button does. One that does not run fails
	// with the engine's code.
	Connect(context.Context) error
	// Disconnect stops the connector as a Quit does and fails unless it is
	// confirmed. The engine waits for that no longer than until.
	Disconnect(ctx context.Context, until time.Time) error
	// Flush is the closing flush of the operations log.
	Flush(context.Context) error
	// Drain closes the engine's session and fails unless it says it is drained.
	Drain(context.Context) error
	// CloseInput ends the engine's input, at which an engine leaves by itself.
	CloseInput()
	// Exited is closed once the process left and was reaped.
	Exited() <-chan struct{}
	// Exit is how it left; it is valid once Exited is closed.
	Exit() EngineExit
	// Kill ends exactly this process.
	Kill()
}
